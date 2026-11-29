package engine

import (
	"time"

	"personal-ai-assistant/internal/events"
)

// IsProfitable решает, стоит ли рекомендовать заказ.
//
// pickupM — расстояние подачи по прямой из ленты или уведомления.
// t — момент появления заказа; по нему считаются dow и slot.
func (e *Engine) IsProfitable(o events.Order, pickupM int, t time.Time) bool {
	if o.RecommendedPrice <= 0 {
		return false
	}

	// Делим как float64: integer division дал бы 0 или 1.
	ratio := float64(o.PassengerPrice) / float64(o.RecommendedPrice)
	if ratio < e.cfg.PriceRatioThreshold {
		return false
	}

	dow := int(t.Weekday())
	if dow == 0 {
		dow = 7
	}
	slot := t.Hour()*4 + t.Minute()/15

	pickupS := e.PickupSeconds(pickupM)
	idleS := e.IdleSeconds(o.ToZone, dow, slot)
	rate := 3600 * float64(o.PassengerPrice) /
		(pickupS + float64(o.TripDurationS) + idleS)

	return rate >= e.Threshold(o.FromZone, dow, slot)
}
