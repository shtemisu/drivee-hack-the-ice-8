package speaker

import (
	"context"
	"time"
)

// LogSpeaker не издаёт звук: он имитирует длительность фразы и вызывает
// onStart. Нужен для speech-режима без TTS и для тестов.
type LogSpeaker struct {
	duration time.Duration
}

func NewLog(duration time.Duration) *LogSpeaker {
	return &LogSpeaker{duration: duration}
}

func (s *LogSpeaker) Speak(ctx context.Context, text string, onStart func(time.Time)) error {
	onStart(time.Now())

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
