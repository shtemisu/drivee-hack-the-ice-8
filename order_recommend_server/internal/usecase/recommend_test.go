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
	stats := recommend.Stats(shift.ID)
	if stats.Recommended != 1 || stats.Exposures != 2 || stats.Notifications != 1 {
		t.Fatalf("stats: %+v", stats)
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

	if len(sink.phrases) != 0 {
		t.Fatalf("phrases: got %d, want 0", len(sink.phrases))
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
