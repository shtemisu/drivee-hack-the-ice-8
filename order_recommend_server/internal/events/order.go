package events

import "time"

type OrderStatus string

const (
	DoneStatus   OrderStatus = "done"
	CancelStatus OrderStatus = "cancel"
)

type Order struct {
	OrderID          int
	CreatedTS        time.Time
	FromZone, ToZone string
	TripDistanceM    int
	TripDurationS    int
	PassengerPrice   int
	RecommendedPrice int
	Status           OrderStatus
	FinalPrice       *int
	CancelTS         *time.Time
}
