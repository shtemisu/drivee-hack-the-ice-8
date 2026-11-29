package engine

import (
	"testing"
	"time"

	"personal-ai-assistant/internal/events"
)

func TestIsProfitable(t *testing.T) {
	// Понедельник, 10:07 → dow=1, slot=40.
	ts := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)

	order := events.Order{
		OrderID:          1,
		FromZone:         "1",
		ToZone:           "1",
		TripDurationS:    100,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}

	t.Run("profitable", func(t *testing.T) {
		e := testEngine(600)
		e.idle[Group{Zone: "1", Dow: 1, Slot: 40}] = 100

		if !e.IsProfitable(order, 500, ts) {
			t.Fatal("want profitable")
		}
	})

	t.Run("price below recommended", func(t *testing.T) {
		e := testEngine(600)
		e.idle[Group{Zone: "1", Dow: 1, Slot: 40}] = 100

		o := order
		o.PassengerPrice = 250
		if e.IsProfitable(o, 500, ts) {
			t.Fatal("want not profitable")
		}
	})

	t.Run("zero recommended price", func(t *testing.T) {
		e := testEngine(600)

		o := order
		o.RecommendedPrice = 0
		if e.IsProfitable(o, 500, ts) {
			t.Fatal("want not profitable")
		}
	})

	t.Run("rate below global threshold", func(t *testing.T) {
		e := testEngine(5000)
		e.idle[Group{Zone: "1", Dow: 1, Slot: 40}] = 100

		if e.IsProfitable(order, 500, ts) {
			t.Fatal("want not profitable")
		}
	})

	t.Run("group threshold wins over global", func(t *testing.T) {
		e := testEngine(600)
		e.idle[Group{Zone: "1", Dow: 1, Slot: 40}] = 100
		e.rateP40[Group{Zone: "1", Dow: 1, Slot: 40}] = 5000

		if e.IsProfitable(order, 500, ts) {
			t.Fatal("want not profitable")
		}
	})

	t.Run("missing zone falls back to global", func(t *testing.T) {
		e := testEngine(600)

		o := order
		o.FromZone = "other"
		o.ToZone = "other"
		if !e.IsProfitable(o, 500, ts) {
			t.Fatal("want profitable with fallbacks")
		}
	})
}

func testEngine(globalThreshold float64) *Engine {
	return &Engine{
		cfg: Config{
			PriceRatioThreshold: 1.0,
			RateP40Global:       globalThreshold,
			RateP60Global:       globalThreshold,
			Pickup: PickupConfig{
				InterceptS: 100,
				SlopeSPerM: 0,
				MinS:       30,
				MaxS:       1800,
			},
		},
		rateP40: map[Group]float64{},
		rateP60: map[Group]float64{},
		idle:    map[Group]float64{},
	}
}
