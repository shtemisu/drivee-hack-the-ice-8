package usecase

import (
	"context"
	"time"

	"personal-ai-assistant/internal/domain"
)

// Clock — источник времени, чтобы usecase можно было тестировать.
type Clock interface {
	Now() time.Time
}

// SettingsProvider отдаёт настройки водителя. Реализация может быть
// статической, из PostgreSQL или из кэша.
type SettingsProvider interface {
	Get(ctx context.Context, driverID int) (domain.DriverSettings, error)
}

// Recorder пишет log.csv. Реализация — infrastructure/recorder.
type Recorder interface {
	Record(ctx context.Context, record Record) error
}

// Record — одна строка лога.
type Record struct {
	TS      time.Time
	OrderID int
	Action  domain.Action
	Text    string
	RealTS  time.Time
	Bid     int
}

// PhraseSink принимает одобренные фразы. В режиме decision это прямая
// запись в лог, в режиме speech — очередь политики озвучки.
type PhraseSink interface {
	Offer(ctx context.Context, phrase domain.Phrase) error
}

// Speaker — адаптер к TTS. Пока не используется, но контракт нужен
// политике озвучки.
type Speaker interface {
	Speak(ctx context.Context, text string, onStart func(startedAt time.Time)) error
}

// ShiftRepository загружает смену из внешнего источника.
type ShiftRepository interface {
	LoadShift(ctx context.Context, shiftID int) (domain.Shift, error)
}
