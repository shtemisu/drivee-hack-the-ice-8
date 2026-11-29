package usecase

import (
	"context"
	"fmt"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
)

// Stats — счётчики обработки смены.
type Stats struct {
	Snapshots     int `json:"snapshots"`
	Notifications int `json:"notifications"`
	Exposures     int `json:"exposures"`
	Recommended   int `json:"recommended"`
	Skipped       int `json:"skipped"`
	Filtered      int `json:"filtered"`
	Outliers      int `json:"outliers"`
	Missing       int `json:"missingOrders"`
}

type session struct {
	shift    domain.Shift
	settings domain.DriverSettings
	seen     map[int]struct{}
	stats    Stats
}

// Recommend — ядро сервиса рекомендаций.
// Оно не знает про CSV, БД, TTS и WebSocket.
type Recommend struct {
	model    domain.PricingModel
	settings SettingsProvider
	sink     PhraseSink

	mu       sync.Mutex
	sessions map[int]*session
}

func NewRecommend(model domain.PricingModel, settings SettingsProvider, sink PhraseSink) *Recommend {
	return &Recommend{
		model:    model,
		settings: settings,
		sink:     sink,
		sessions: make(map[int]*session),
	}
}

// StartSession загружает настройки водителя и создаёт сессию смены.
// Если настройки недоступны, работаем с нулевыми: глобальное правило
// всё равно применяется, личные фильтры просто не сужают список.
func (r *Recommend) StartSession(ctx context.Context, shift domain.Shift) error {
	settings, err := r.settings.Get(ctx, shift.DriverID)
	if err != nil {
		settings = domain.DriverSettings{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.sessions[shift.ID] = &session{
		shift:    shift,
		settings: settings,
		seen:     make(map[int]struct{}),
	}
	return nil
}

func (r *Recommend) OnFeed(ctx context.Context, snapshot domain.FeedSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[snapshot.ShiftID]
	if !ok {
		return fmt.Errorf("session for shift %d is not started", snapshot.ShiftID)
	}

	s.stats.Snapshots++
	for _, offer := range snapshot.Offers {
		if err := r.handle(ctx, s, offer.OrderID, offer.PickupMeters(),
			snapshot.TS, snapshot.AvailableUntil); err != nil {
			return err
		}
	}
	return nil
}

func (r *Recommend) OnNotification(ctx context.Context, n domain.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[n.ShiftID]
	if !ok {
		return fmt.Errorf("session for shift %d is not started", n.ShiftID)
	}

	s.stats.Notifications++
	return r.handle(ctx, s, n.OrderID, n.PickupM, n.SentTS, n.ExpiresAt)
}

func (r *Recommend) handle(
	ctx context.Context,
	s *session,
	orderID int,
	pickupM int,
	eventTS, availableUntil time.Time,
) error {
	s.stats.Exposures++

	if _, exists := s.seen[orderID]; exists {
		return nil
	}
	s.seen[orderID] = struct{}{}

	order, ok := s.shift.Orders[orderID]
	if !ok {
		s.stats.Missing++
		return nil
	}
	if order.IsOutlier() {
		s.stats.Outliers++
		return nil
	}

	evaluation := domain.Evaluate(order, pickupM, eventTS, r.model)
	if !evaluation.PriceOK {
		s.stats.Skipped++
		return nil
	}

	// Настройки только сужают список. Если заказ не прошёл глобальное
	// правило — молчим, даже если он идеально подходит водителю.
	if !s.settings.Allows(order) {
		s.stats.Filtered++
		return nil
	}

	threshold := evaluation.Threshold
	if s.settings.DesiredEarningsPerHour > threshold {
		threshold = s.settings.DesiredEarningsPerHour
	}
	if evaluation.Rate < threshold {
		s.stats.Skipped++
		return nil
	}

	if availableUntil.IsZero() {
		availableUntil = eventTS
	}

	phrase := domain.Phrase{
		OrderID:        orderID,
		Text:           makePhrase(order, pickupM),
		Action:         domain.ActionRecommend,
		EventTS:        eventTS,
		AvailableUntil: availableUntil,
		Rate:           evaluation.Rate,
		Priority:       s.settings.Priority(order),
	}

	if err := r.sink.Offer(ctx, phrase); err != nil {
		return fmt.Errorf("offer phrase for order %d: %w", orderID, err)
	}
	s.stats.Recommended++
	return nil
}

// Stats возвращает копию счётчиков сессии.
func (r *Recommend) Stats(shiftID int) Stats {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[shiftID]
	if !ok {
		return Stats{}
	}
	return s.stats
}

func makePhrase(order domain.Order, pickupM int) string {
	if pickupM > 0 {
		return fmt.Sprintf("Бери: %.1f км, %d ₽", float64(pickupM)/1000, order.PassengerPrice)
	}
	return fmt.Sprintf("Бери: %d ₽", order.PassengerPrice)
}
