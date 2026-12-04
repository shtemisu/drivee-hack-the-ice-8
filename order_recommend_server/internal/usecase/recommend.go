package usecase

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
)

// Источники заказа. В лог и панель попадает, откуда пришла рекомендация.
const (
	SourceFeed         = "feed"
	SourceNotification = "notification"
)

// Stats — счётчики обработки смены.
type Stats struct {
	Snapshots     int `json:"snapshots"`
	Notifications int `json:"notifications"`
	Exposures     int `json:"exposures"`
	OrdersTotal   int `json:"ordersTotal"`
	OrdersSeen    int `json:"ordersSeen"`
	Profitable    int `json:"profitable"`
	Recommended   int `json:"recommended"`
	Almost        int `json:"almost"`
	Skipped       int `json:"skipped"`
	Filtered      int `json:"filtered"`
	Outliers      int `json:"outliers"`
	Missing       int `json:"missingOrders"`
	// Откуда пришли именно рекомендации «бери».
	RecommendedFeed         int `json:"recommendedFeed"`
	RecommendedNotification int `json:"recommendedNotification"`
	// Почему выгодных по формуле больше, чем рекомендаций:
	// часть отсеяли личные фильтры, часть не прошла по цене водителя
	// (желаемый заработок / минимальная цена).
	ProfitableFiltered         int `json:"profitableFiltered"`
	ProfitableBelowReservation int `json:"profitableBelowReservation"`
}

type session struct {
	shift    domain.Shift
	settings domain.DriverSettings
	// seen — уникальные заказы для счётчиков.
	seen map[int]struct{}
	// announced — по этим заказам уже сказали фразу; повторно не озвучиваем.
	// Остальные заказы переоцениваем на каждом снимке: подача и слот времени
	// могли измениться, и заказ мог стать выгодным.
	announced                  map[int]struct{}
	profitable                 map[int]struct{}
	profitableFiltered         map[int]struct{}
	profitableBelowReservation map[int]struct{}
	stats                      Stats
	lastOrderID                int
	// lastOrderUntil — до какого времени смены заказ ещё был в ленте
	// или уведомлении. По нему команда «бери» после исчезновения заказа
	// отклоняется, а не применяется к невидимому заказу.
	lastOrderUntil time.Time
}

// Recommend — ядро сервиса рекомендаций.
// Оно не знает про CSV, БД, TTS и WebSocket.
type Recommend struct {
	model    domain.PricingModel
	settings SettingsProvider
	sink     PhraseSink

	mu       sync.Mutex
	sessions map[int]*session

	// trackOnOffer=true — sink доставляет фразу сразу (decision-режим).
	// В speech-режиме фраза сначала попадает в очередь политики и может
	// быть выброшена, поэтому последний заказ фиксируем в момент речи.
	trackOnOffer bool
}

func NewRecommend(model domain.PricingModel, settings SettingsProvider, sink PhraseSink) *Recommend {
	return &Recommend{
		model:        model,
		settings:     settings,
		sink:         sink,
		sessions:     make(map[int]*session),
		trackOnOffer: true,
	}
}

// SetTrackOnOffer переключает, когда запоминать последний заказ:
// при постановке в очередь (true) или в момент реальной доставки (false).
func (r *Recommend) SetTrackOnOffer(track bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.trackOnOffer = track
}

// StartSession загружает настройки водителя и создаёт сессию смены.
// Если настройки недоступны, работаем с нулевыми: глобальное правило
// всё равно применяется, личные фильтры просто не сужают список.
func (r *Recommend) StartSession(ctx context.Context, shift domain.Shift) error {
	settings, err := r.settings.Get(ctx, shift.DriverID)
	if err != nil {
		settings = domain.DefaultDriverSettings()
	}
	settings = domain.NormalizeDriverSettings(settings)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.sessions[shift.ID] = &session{
		shift:                      shift,
		settings:                   cloneSettings(settings),
		seen:                       make(map[int]struct{}),
		announced:                  make(map[int]struct{}),
		profitable:                 make(map[int]struct{}),
		profitableFiltered:         make(map[int]struct{}),
		profitableBelowReservation: make(map[int]struct{}),
		stats:                      Stats{OrdersTotal: len(shift.Orders)},
	}
	return nil
}

// EndSession освобождает состояние смены после проигрывания.
func (r *Recommend) EndSession(shiftID int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, shiftID)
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
			snapshot.TS, snapshot.AvailableUntil, SourceFeed); err != nil {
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
	return r.handle(ctx, s, n.OrderID, n.PickupM, n.SentTS, n.ExpiresAt, SourceNotification)
}

func (r *Recommend) handle(
	ctx context.Context,
	s *session,
	orderID int,
	pickupM int,
	eventTS, availableUntil time.Time,
	source string,
) error {
	s.stats.Exposures++

	// Заказ всё ещё в ленте — продлеваем его доступность. Иначе «бери»
	// через пару секунд после рекомендации ошибочно считалось бы опоздавшим.
	if s.lastOrderID == orderID && !availableUntil.IsZero() {
		s.lastOrderUntil = availableUntil
	}

	// По этому заказу уже сказали «бери»/«почти» — не повторяемся.
	if _, announced := s.announced[orderID]; announced {
		return nil
	}

	firstSeen := false
	if _, exists := s.seen[orderID]; !exists {
		s.seen[orderID] = struct{}{}
		s.stats.OrdersSeen = len(s.seen)
		firstSeen = true
	}

	order, ok := s.shift.Orders[orderID]
	if !ok {
		if firstSeen {
			s.stats.Missing++
		}
		return nil
	}
	if order.IsOutlier() {
		if firstSeen {
			s.stats.Outliers++
		}
		return nil
	}

	evaluation := domain.Evaluate(order, pickupM, eventTS, r.model)
	if !evaluation.PriceOK {
		if firstSeen {
			s.stats.Skipped++
		}
		return nil
	}

	// Глобальная цена-резерв: p40 + стоимость подачи, без личных настроек.
	globalReservation := reservationPrice(
		order, pickupM, eventTS, evaluation.Threshold, r.model, 0,
	)
	profitable := order.PassengerPrice >= globalReservation
	if profitable {
		if _, counted := s.profitable[orderID]; !counted {
			s.profitable[orderID] = struct{}{}
			s.stats.Profitable++
		}
	}

	// Настройки только сужают список. В режиме стандартной формулы
	// личные фильтры полностью игнорируются.
	personal := !s.settings.DisablePersonalSettings
	if personal && !s.settings.Allows(order, pickupM) {
		if profitable {
			if _, counted := s.profitableFiltered[orderID]; !counted {
				s.profitableFiltered[orderID] = struct{}{}
				s.stats.ProfitableFiltered++
			}
		}
		s.stats.Filtered++
		return nil
	}

	threshold := evaluation.Threshold
	minPrice := 0
	priority := 0
	if personal {
		if s.settings.DesiredEarningsPerHour > threshold {
			threshold = s.settings.DesiredEarningsPerHour
		}
		minPrice = s.settings.MinPrice
		priority = s.settings.Priority(order)
	}

	// Цена, при которой заказ устраивает водителя: нужный rate + подача.
	reservation := reservationPrice(order, pickupM, eventTS, threshold, r.model, minPrice)
	if order.PassengerPrice < reservation {
		if profitable {
			if _, counted := s.profitableBelowReservation[orderID]; !counted {
				s.profitableBelowReservation[orderID] = struct{}{}
				s.stats.ProfitableBelowReservation++
			}
		}
		s.stats.Skipped++
		return nil
	}

	if availableUntil.IsZero() {
		availableUntil = eventTS
	}

	pickupS := r.model.PickupSeconds(pickupM)
	phrase := domain.Phrase{
		OrderID:        orderID,
		Text:           makePhrase(order, pickupM),
		Speech:         recommendationSpeech(order, pickupM),
		Action:         domain.ActionRecommend,
		Bid:            order.PassengerPrice,
		Source:         source,
		Reservation:    reservation,
		WinChance:      winChance(source, pickupS),
		EventTS:        eventTS,
		AvailableUntil: availableUntil,
		Rate:           evaluation.Rate,
		Priority:       priority,
	}

	// Запоминаем заказ до озвучки: если TTS упал, водитель всё равно
	// слышал/видел рекомендацию и может сказать «бери» или «ставь».
	if r.trackOnOffer {
		s.lastOrderID = orderID
		s.lastOrderUntil = availableUntil
	}

	if err := r.sink.Offer(ctx, phrase); err != nil {
		return fmt.Errorf("offer phrase for order %d: %w", orderID, err)
	}
	// В decision-режиме фраза доставляется сразу. В speech-режиме она
	// может быть выброшена очередью/TTL/тихим режимом, поэтому отмечаем
	// заказ озвученным только когда политика реально начала речь.
	if r.trackOnOffer {
		s.announced[orderID] = struct{}{}
		s.stats.Recommended++
		if source == SourceNotification {
			s.stats.RecommendedNotification++
		} else {
			s.stats.RecommendedFeed++
		}
	}
	return nil
}

// pickupCostPerKm — стоимость подачи: бензин и износ на путь до пассажира.
const pickupCostPerKm = 10.0

// reservationPrice — минимальная цена, которая устраивает водителя:
// нужный rate за время подача + поездка + простой плюс стоимость подачи.
// Если цена пассажира ниже — сделки, устраивающей обоих, нет.
func reservationPrice(
	order domain.Order,
	pickupM int,
	at time.Time,
	threshold float64,
	model domain.PricingModel,
	minPrice int,
) int {
	pickupS := model.PickupSeconds(pickupM)
	idleS := model.IdleSeconds(order.ToZone, domain.ArrivalTime(order, pickupS, at))
	timeS := pickupS + float64(order.TripDurationS) + idleS

	required := 0
	if timeS > 0 && threshold > 0 {
		required = int(math.Ceil(threshold * timeS / 3600))
	}
	cost := int(math.Ceil(pickupCostPerKm * float64(pickupM) / 1000))
	value := required + cost
	if minPrice > value {
		value = minPrice
	}
	return value
}

// winChance — историческая доля выигрыша при ставке по цене пассажира.
// Значения из data/processed/engine/win_lookup.csv (бины по времени подачи).
func winChance(source string, pickupS float64) float64 {
	minutes := pickupS / 60
	if source == SourceNotification {
		switch {
		case minutes < 3:
			return 0.68
		case minutes < 6:
			return 0.65
		case minutes < 10:
			return 0.62
		case minutes < 15:
			return 0.46
		default:
			return 0.40
		}
	}
	switch {
	case minutes < 3:
		return 0.56
	case minutes < 6:
		return 0.49
	case minutes < 10:
		return 0.43
	case minutes < 15:
		return 0.45
	case minutes < 30:
		return 0.29
	default:
		return 0.29
	}
}

// SetLastOrder фиксирует заказ, который реально ушёл водителю.
// Нужен speech-режиму: политика может выбросить фразу из очереди,
// и тогда команда не должна применяться к невидимому заказу.
func (r *Recommend) SetLastOrder(shiftID, orderID int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if s, ok := r.sessions[shiftID]; ok {
		// Тот же заказ — сохраняем известное время доступности.
		if s.lastOrderID != orderID {
			s.lastOrderUntil = time.Time{}
		}
		s.lastOrderID = orderID
	}
}

// SetLastOrderUntil фиксирует заказ вместе с моментом, когда он
// перестанет быть доступен. Вызывается из политики в момент речи.
func (r *Recommend) SetLastOrderUntil(shiftID, orderID int, until time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if s, ok := r.sessions[shiftID]; ok {
		s.lastOrderID = orderID
		s.lastOrderUntil = until
	}
}

// LastOrderUntil — момент, после которого последний заказ считается
// ушедшим. Нулевое время означает «неизвестно».
func (r *Recommend) LastOrderUntil(shiftID int) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[shiftID]
	if !ok {
		return time.Time{}
	}
	return s.lastOrderUntil
}

// MarkAnnounced вызывается, когда фраза реально начала звучать.
// До этого заказ можно предлагать снова, если очередь его выбросила.
func (r *Recommend) MarkAnnounced(shiftID, orderID int, source string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[shiftID]
	if !ok {
		return
	}
	if _, done := s.announced[orderID]; done {
		return
	}
	s.announced[orderID] = struct{}{}
	s.stats.Recommended++
	if source == SourceNotification {
		s.stats.RecommendedNotification++
	} else {
		s.stats.RecommendedFeed++
	}
}

// LastOrder возвращает заказ, который ассистент рекомендовал последним.
// Именно к нему относятся команды «бери», «пропусти» и «ставь».
func (r *Recommend) LastOrder(shiftID int) (domain.Order, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[shiftID]
	if !ok || s.lastOrderID == 0 {
		return domain.Order{}, false
	}
	order, ok := s.shift.Orders[s.lastOrderID]
	return order, ok
}

// ClearLastOrder вызывается после accept/skip: заказ отработан,
// повторная команда не должна применяться к нему ещё раз.
func (r *Recommend) ClearLastOrder(shiftID int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if s, ok := r.sessions[shiftID]; ok {
		s.lastOrderID = 0
		s.lastOrderUntil = time.Time{}
	}
}

// UpdateSettings меняет настройки активной сессии. Следующие события
// ленты уже используют новые фильтры.
func (r *Recommend) UpdateSettings(shiftID int, settings domain.DriverSettings) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if s, ok := r.sessions[shiftID]; ok {
		s.settings = cloneSettings(settings)
	}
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
	tripKm := float64(order.TripDistanceM) / 1000
	if pickupM > 0 {
		return fmt.Sprintf(
			"Бери: %d ₽, подача %.1f км, маршрут %.1f км",
			order.PassengerPrice, float64(pickupM)/1000, tripKm,
		)
	}
	return fmt.Sprintf("Бери: %d ₽, маршрут %.1f км", order.PassengerPrice, tripKm)
}

// recommendationSpeech — короткая фраза: цена, подача и длина маршрута.
// Без «Выгодно» и лишних слов: TTS говорит быстрее, водитель раньше
// освобождает микрофон.
func recommendationSpeech(order domain.Order, _ int) string {
	// В озвучке — только цена и длина маршрута: короче и быстрее.
	// Подача остаётся в тексте карточки/панели.
	if order.TripDistanceM <= 0 {
		// Нет длины маршрута в данных — не произносим «0 метров».
		return fmt.Sprintf("%d рублей.", order.PassengerPrice)
	}
	return fmt.Sprintf(
		"%d рублей. Маршрут %s.",
		order.PassengerPrice,
		shortDistanceSpeech(order.TripDistanceM),
	)
}

func shortDistanceSpeech(meters int) string {
	if meters < 1000 {
		return fmt.Sprintf("%d %s", meters, metersWord(meters))
	}
	km := int(math.Round(float64(meters) / 1000))
	if km < 1 {
		km = 1
	}
	return fmt.Sprintf("%d %s", km, kilometersWord(km))
}

func rublesWord(n int) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return "рубль"
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return "рубля"
	default:
		return "рублей"
	}
}
