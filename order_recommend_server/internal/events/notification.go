package events

import "time"

type NotificationStatus string

const (
	AcceptStatus  NotificationStatus = "accept"
	DeclineStatus NotificationStatus = "decline"
	ForwardStatus NotificationStatus = "forward"
	FailedStatus  NotificationStatus = "acceptFailed"
)

type Notification struct {
	ShiftID, DriverID, NotificationID int
	SentTS                            time.Time
	ReactionTS                        *time.Time
	Status                            NotificationStatus
	DriverZone                        string
	Price                             int
	PickupM                           int
	Wave                              int
}
