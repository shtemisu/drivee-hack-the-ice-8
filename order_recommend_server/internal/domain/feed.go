package domain

import "time"

// Offer — заказ, который водитель видит в текущем снимке ленты.
// PickupM может отсутствовать: в CSV pickup_m короче order_ids.
type Offer struct {
	OrderID int
	PickupM *int
}

// FeedSnapshot — полное состояние ленты на момент TS.
// Offers — это весь текущий список, а не дельта.
type FeedSnapshot struct {
	ShiftID        int
	DriverID       int
	TS             time.Time
	AvailableUntil time.Time
	DriverZone     string
	RadiusM        int
	Offers         []Offer
}

// PickupMeters возвращает расстояние подачи или 0, если его нет.
func (o *Offer) PickupMeters() int {
	if o.PickupM == nil {
		return 0
	}
	return *o.PickupM
}
