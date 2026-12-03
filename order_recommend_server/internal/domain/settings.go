package domain

import "slices"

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

	// Ниже — настройки, которые пока используются интерфейсом и
	// диалогом; фильтрация по рейтингу появится, когда рейтинг будет
	// в данных заказа.
	MinPassengerRating float64 `json:"minPassengerRating"`
	DailyEarningsGoal  int     `json:"dailyEarningsGoal"`
	// VoiceEnabled — озвучивать ли рекомендации. При false фразы всё
	// равно приходят в интерфейс, но без TTS.
	VoiceEnabled bool `json:"voiceEnabled"`
	// DisablePersonalSettings — игнорировать личные фильтры и порог
	// желаемого заработка. Остаётся только глобальная формула.
	DisablePersonalSettings bool `json:"disablePersonalSettings"`
}

// DefaultDriverSettings — значения для нового водителя. Они же
// показываются в предсменной панели.
func DefaultDriverSettings() DriverSettings {
	return DriverSettings{
		MinPrice:               200,
		DesiredEarningsPerHour: 600,
		// По умолчанию не режем по длине поездки и подаче: решение
		// принимает reservation-формула. Водитель может сузить голосом.
		MaxOrderDistanceM:  0,
		MaxPickupM:         0,
		IgnoreZones:        []string{},
		PriorityZones:      []string{},
		MinPassengerRating: 4.8,
		VoiceEnabled:       true,
	}
}

// IsBlank — настройки ещё не заполняли: все жёсткие фильтры нулевые.
func (s DriverSettings) IsBlank() bool {
	return s.MinPrice == 0 &&
		s.DesiredEarningsPerHour == 0 &&
		s.MaxOrderDistanceM == 0 &&
		s.MaxPickupM == 0
}

// NormalizeDriverSettings подставляет демо-дефолты в пустые настройки,
// сохраняя уже заданную цель и рейтинг.
func NormalizeDriverSettings(s DriverSettings) DriverSettings {
	if !s.IsBlank() {
		return s
	}
	def := DefaultDriverSettings()
	if s.MinPassengerRating > 0 {
		def.MinPassengerRating = s.MinPassengerRating
	}
	if s.DailyEarningsGoal > 0 {
		def.DailyEarningsGoal = s.DailyEarningsGoal
	}
	if len(s.IgnoreZones) > 0 {
		def.IgnoreZones = append([]string(nil), s.IgnoreZones...)
	}
	if len(s.PriorityZones) > 0 {
		def.PriorityZones = append([]string(nil), s.PriorityZones...)
	}
	return def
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
	return slices.Contains(zones, zone)
}
