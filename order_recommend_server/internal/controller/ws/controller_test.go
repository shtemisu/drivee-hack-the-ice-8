package ws

import (
	"context"
	"encoding/base64"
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
	"personal-ai-assistant/internal/infrastructure/voiceclient"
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
	STT       bool                  `json:"stt"`
	Settings  domain.DriverSettings `json:"settings"`
	OrderID   *int                  `json:"orderId"`
	Action    string                `json:"action"`
	Text      string                `json:"text"`
	Bid       int                   `json:"bid"`
	Source    string                `json:"source"`
	Stats     usecase.Stats         `json:"stats"`
	TS        string                `json:"ts"`
	StartedAt string                `json:"startedAt"`
	AudioURL  string                `json:"audioUrl"`
	Final     bool                  `json:"final"`
	Engine    string                `json:"engine"`
	LatencyMs int                   `json:"latencyMs"`
	Quiet     bool                  `json:"quiet"`
	Speaking  bool                  `json:"speaking"`
	Queue     int                   `json:"queue"`
	Code      string                `json:"code"`
	Message   string                `json:"message"`
}

type fakeVoice struct {
	transcript voiceclient.Transcript
	speech     voiceclient.Speech
	err        error

	mu            sync.Mutex
	audio         []byte
	sampleRate    int
	vad           bool
	synthesizedTo string
}

func (v *fakeVoice) Transcribe(
	_ context.Context, audio []byte, sampleRate int, vad bool,
) (voiceclient.Transcript, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.audio = append([]byte(nil), audio...)
	v.sampleRate = sampleRate
	v.vad = vad
	return v.transcript, v.err
}

func (v *fakeVoice) Synthesize(_ context.Context, text string) (voiceclient.Speech, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.synthesizedTo = text
	return v.speech, v.err
}

type fixture struct {
	server   *httptest.Server
	conn     *websocket.Conn
	store    *settings.Memory
	recorder *testRecorder
	voice    *fakeVoice
}

func newFixture(t *testing.T, shift domain.Shift) *fixture {
	t.Helper()
	return newFixtureWithVoice(t, shift, nil)
}

func newFixtureWithVoice(t *testing.T, shift domain.Shift, voice *fakeVoice) *fixture {
	t.Helper()

	recorder := &testRecorder{}
	store := settings.NewMemory()
	deps := Deps{
		Repository:     testRepo{shift: shift},
		Model:          testModel{},
		Settings:       store,
		Recorder:       recorder,
		Clock:          testClock{},
		PhraseDuration: 10 * time.Millisecond,
	}
	if voice != nil {
		deps.Voice = voice
	}

	controller, err := New(deps)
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

	return &fixture{
		server:   server,
		conn:     conn,
		store:    store,
		recorder: recorder,
		voice:    voice,
	}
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
	for {
		_ = f.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, raw, err := f.conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var message testMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatal(err)
		}
		// Счётчики — вспомогательный поток, тестам протокола он не мешает.
		if message.Type == "session.stats" {
			continue
		}
		return message
	}
}

func (f *fixture) readStats(t *testing.T) usecase.Stats {
	t.Helper()
	for {
		_ = f.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, raw, err := f.conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var message testMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatal(err)
		}
		if message.Type == "session.stats" {
			return message.Stats
		}
	}
}

func (f *fixture) start(t *testing.T, mode string) testMessage {
	t.Helper()
	f.send(t, map[string]any{
		"type":     "session.start",
		"shiftId":  40792,
		"driverId": 250,
		"mode":     mode,
	})

	ready := f.read(t)
	if ready.Type != "session.ready" || ready.SessionID != "s-40792" {
		t.Fatalf("ready: %+v", ready)
	}

	state := f.read(t)
	if state.Type != "session.state" || state.Quiet {
		t.Fatalf("state: %+v", state)
	}
	return ready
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
	if phrase.Text != "Бери: 300 ₽, подача 0.5 км, маршрут 1.0 км" {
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
	if phrase.Source != usecase.SourceNotification {
		t.Fatalf("source: %q", phrase.Source)
	}

	stats := f.readStats(t)
	if stats.OrdersTotal != 2 || stats.OrdersSeen != 1 || stats.Profitable != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	if stats.RecommendedNotification != 1 || stats.RecommendedFeed != 0 {
		t.Fatalf("source stats: %+v", stats)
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

func TestAudioCommandSpeech(t *testing.T) {
	voice := &fakeVoice{
		transcript: voiceclient.Transcript{
			Text:      "только от 400",
			Engine:    "fake",
			LatencyMs: 123,
		},
		speech: voiceclient.Speech{
			WAV:      []byte("RIFF-fake-wav"),
			Duration: 10 * time.Millisecond,
		},
	}
	f := newFixtureWithVoice(t, testShift(), voice)

	ready := f.start(t, "speech")
	if !ready.STT || !ready.TTS {
		t.Fatalf("ready: %+v", ready)
	}

	audio := []byte("fake-audio-bytes")
	f.send(t, map[string]any{
		"type":        "audio.command",
		"audioBase64": base64.StdEncoding.EncodeToString(audio),
		"sampleRate":  16000,
		"ts":          "2025-12-01T00:00:20",
	})

	transcript := f.read(t)
	if transcript.Type != "session.transcript" || transcript.Text != "только от 400" {
		t.Fatalf("transcript: %+v", transcript)
	}
	if !transcript.Final || transcript.Engine != "fake" || transcript.LatencyMs != 123 {
		t.Fatalf("transcript: %+v", transcript)
	}

	reply := f.read(t)
	if reply.Type != "assistant.phrase" || reply.Text != "Минимум 400 ₽" {
		t.Fatalf("reply: %+v", reply)
	}
	if !strings.HasPrefix(reply.AudioURL, "data:audio/wav;base64,") {
		t.Fatalf("audio url: %q", reply.AudioURL)
	}

	state := f.read(t)
	if state.Type != "session.state" {
		t.Fatalf("state: %+v", state)
	}

	settingsMessage := f.read(t)
	if settingsMessage.Type != "session.settings" || settingsMessage.Settings.MinPrice != 400 {
		t.Fatalf("settings: %+v", settingsMessage)
	}

	voice.mu.Lock()
	defer voice.mu.Unlock()
	if string(voice.audio) != string(audio) {
		t.Fatalf("audio sent to voice: %q", voice.audio)
	}
	if voice.sampleRate != 16000 || !voice.vad {
		t.Fatalf("sample rate=%d vad=%v", voice.sampleRate, voice.vad)
	}
	if voice.synthesizedTo != "Минимум 400 рублей" {
		t.Fatalf("synthesized text: %q", voice.synthesizedTo)
	}
}

func TestAudioCommandEmptyTranscript(t *testing.T) {
	voice := &fakeVoice{
		transcript: voiceclient.Transcript{Text: "  "},
		speech:     voiceclient.Speech{WAV: []byte("wav"), Duration: time.Millisecond},
	}
	f := newFixtureWithVoice(t, testShift(), voice)
	f.start(t, "speech")

	f.send(t, map[string]any{
		"type":        "audio.command",
		"audioBase64": base64.StdEncoding.EncodeToString([]byte("audio")),
		"ts":          "2025-12-01T00:00:20",
	})

	transcript := f.read(t)
	if transcript.Type != "session.transcript" || transcript.Text != "" {
		t.Fatalf("transcript: %+v", transcript)
	}

	reply := f.read(t)
	if reply.Type != "assistant.phrase" || reply.Text != "Не расслышал" {
		t.Fatalf("reply: %+v", reply)
	}
	if reply.AudioURL == "" {
		t.Fatal("expected audio for reply")
	}
	if records := f.recorder.snapshot(); len(records) != 0 {
		t.Fatalf("empty transcript must not log a command: %+v", records)
	}
}

func TestAudioCommandWithoutVoice(t *testing.T) {
	f := newFixture(t, testShift())
	f.start(t, "decision")

	f.send(t, map[string]any{
		"type":        "audio.command",
		"audioBase64": base64.StdEncoding.EncodeToString([]byte("audio")),
	})

	message := f.read(t)
	if message.Type != "error" || !strings.Contains(message.Message, "voice is not configured") {
		t.Fatalf("error: %+v", message)
	}
}

func TestAudioCommandDecisionModeTextOnly(t *testing.T) {
	voice := &fakeVoice{
		transcript: voiceclient.Transcript{Text: "только от 400"},
		speech:     voiceclient.Speech{WAV: []byte("wav")},
	}
	f := newFixtureWithVoice(t, testShift(), voice)

	ready := f.start(t, "decision")
	if !ready.STT || ready.TTS {
		t.Fatalf("ready: %+v", ready)
	}

	f.send(t, map[string]any{
		"type":        "audio.command",
		"audioBase64": base64.StdEncoding.EncodeToString([]byte("audio")),
	})

	_ = f.read(t) // transcript
	reply := f.read(t)
	if reply.Text != "Минимум 400 ₽" {
		t.Fatalf("reply: %+v", reply)
	}
	if reply.AudioURL != "" {
		t.Fatalf("decision mode must not send audio: %+v", reply)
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
