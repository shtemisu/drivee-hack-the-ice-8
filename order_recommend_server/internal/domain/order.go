package domain

// Order — заказ в момент появления. Только поля, доступные до исхода.
type Order struct {
	ID               int
	FromZone         string
	ToZone           string
	TripDistanceM    int
	TripDurationS    int
	PassengerPrice   int
	RecommendedPrice int
}

// Границы выбросов из PLAN.md 4.4.
const (
	MinTripDurationS = 60
	MaxTripDurationS = 10800
	MaxTripDistanceM = 100000
	MinPrice         = 1
)

// PriceRatio — отношение цены пассажира к рекомендованной.
func (o *Order) PriceRatio() float64 {
	if o.RecommendedPrice <= 0 {
		return 0
	}
	return float64(o.PassengerPrice) / float64(o.RecommendedPrice)
}

// IsOutlier отсекает заказы, которые не должны попадать в правило:
// слишком короткие/долгие поездки, слишком длинные и без цены.
func (o *Order) IsOutlier() bool {
	if o.TripDurationS < MinTripDurationS || o.TripDurationS > MaxTripDurationS {
		return true
	}
	if o.TripDistanceM > MaxTripDistanceM {
		return true
	}
	if o.PassengerPrice < MinPrice {
		return true
	}
	return false
}
