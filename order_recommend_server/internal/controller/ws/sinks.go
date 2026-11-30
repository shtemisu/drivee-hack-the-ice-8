package ws

import (
	"context"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

// wsSpeaker — Speaker для speech-режима. Отправляет assistant.phrase
// в браузер и ждёт длительность фразы, чтобы политика соблюдала
// кулдаун. TTS-аудио добавится здесь же: WAV нужно отдать по URL.
type wsSpeaker struct {
	session  *session
	duration time.Duration
}

func (s *wsSpeaker) Speak(ctx context.Context, phrase domain.Phrase, onStart func(time.Time)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	started := s.session.now()
	if err := s.session.sendPhrase(phrase, started); err != nil {
		return err
	}
	if onStart != nil {
		onStart(started)
	}

	if s.duration <= 0 {
		return nil
	}

	timer := time.NewTimer(s.duration)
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
	if err := s.session.sendPhrase(phrase, started); err != nil {
		return err
	}
	return s.session.recordPhrase(ctx, phrase, started)
}

var _ usecase.PhraseSink = (*wsSink)(nil)
