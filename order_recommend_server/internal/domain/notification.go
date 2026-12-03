package domain

import "time"

// Notification — смарт-уведомление по заказу.
type Notification struct {
	ShiftID    int
	DriverID   int
	OrderID    int
	SentTS     time.Time
	ExpiresAt  time.Time
	DriverZone string
	Price      int
	PickupM    int
	Wave       int
}
