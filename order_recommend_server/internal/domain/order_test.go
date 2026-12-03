package domain

import "testing"

func TestOrderIsOutlier(t *testing.T) {
	base := Order{
		ID:               1,
		TripDistanceM:    5000,
		TripDurationS:    600,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}

	tests := []struct {
		name string
		edit func(*Order)
		want bool
	}{
		{"valid", func(*Order) {}, false},
		{"too short", func(o *Order) { o.TripDurationS = 30 }, true},
		{"too long", func(o *Order) { o.TripDurationS = 10801 }, true},
		{"too far", func(o *Order) { o.TripDistanceM = 100001 }, true},
		{"no price", func(o *Order) { o.PassengerPrice = 0 }, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			order := base
			tt.edit(&order)
			if got := order.IsOutlier(); got != tt.want {
				t.Fatalf("IsOutlier() = %v, want %v", got, tt.want)
			}
		})
	}
}
