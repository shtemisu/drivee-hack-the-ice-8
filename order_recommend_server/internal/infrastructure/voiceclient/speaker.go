package voiceclient

import (
	"context"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

// TTSSpeaker реализует usecase.Speaker через voice sidecar.
// Сейчас он синтезирует WAV и ждёт его длительность; отдать аудио в
// браузер сможет WebSocket-контроллер, который будет использовать Client
// напрямую.
type TTSSpeaker struct {
	client *Client
}

func NewTTSSpeaker(client *Client) *TTSSpeaker {
	return &TTSSpeaker{client: client}
}

func (s *TTSSpeaker) Speak(ctx context.Context, phrase domain.Phrase, onStart func(time.Time)) error {
	text := phrase.Speech
	if text == "" {
		text = phrase.Text
	}
	speech, err := s.client.Synthesize(ctx, text)
	if err != nil {
		return err
	}

	started := time.Now()
	if onStart != nil {
		onStart(started)
	}

	if speech.Duration <= 0 {
		return nil
	}

	timer := time.NewTimer(speech.Duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var _ usecase.Speaker = (*TTSSpeaker)(nil)
