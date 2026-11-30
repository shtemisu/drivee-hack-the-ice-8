package ws

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/infrastructure/settings"
	"personal-ai-assistant/internal/usecase"
)

type testModel struct{}

func (testModel) PriceRatioThreshold() float64           { return 1 }
func (testModel) PickupSeconds(int) float64              { return 100 }
func (testModel) IdleSeconds(string, time.Time) float64  { return 100 }
func (testModel) RateThreshold(string, int, int) float64 { return 600 }

type testRepo struct {
	shift domain.Shift
	err   error
}

func (r testRepo) LoadShift(context.Context, int) (domain.Shift, error) {
	return r.shift, r.err
}

type testRecorder struct {
	mu      sync.Mutex
	records []usecase.Record
}

func (r *testRecorder) Record(_ context.Context, record usecase.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, record)
	return nil
}

func (r *testRecorder) snapshot() []usecase.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]usecase.Record(nil), r.records...)
}

type testClock struct{}

func (testClock) Now() time.Time { return time.Now() }

type testMessage struct {
	Type      string                `json:"type"`
	SessionID string                `json:"sessionId"`
	TTS       bool                  `json:"tts"`
	Settings  domain.DriverSettings `json:"settings"`
	OrderID   *int                  `json:"orderId"`
	Action    string                `json:"action"`
	Text      string                `json:"text"`
	Bid       int                   `json:"bid"`
	TS        string                `json:"ts"`
	StartedAt string                `json:"startedAt"`
	Quiet     bool                  `json:"quiet"`
	Speaking  bool                  `json:"speaking"`
	Queue     int                   `json:"queue"`
	Code      string                `json:"code"`
	Message   string                `json:"message"`
}

type fixture struct {
	server   *httptest.Server
	conn     *websocket.Conn
	store    *settings.Memory
	recorder *testRecorder
}

func newFixture(t *testing.T, shift domain.Shift) *fixture {
	t.Helper()

	recorder := &testRecorder{}
	store := settings.NewMemory()
	controller, err := New(Deps{
		Repository:     testRepo{shift: shift},
		Model:          testModel{},
		Settings:       store,
		Recorder:       recorder,
		Clock:          testClock{},
		PhraseDuration: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(controller)
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = conn.Close()
		server.Close()
	})

	return &fixture{server: server, conn: conn, store: store, recorder: recorder}
}

func (f *fixture) send(t *testing.T, value any) {
	t.Helper()
	_ = f.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if err := f.conn.WriteJSON(value); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) read(t *testing.T) testMessage {
	t.Helper()
	_ = f.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := f.conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var message testMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatal(err)
	}
	return message
}

func (f *fixture) start(t *testing.T, mode string) {
	t.Helper()
	f.send(t, map[string]any{
		"type":     "session.start",
		"shiftId":  40792,
		"driverId": 250,
		"mode":     mode,
	})

	ready := f.read(t)
	if ready.Type != "session.ready" {
		t.Fatalf("ready: %+v", ready)
	}
	if ready.SessionID != "s-40792" || ready.TTS {
		t.Fatalf("ready: %+v", ready)
	}

	state := f.read(t)
	if state.Type != "session.state" || state.Quiet {
		t.Fatalf("state: %+v", state)
	}
}

func testShift() domain.Shift {
	return domain.Shift{
		ID:       40792,
		DriverID: 250,
		Orders: map[int]domain.Order{
			1: {
				ID:               1,
				FromZone:         "1",
				ToZone:           "2",
				TripDistanceM:    1000,
				TripDurationS:    100,
				PassengerPrice:   300,
				RecommendedPrice: 300,
			},
			2: {
				ID:               2,
				FromZone:         "1",
				ToZone:           "2",
				TripDistanceM:    1000,
				TripDurationS:    100,
				PassengerPrice:   300,
				RecommendedPrice: 300,
			},
		},
	}
}

func testFeedEvent(orderID, pickupM int) map[string]any {
	return map[string]any{
		"type": "feed",
		"event": map[string]any{
			"type":               "feed",
			"ts":                 "2025-12-01T00:00:14",
			"offsetMs":           14000,
			"validUntilOffsetMs": 65000,
			"driverZone":         "44",
			"radiusM":            15000,
			"offers": []map[string]any{
				{"orderId": orderID, "pickupM": pickupM, "pickupEtaS": 272},
			},
		},
	}
}

func TestSessionStartAndRecommend(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, testFeedEvent(1, 500))
	phrase := f.read(t)
	if phrase.Type != "assistant.phrase" || phrase.Action != "recommend" {
		t.Fatalf("phrase: %+v", phrase)
	}
	if phrase.OrderID == nil || *phrase.OrderID != 1 {
		t.Fatalf("order id: %+v", phrase.OrderID)
	}
	if phrase.Text != "Бери: 0.5 км, 300 ₽" {
		t.Fatalf("text: %q", phrase.Text)
	}
	if phrase.SessionID != "s-40792" || phrase.TS != "2025-12-01T00:00:14" {
		t.Fatalf("phrase: %+v", phrase)
	}

	records := f.recorder.snapshot()
	if len(records) != 1 || records[0].Action != domain.ActionRecommend {
		t.Fatalf("records: %+v", records)
	}
}

func TestCommandBidAndLog(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, testFeedEvent(1, 500))
	_ = f.read(t) // рекомендация

	f.send(t, map[string]any{
		"type": "driver.command",
		"text": "ставь 450",
		"ts":   "2025-12-01T00:00:20",
	})
	reply := f.read(t)
	if reply.Type != "assistant.phrase" || reply.Action != "info" {
		t.Fatalf("reply: %+v", reply)
	}
	if reply.Text != "Ставлю 450 ₽" || reply.Bid != 450 {
		t.Fatalf("reply: %+v", reply)
	}
	if reply.OrderID == nil || *reply.OrderID != 1 {
		t.Fatalf("order id: %+v", reply.OrderID)
	}

	state := f.read(t)
	if state.Type != "session.state" || state.Quiet {
		t.Fatalf("state: %+v", state)
	}

	records := f.recorder.snapshot()
	if len(records) != 3 {
		t.Fatalf("records: got %d, want 3", len(records))
	}
	if records[1].Speaker != "driver" || records[1].Action != domain.ActionCommand ||
		records[1].Bid != 450 {
		t.Fatalf("command record: %+v", records[1])
	}
	if records[2].Speaker != "assistant" || records[2].Action != domain.ActionInfo {
		t.Fatalf("info record: %+v", records[2])
	}
}

func TestCommandSettingsSendsSessionSettings(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, map[string]any{"type": "driver.command", "text": "только от 400"})
	reply := f.read(t)
	if reply.Text != "Минимум 400 ₽" {
		t.Fatalf("reply: %+v", reply)
	}

	state := f.read(t)
	if state.Type != "session.state" {
		t.Fatalf("state: %+v", state)
	}

	settingsMessage := f.read(t)
	if settingsMessage.Type != "session.settings" || settingsMessage.Settings.MinPrice != 400 {
		t.Fatalf("settings: %+v", settingsMessage)
	}

	got, err := f.store.Get(context.Background(), 250)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinPrice != 400 {
		t.Fatalf("stored settings: %+v", got)
	}
}

func TestQuietAndSpeak(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, map[string]any{"type": "driver.command", "text": "тихо"})
	reply := f.read(t)
	if reply.Text != "Молчу" {
		t.Fatalf("reply: %+v", reply)
	}
	state := f.read(t)
	if !state.Quiet {
		t.Fatalf("state must be quiet: %+v", state)
	}

	f.send(t, map[string]any{"type": "driver.command", "text": "говори"})
	reply = f.read(t)
	if reply.Text != "Говорю" {
		t.Fatalf("reply: %+v", reply)
	}
	state = f.read(t)
	if state.Quiet {
		t.Fatalf("state must be loud: %+v", state)
	}
}

func TestSpeechModeSendsPhrase(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "speech")

	f.send(t, testFeedEvent(1, 500))
	phrase := f.read(t)
	if phrase.Type != "assistant.phrase" || phrase.Action != "recommend" {
		t.Fatalf("phrase: %+v", phrase)
	}

	f.send(t, map[string]any{"type": "driver.command", "text": "тихо"})
	reply := f.read(t)
	if reply.Text != "Молчу" {
		t.Fatalf("reply: %+v", reply)
	}
	state := f.read(t)
	if !state.Quiet {
		t.Fatalf("state: %+v", state)
	}
}

func TestNotification(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, map[string]any{
		"type": "notification",
		"event": map[string]any{
			"type":              "notification",
			"ts":                "2025-12-01T00:00:17",
			"offsetMs":          17000,
			"expiresAtOffsetMs": 27000,
			"orderId":           2,
			"pickupM":           300,
			"price":             300,
			"wave":              1,
			"driverZone":        "37",
		},
	})

	phrase := f.read(t)
	if phrase.Type != "assistant.phrase" || phrase.Action != "recommend" {
		t.Fatalf("phrase: %+v", phrase)
	}
	if phrase.OrderID == nil || *phrase.OrderID != 2 {
		t.Fatalf("order id: %+v", phrase.OrderID)
	}
}

func TestErrors(t *testing.T) {
	f := newFixture(t, testShift())

	f.send(t, map[string]any{"type": "driver.command", "text": "бери"})
	message := f.read(t)
	if message.Type != "error" || !strings.Contains(message.Message, "not started") {
		t.Fatalf("error: %+v", message)
	}

	f.send(t, map[string]any{"type": "unknown"})
	message = f.read(t)
	if message.Type != "error" || message.Code != "bad_request" {
		t.Fatalf("error: %+v", message)
	}

	f.send(t, map[string]any{
		"type":     "session.start",
		"shiftId":  40792,
		"driverId": 250,
		"mode":     "wrong",
	})
	message = f.read(t)
	if message.Type != "error" || !strings.Contains(message.Message, "mode") {
		t.Fatalf("error: %+v", message)
	}

	f.send(t, map[string]any{
		"type":     "session.start",
		"shiftId":  40792,
		"driverId": 999,
		"mode":     "decision",
	})
	message = f.read(t)
	if message.Type != "error" || !strings.Contains(message.Message, "does not own") {
		t.Fatalf("error: %+v", message)
	}
}

func TestStartLoadsShiftError(t *testing.T) {
	recorder := &testRecorder{}
	controller, err := New(Deps{
		Repository: testRepo{err: errors.New("no data")},
		Model:      testModel{},
		Settings:   settings.NewMemory(),
		Recorder:   recorder,
		Clock:      testClock{},
	})
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(controller)
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(map[string]any{
		"type":     "session.start",
		"shiftId":  40792,
		"driverId": 250,
		"mode":     "decision",
	}); err != nil {
		t.Fatal(err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var message testMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatal(err)
	}
	if message.Type != "error" || !strings.Contains(message.Message, "load shift") {
		t.Fatalf("error: %+v", message)
	}
}
