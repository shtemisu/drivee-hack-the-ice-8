package domain

import "time"

// Shift — смена, загруженная для проигрывания.
type Shift struct {
	ID            int
	DriverID      int
	Start         time.Time
	End           time.Time
	Orders        map[int]Order
	Feed          []FeedSnapshot
	Notifications []Notification
}
