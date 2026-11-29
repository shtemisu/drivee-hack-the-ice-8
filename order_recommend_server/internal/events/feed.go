package events

import "time"

type FeedSnapshot struct {
	ShiftID, DriverID int
	TS                time.Time
	DriverZone        string
	RadiusM           int
	OrderIDS          []int
	PickupM           []int
}
