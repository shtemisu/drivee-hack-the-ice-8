package domain

import (
	"testing"
	"time"
)

type fakePricing struct {
	ratioThreshold float64
	pickupS        float64
	idleS          float64
	rateThreshold  float64
	idleAt         *time.Time
}

func (f fakePricing) PriceRatioThreshold() float64 { return f.ratioThreshold }
func (f fakePricing) PickupSeconds(int) float64    { return f.pickupS }
func (f fakePricing) IdleSeconds(_ string, at time.Time) float64 {
	if f.idleAt != nil {
		*f.idleAt = at
	}
	return f.idleS
}
func (f fakePricing) RateThreshold(string, int, int) float64 { return f.rateThreshold }

func TestEvaluate(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	baseOrder := Order{
		ID:               1,
		FromZone:         "1",
		ToZone:           "1",
		TripDurationS:    100,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}

	t.Run("profitable", func(t *testing.T) {
		model := fakePricing{ratioThreshold: 1, pickupS: 100, idleS: 100, rateThreshold: 600}
		got := Evaluate(baseOrder, 500, at, model)
		if !got.PriceOK || !got.Profitable {
			t.Fatalf("want profitable, got %+v", got)
		}
	})

	t.Run("price below recommended", func(t *testing.T) {
		model := fakePricing{ratioThreshold: 1, pickupS: 100, idleS: 100, rateThreshold: 600}
		order := baseOrder
		order.PassengerPrice = 250
		got := Evaluate(order, 500, at, model)
		if got.PriceOK || got.Profitable {
			t.Fatalf("want not profitable, got %+v", got)
		}
	})

	t.Run("zero recommended price", func(t *testing.T) {
		model := fakePricing{ratioThreshold: 1, pickupS: 100, idleS: 100, rateThreshold: 600}
		order := baseOrder
		order.RecommendedPrice = 0
		got := Evaluate(order, 500, at, model)
		if got.PriceOK || got.Profitable {
			t.Fatalf("want not profitable, got %+v", got)
		}
	})

	t.Run("rate below threshold", func(t *testing.T) {
		model := fakePricing{ratioThreshold: 1, pickupS: 100, idleS: 100, rateThreshold: 5000}
		got := Evaluate(baseOrder, 500, at, model)
		if got.Profitable {
			t.Fatalf("want not profitable, got %+v", got)
		}
	})
}

func TestEvaluateUsesArrivalTimeForIdle(t *testing.T) {
	at := time.Date(2025, 12, 1, 17, 50, 0, 0, time.Local)
	order := Order{
		ID:               1,
		FromZone:         "1",
		ToZone:           "1",
		TripDurationS:    40 * 60,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}
	var idleAt time.Time
	model := fakePricing{
		ratioThreshold: 1,
		pickupS:        10 * 60,
		idleS:          100,
		rateThreshold:  600,
		idleAt:         &idleAt,
	}

	Evaluate(order, 1000, at, model)

	want := at.Add(50 * time.Minute)
	if !idleAt.Equal(want) {
		t.Fatalf("idle time: got %v, want %v", idleAt, want)
	}
}

func TestDowSlot(t *testing.T) {
	sunday := time.Date(2025, 12, 7, 10, 7, 0, 0, time.Local)
	dow, slot := DowSlot(sunday)
	if dow != 7 {
		t.Fatalf("sunday dow: got %d, want 7", dow)
	}
	if slot != 40 {
		t.Fatalf("slot: got %d, want 40", slot)
	}
}
