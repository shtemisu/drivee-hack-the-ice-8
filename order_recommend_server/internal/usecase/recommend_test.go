package usecase

import (
	"context"
	"testing"
	"time"

	"personal-ai-assistant/internal/domain"
)

type fakeModel struct {
	threshold float64
}

func (m fakeModel) PriceRatioThreshold() float64           { return 1 }
func (m fakeModel) PickupSeconds(int) float64              { return 100 }
func (m fakeModel) IdleSeconds(string, time.Time) float64  { return 100 }
func (m fakeModel) RateThreshold(string, int, int) float64 { return m.threshold }

type fakeSettings struct {
	settings domain.DriverSettings
	err      error
}

func (f fakeSettings) Get(context.Context, int) (domain.DriverSettings, error) {
	return f.settings, f.err
}

type recordingSink struct {
	phrases []domain.Phrase
}

func (s *recordingSink) Offer(_ context.Context, phrase domain.Phrase) error {
	s.phrases = append(s.phrases, phrase)
	return nil
}

func TestRecommendDeduplicatesAndRecommends(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(
		fakeModel{threshold: 600},
		fakeSettings{},
		sink,
	)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	feed := domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}
	if err := recommend.OnFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}

	// То же заказ пришёл уведомлением — второго recommend быть не должно.
	notification := domain.Notification{
		ShiftID:   shift.ID,
		OrderID:   1,
		SentTS:    at.Add(time.Second),
		ExpiresAt: at.Add(11 * time.Second),
		PickupM:   pickup,
	}
	if err := recommend.OnNotification(context.Background(), notification); err != nil {
		t.Fatal(err)
	}

	if len(sink.phrases) != 1 {
		t.Fatalf("phrases: got %d, want 1", len(sink.phrases))
	}
	if sink.phrases[0].Action != domain.ActionRecommend || sink.phrases[0].Bid != 300 {
		t.Fatalf("phrase: %+v, want recommend with bid 300", sink.phrases[0])
	}
	if sink.phrases[0].Speech != "Бери 300 рублей. Выгодно" {
		t.Fatalf("speech: %q", sink.phrases[0].Speech)
	}
	stats := recommend.Stats(shift.ID)
	if stats.Recommended != 1 || stats.Exposures != 2 || stats.Notifications != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRecommendTracksOnlyDeliveredPhrase(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(fakeModel{threshold: 600}, fakeSettings{}, sink)
	recommend.SetTrackOnOffer(false)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}
	if err := recommend.OnFeed(context.Background(), domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}); err != nil {
		t.Fatal(err)
	}

	// Фраза попала в sink, но до водителя ещё не дошла.
	if _, ok := recommend.LastOrder(shift.ID); ok {
		t.Fatal("last order must not be set before delivery")
	}

	recommend.SetLastOrder(shift.ID, 1)
	if order, ok := recommend.LastOrder(shift.ID); !ok || order.ID != 1 {
		t.Fatalf("last order: %+v, ok=%v", order, ok)
	}
}

func TestRecommendSettingsFilter(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(
		fakeModel{threshold: 600},
		fakeSettings{settings: domain.DriverSettings{MinPrice: 400}},
		sink,
	)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	feed := domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}
	if err := recommend.OnFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}

	if len(sink.phrases) != 0 {
		t.Fatalf("phrases: got %d, want 0", len(sink.phrases))
	}
	if stats := recommend.Stats(shift.ID); stats.Filtered != 1 {
		t.Fatalf("filtered: got %d, want 1", stats.Filtered)
	}
}

func TestRecommendPersonalEarningsFloor(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(
		fakeModel{threshold: 600},
		fakeSettings{settings: domain.DriverSettings{DesiredEarningsPerHour: 10000}},
		sink,
	)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	feed := domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}
	if err := recommend.OnFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}

	if len(sink.phrases) != 0 {
		t.Fatalf("phrases: got %d, want 0", len(sink.phrases))
	}
	if stats := recommend.Stats(shift.ID); stats.Almost != 0 || stats.Skipped != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRecommendAlmostOrderSuggestsBid(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(
		fakeModel{threshold: 600},
		fakeSettings{settings: domain.DriverSettings{DesiredEarningsPerHour: 5000}},
		sink,
	)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	feed := domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}
	if err := recommend.OnFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}

	if len(sink.phrases) != 1 {
		t.Fatalf("phrases: got %d, want 1", len(sink.phrases))
	}
	phrase := sink.phrases[0]
	if phrase.Action != domain.ActionBid || phrase.Bid != 420 {
		t.Fatalf("phrase: %+v, want bid 420", phrase)
	}
	if phrase.Text != "Почти: ставь 420 ₽" {
		t.Fatalf("text: %q", phrase.Text)
	}
	if phrase.Speech != "Ставь 420 рублей." {
		t.Fatalf("speech: %q", phrase.Speech)
	}
	if stats := recommend.Stats(shift.ID); stats.Almost != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRecommendPriority(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickup := 500
	sink := &recordingSink{}
	recommend := NewRecommend(
		fakeModel{threshold: 600},
		fakeSettings{settings: domain.DriverSettings{PriorityZones: []string{"2"}}},
		sink,
	)

	shift := testShift()
	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	feed := domain.FeedSnapshot{
		ShiftID:        shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickup}},
	}
	if err := recommend.OnFeed(context.Background(), feed); err != nil {
		t.Fatal(err)
	}

	if len(sink.phrases) != 1 || sink.phrases[0].Priority != 1 {
		t.Fatalf("phrases: %+v", sink.phrases)
	}
}

func testShift() domain.Shift {
	return domain.Shift{
		ID:       1,
		DriverID: 10,
		Orders: map[int]domain.Order{
			1: {
				ID:               1,
				FromZone:         "1",
				ToZone:           "2",
				TripDurationS:    100,
				PassengerPrice:   300,
				RecommendedPrice: 300,
			},
		},
	}
}
