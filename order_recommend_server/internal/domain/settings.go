package domain

// DriverSettings — личные предпочтения водителя.
// Нулевые значения означают «без ограничения».
type DriverSettings struct {
	MinPrice               int     `json:"minPrice"`
	DesiredEarningsPerHour float64 `json:"desiredEarningsPerHour"`
	// MaxOrderDistanceM — ограничение на длину поездки (trip_distance_m).
	MaxOrderDistanceM int `json:"maxOrderDistanceM"`
	// MaxPickupM — ограничение на расстояние подачи (pickup_m).
	// Это отдельная настройка: «не дальше 3 км» водитель обычно говорит
	// про подачу, а не про длину поездки.
	MaxPickupM    int      `json:"maxPickupM"`
	IgnoreZones   []string `json:"ignoreZones"`
	PriorityZones []string `json:"priorityZones"`
}

// Allows проверяет жёсткие фильтры. Настройки только сужают список:
// невыгодный заказ они выгодным не делают.
// pickupM передаётся отдельно: расстояние подачи есть в событии ленты,
// но не в самом заказе.
func (s DriverSettings) Allows(o Order, pickupM int) bool {
	if s.MinPrice > 0 && o.PassengerPrice < s.MinPrice {
		return false
	}
	if s.MaxOrderDistanceM > 0 && o.TripDistanceM > s.MaxOrderDistanceM {
		return false
	}
	if s.MaxPickupM > 0 && pickupM > s.MaxPickupM {
		return false
	}
	if containsZone(s.IgnoreZones, o.FromZone) || containsZone(s.IgnoreZones, o.ToZone) {
		return false
	}
	return true
}

// Priority — 1, если заказ в приоритетной зоне, иначе 0.
// Приоритет влияет только на ранжирование, но не на выгоду.
func (s DriverSettings) Priority(o Order) int {
	if containsZone(s.PriorityZones, o.FromZone) || containsZone(s.PriorityZones, o.ToZone) {
		return 1
	}
	return 0
}

func containsZone(zones []string, zone string) bool {
	for _, candidate := range zones {
		if candidate == zone {
			return true
		}
	}
	return false
}
