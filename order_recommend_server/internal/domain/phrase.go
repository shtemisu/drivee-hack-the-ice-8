package domain

import "time"

// Action — действие ассистента в log.csv.
type Action string

const (
	ActionRecommend Action = "recommend"
	ActionAnnounce  Action = "announce"
	ActionInfo      Action = "info"
	// ActionCommand — команда самого водителя (accept, bid, quiet, …).
	ActionCommand Action = "command"
)

// Phrase — одобренная к озвучке фраза.
type Phrase struct {
	OrderID        int
	Text           string
	Action         Action
	Bid            int // предложенная ставка, 0 — не советуем
	EventTS        time.Time
	AvailableUntil time.Time
	Rate           float64
	Priority       int
}
