package ws

import (
	"fmt"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

// Форматы времени из контракта фронта.
const (
	eventTimeLayout   = "2006-01-02T15:04:05"
	startedTimeLayout = "2006-01-02T15:04:05.000"
)

// --- Клиент → сервер -------------------------------------------------

type clientEnvelope struct {
	Type string `json:"type"`
}

type startMessage struct {
	Type     string `json:"type"`
	ShiftID  int    `json:"shiftId"`
	DriverID int    `json:"driverId"`
	Mode     string `json:"mode"`
}

type feedMessage struct {
	Type  string    `json:"type"`
	Event feedEvent `json:"event"`
}

type feedEvent struct {
	Type               string      `json:"type"`
	TS                 string      `json:"ts"`
	OffsetMs           int64       `json:"offsetMs"`
	ValidUntilOffsetMs int64       `json:"validUntilOffsetMs"`
	DriverZone         string      `json:"driverZone"`
	RadiusM            int         `json:"radiusM"`
	Offers             []feedOffer `json:"offers"`
}

type feedOffer struct {
	OrderID int  `json:"orderId"`
	PickupM *int `json:"pickupM"`
}

type notificationMessage struct {
	Type  string            `json:"type"`
	Event notificationEvent `json:"event"`
}

type notificationEvent struct {
	Type              string `json:"type"`
	TS                string `json:"ts"`
	OffsetMs          int64  `json:"offsetMs"`
	ExpiresAtOffsetMs int64  `json:"expiresAtOffsetMs"`
	OrderID           int    `json:"orderId"`
	PickupM           int    `json:"pickupM"`
	Price             int    `json:"price"`
	Wave              int    `json:"wave"`
	DriverZone        string `json:"driverZone"`
}

type commandMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
	TS   string `json:"ts"`
}

type audioCommandMessage struct {
	Type        string `json:"type"`
	AudioBase64 string `json:"audioBase64"`
	SampleRate  int    `json:"sampleRate"`
	TS          string `json:"ts"`
	// FinishedAtMs — реальное время окончания записи (unix ms). Нужно,
	// чтобы log.csv честно мерил задержку «водитель закончил → помощник ответил».
	FinishedAtMs int64 `json:"finishedAtMs"`
	// Auto — микрофон включился сам после рекомендации. В этом режиме
	// принимаем только ответ по заказу, а не случайно услышанные настройки.
	Auto bool `json:"auto"`
	// AutoListen — запись велась постоянным прослушиванием. В этом
	// режиме микрофон может слышать сам помощника; такие команды
	// отбрасываем. PTT (AutoListen=false) не ограничиваем.
	AutoListen bool `json:"autoListen"`
	// OrderID — заказ, к которому относится голосовая команда. Фиксирует
	// цель на момент начала речи, даже если лента успела уйти вперёд.
	OrderID int `json:"orderId,omitempty"`
}

type settingsUpdateMessage struct {
	Type     string                `json:"type"`
	Settings domain.DriverSettings `json:"settings"`
}

// --- Сервер → клиент ------------------------------------------------

type readyMessage struct {
	Type      string                `json:"type"`
	SessionID string                `json:"sessionId"`
	TTS       bool                  `json:"tts"`
	STT       bool                  `json:"stt"`
	Settings  domain.DriverSettings `json:"settings"`
}

type phraseMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	OrderID   *int   `json:"orderId"`
	Action    string `json:"action"`
	Text      string `json:"text"`
	Bid       int    `json:"bid"`
	// Source — feed | notification. Заполняется для рекомендаций.
	Source      string  `json:"source,omitempty"`
	Reservation int     `json:"reservation,omitempty"`
	WinChance   float64 `json:"winChance,omitempty"`
	TS          string  `json:"ts"`
	StartedAt   string  `json:"startedAt"`
	AudioURL    string  `json:"audioUrl,omitempty"`
}

type statsMessage struct {
	Type      string        `json:"type"`
	SessionID string        `json:"sessionId"`
	Stats     usecase.Stats `json:"stats"`
}

type transcriptMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	Final     bool   `json:"final"`
	TS        string `json:"ts"`
	Engine    string `json:"engine,omitempty"`
	LatencyMs int    `json:"latencyMs,omitempty"`
}

type stateMessage struct {
	Type     string `json:"type"`
	Quiet    bool   `json:"quiet"`
	Speaking bool   `json:"speaking"`
	Queue    int    `json:"queue"`
}

type settingsMessage struct {
	Type      string                `json:"type"`
	SessionID string                `json:"sessionId"`
	Settings  domain.DriverSettings `json:"settings"`
}

type errorMessage struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// --- Преобразования -------------------------------------------------

func feedSnapshot(shiftID, driverID int, event feedEvent) (domain.FeedSnapshot, error) {
	ts, err := parseEventTime(event.TS)
	if err != nil {
		return domain.FeedSnapshot{}, fmt.Errorf("feed ts: %w", err)
	}

	availableUntil := ts
	if valid := event.ValidUntilOffsetMs - event.OffsetMs; valid > 0 {
		availableUntil = ts.Add(time.Duration(valid) * time.Millisecond)
	}

	offers := make([]domain.Offer, 0, len(event.Offers))
	for _, offer := range event.Offers {
		offers = append(offers, domain.Offer{
			OrderID: offer.OrderID,
			PickupM: offer.PickupM,
		})
	}

	return domain.FeedSnapshot{
		ShiftID:        shiftID,
		DriverID:       driverID,
		TS:             ts,
		AvailableUntil: availableUntil,
		DriverZone:     event.DriverZone,
		RadiusM:        event.RadiusM,
		Offers:         offers,
	}, nil
}

func notification(shiftID, driverID int, event notificationEvent) (domain.Notification, error) {
	ts, err := parseEventTime(event.TS)
	if err != nil {
		return domain.Notification{}, fmt.Errorf("notification ts: %w", err)
	}

	ttl := time.Duration(event.ExpiresAtOffsetMs-event.OffsetMs) * time.Millisecond
	if ttl <= 0 {
		ttl = 10 * time.Second
	}

	return domain.Notification{
		ShiftID:    shiftID,
		DriverID:   driverID,
		OrderID:    event.OrderID,
		SentTS:     ts,
		ExpiresAt:  ts.Add(ttl),
		DriverZone: event.DriverZone,
		Price:      event.Price,
		PickupM:    event.PickupM,
		Wave:       event.Wave,
	}, nil
}

func parseEventTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed, nil
	}
	parsed, err := time.ParseInLocation(eventTimeLayout, value, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("unsupported time %q", value)
	}
	return parsed, nil
}

func parseOptionalTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return parseEventTime(value)
}

func settingsView(settings domain.DriverSettings) domain.DriverSettings {
	// В контракте это массивы, а не null.
	if settings.IgnoreZones == nil {
		settings.IgnoreZones = []string{}
	}
	if settings.PriorityZones == nil {
		settings.PriorityZones = []string{}
	}
	return settings
}

func orderIDPointer(orderID int) *int {
	if orderID == 0 {
		return nil
	}
	return &orderID
}
