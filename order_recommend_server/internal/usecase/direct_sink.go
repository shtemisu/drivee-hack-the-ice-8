package usecase

import (
	"context"

	"personal-ai-assistant/internal/domain"
)

// DirectSink пишет каждую одобренную фразу сразу в лог.
// Это режим decision: без очереди, кулдауна и TTS.
type DirectSink struct {
	recorder Recorder
	clock    Clock
}

func NewDirectSink(recorder Recorder, clock Clock) *DirectSink {
	return &DirectSink{recorder: recorder, clock: clock}
}

func (s *DirectSink) Offer(ctx context.Context, phrase domain.Phrase) error {
	return s.recorder.Record(ctx, Record{
		TS:      phrase.EventTS,
		OrderID: phrase.OrderID,
		Action:  phrase.Action,
		Text:    phrase.Text,
		RealTS:  s.clock.Now(),
		Bid:     phrase.Bid,
	})
}
