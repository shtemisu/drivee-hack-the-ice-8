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

// SettingsStore умеет ещё и сохранять изменения из голосовых команд.
// PostgreSQL-реализация появится, когда другой разработчик отдаст БД;
// пока используется infrastructure/settings.Memory.
type SettingsStore interface {
	SettingsProvider
	Update(ctx context.Context, driverID int, settings domain.DriverSettings) error
}

// SpeechControl — то, что диспетчеру нужно от политики озвучки.
// Узкий интерфейс: команда «тихо» не должна знать про очередь и TTS.
type SpeechControl interface {
	SetQuiet(quiet bool)
}

// Recorder пишет log.csv. Реализация — infrastructure/recorder.
type Recorder interface {
	Record(ctx context.Context, record Record) error
}

// Record — одна строка лога.
type Record struct {
	TS      time.Time
	Speaker string // "assistant" или "driver"; пусто = assistant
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

// Speaker — адаптер к TTS. Получает всю фразу, а не только текст:
// WebSocket-спикеру нужны orderId, action и время события, чтобы
// отправить фронту assistant.phrase.
type Speaker interface {
	Speak(ctx context.Context, phrase domain.Phrase, onStart func(startedAt time.Time)) error
}

// ShiftRepository загружает смену из внешнего источника.
type ShiftRepository interface {
	LoadShift(ctx context.Context, shiftID int) (domain.Shift, error)
}

// ZoneAdvice — куда ехать и сколько там заказов.
type ZoneAdvice struct {
	Zone          string
	Orders        int
	AvgPrice      float64
	CurrentOrders int
	DistanceKm    float64
	EtaMinutes    int
}

// TimeAdvice — когда в текущей зоне обычно больше заказов.
type TimeAdvice struct {
	Hour          int
	Minute        int
	Orders        int
	CurrentOrders int
}

// ZoneAdvisor отвечает на вопросы о спросе. Данные — zone_demand.csv
// и zone_distances.csv; реализация в infrastructure/demand.
type ZoneAdvisor interface {
	BestZone(currentZone string, at time.Time) (ZoneAdvice, bool)
	BestTime(zone string, at time.Time) (TimeAdvice, bool)
}
