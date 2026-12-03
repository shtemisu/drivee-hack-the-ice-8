package domain

import "time"

// Action — действие ассистента в log.csv.
type Action string

const (
	ActionRecommend Action = "recommend"
	// ActionBid — заказ почти выгодный: советуем ставку, которая
	// поднимет rate до порога.
	ActionBid      Action = "bid"
	ActionAnnounce Action = "announce"
	ActionInfo     Action = "info"
	// ActionAdvice — проактивный совет (спрос, отдых, цель).
	ActionAdvice Action = "advice"
	// ActionCommand — команда самого водителя (accept, bid, quiet, …).
	ActionCommand Action = "command"
)

// Phrase — одобренная к озвучке фраза.
type Phrase struct {
	OrderID int
	// Text — что показываем в интерфейсе.
	Text string
	// Speech — что произносим. Пусто = Text. Символы вроде ₽ и «км»
	// Piper читает плохо, поэтому для TTS держим отдельный текст.
	Speech         string
	Action         Action
	Bid            int    // предложенная ставка, 0 — не советуем
	Source         string // feed | notification — откуда пришёл заказ
	Reservation    int    // минимальная цена, устраивающая водителя
	WinChance      float64
	EventTS        time.Time
	AvailableUntil time.Time
	Rate           float64
	Priority       int
}
