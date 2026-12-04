package ws

import (
	"context"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

// wsSpeaker — Speaker для speech-режима. Синтезирует фразу в WAV,
// отправляет assistant.phrase с audioUrl и ждёт длительность, чтобы
// политика соблюдала кулдаун.
type wsSpeaker struct {
	session  *session
	duration time.Duration
}

func (s *wsSpeaker) Speak(ctx context.Context, phrase domain.Phrase, onStart func(time.Time)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	speech := phrase.Speech
	if speech == "" {
		speech = phrase.Text
	}
	audioURL, speechDuration := s.session.synthesize(ctx, speech)
	started := s.session.now()
	if speechDuration > 0 {
		s.session.speakingUntil.Store(started.Add(speechDuration).UnixNano())
	}

	if err := s.session.sendPhrase(phrase, started, audioURL); err != nil {
		return err
	}
	if phrase.OrderID != 0 {
		s.session.recommend.MarkAnnounced(
			s.session.shiftID, phrase.OrderID, phrase.Source,
		)
		s.session.recommend.SetLastOrderUntil(
			s.session.shiftID, phrase.OrderID, phrase.AvailableUntil,
		)
	}
	if onStart != nil {
		onStart(started)
	}

	wait := s.duration
	if speechDuration > 0 {
		wait = speechDuration
	}
	if wait <= 0 {
		return nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var _ usecase.Speaker = (*wsSpeaker)(nil)

// wsSink — decision-режим: без очереди и кулдауна, каждое решение
// сразу уходит в браузер и в лог.
type wsSink struct {
	session *session
}

func (s *wsSink) Offer(ctx context.Context, phrase domain.Phrase) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	started := s.session.now()
	if err := s.session.sendPhrase(phrase, started, ""); err != nil {
		return err
	}
	return s.session.recordPhrase(ctx, phrase, started)
}

var _ usecase.PhraseSink = (*wsSink)(nil)
