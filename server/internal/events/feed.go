package events

import "time"

type FeedSnapshot struct {
	ShiftID, DriverID int
	TS                time.Time
	DriverZone        int
	RadiusM           int
	OrderIDS          []int
	PickupM           []int
}
