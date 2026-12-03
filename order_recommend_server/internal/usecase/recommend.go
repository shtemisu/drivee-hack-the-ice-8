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
	// часть отсеяли личные фильтры, часть стала «почти» из-за желаемого
	// заработка или слишком дальней подачи.
	ProfitableFiltered int `json:"profitableFiltered"`
	ProfitableAlmost   int `json:"profitableAlmost"`
}

type session struct {
	shift    domain.Shift
	settings domain.DriverSettings
	// seen — уникальные заказы для счётчиков.
	seen map[int]struct{}
	// announced — по этим заказам уже сказали фразу; повторно не озвучиваем.
	// Остальные заказы переоцениваем на каждом снимке: подача и слот времени
	// могли измениться, и заказ мог стать выгодным.
	announced          map[int]struct{}
	profitable         map[int]struct{}
	profitableFiltered map[int]struct{}
	profitableAlmost   map[int]struct{}
	stats              Stats
	lastOrderID        int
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
		shift:              shift,
		settings:           cloneSettings(settings),
		seen:               make(map[int]struct{}),
		announced:          make(map[int]struct{}),
		profitable:         make(map[int]struct{}),
		profitableFiltered: make(map[int]struct{}),
		profitableAlmost:   make(map[int]struct{}),
		stats:              Stats{OrdersTotal: len(shift.Orders)},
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
	if evaluation.Profitable {
		if _, counted := s.profitable[orderID]; !counted {
			s.profitable[orderID] = struct{}{}
			s.stats.Profitable++
		}
	}
	if !evaluation.PriceOK {
		if firstSeen {
			s.stats.Skipped++
		}
		return nil
	}

	// Настройки только сужают список. Если заказ не прошёл глобальное
	// правило — молчим, даже если он идеально подходит водителю.
	// В режиме стандартной формулы личные фильтры полностью игнорируются.
	personal := !s.settings.DisablePersonalSettings
	if personal && !s.settings.Allows(order, pickupM) {
		if evaluation.Profitable {
			if _, counted := s.profitableFiltered[orderID]; !counted {
				s.profitableFiltered[orderID] = struct{}{}
				s.stats.ProfitableFiltered++
			}
		}
		s.stats.Filtered++
		return nil
	}

	threshold := evaluation.Threshold
	bidSettings := domain.DriverSettings{}
	priority := 0
	if personal {
		if s.settings.DesiredEarningsPerHour > threshold {
			threshold = s.settings.DesiredEarningsPerHour
		}
		bidSettings = s.settings
		priority = s.settings.Priority(order)
	}

	if availableUntil.IsZero() {
		availableUntil = eventTS
	}

	bid := suggestedBid(order, pickupM, eventTS, threshold, r.model, bidSettings)

	// Заказ не дотягивает до порога, но ставка может его вытянуть.
	// Показываем только разумные надбавки, иначе это уже другой заказ.
	if evaluation.Rate < threshold {
		if evaluation.Profitable {
			if _, counted := s.profitableAlmost[orderID]; !counted {
				s.profitableAlmost[orderID] = struct{}{}
				s.stats.ProfitableAlmost++
			}
		}
		// Далеко на подачу — даже надбавка не делает заказ привлекательным.
		if pickupM > maxAlmostPickupM {
			s.stats.Skipped++
			return nil
		}
		if bid <= order.PassengerPrice ||
			float64(bid) > float64(order.PassengerPrice)*maxAlmostBidPremium {
			s.stats.Skipped++
			return nil
		}

		phrase := domain.Phrase{
			OrderID:        orderID,
			Text:           fmt.Sprintf("Почти: ставь %d ₽", bid),
			Speech:         fmt.Sprintf("Ставь %d %s.", bid, rublesWord(bid)),
			Action:         domain.ActionBid,
			Bid:            bid,
			Source:         source,
			EventTS:        eventTS,
			AvailableUntil: availableUntil,
			Rate:           evaluation.Rate,
			Priority:       priority,
		}

		if r.trackOnOffer {
			s.lastOrderID = orderID
		}
		if err := r.sink.Offer(ctx, phrase); err != nil {
			return fmt.Errorf("offer bid phrase for order %d: %w", orderID, err)
		}
		s.announced[orderID] = struct{}{}
		s.stats.Almost++
		return nil
	}

	phrase := domain.Phrase{
		OrderID:        orderID,
		Text:           makePhrase(order, pickupM),
		Speech:         fmt.Sprintf("Бери %d %s. Выгодно", order.PassengerPrice, rublesWord(order.PassengerPrice)),
		Action:         domain.ActionRecommend,
		Bid:            bid,
		Source:         source,
		EventTS:        eventTS,
		AvailableUntil: availableUntil,
		Rate:           evaluation.Rate,
		Priority:       priority,
	}

	// Запоминаем заказ до озвучки: если TTS упал, водитель всё равно
	// слышал/видел рекомендацию и может сказать «бери» или «ставь».
	if r.trackOnOffer {
		s.lastOrderID = orderID
	}

	if err := r.sink.Offer(ctx, phrase); err != nil {
		return fmt.Errorf("offer phrase for order %d: %w", orderID, err)
	}
	s.announced[orderID] = struct{}{}
	s.stats.Recommended++
	if source == SourceNotification {
		s.stats.RecommendedNotification++
	} else {
		s.stats.RecommendedFeed++
	}
	return nil
}

// maxAlmostBidPremium — максимальная надбавка к цене пассажира,
// при которой ещё имеет смысл советовать ставку.
const maxAlmostBidPremium = 1.5

// maxAlmostPickupM — дальше этой подачи не советуем «почти»-ставку.
// По данным реальных ставок 88% ставок делают при подаче до 2 км,
// а дальше 3 км — меньше 5%. Поднимать цену на 10–20%, чтобы ехать
// 10+ минут на подачу, обычно невыгодно даже если rate дотягивает
// до порога. Для настоящих «бери» ограничения нет: там rate уже высокий.
const maxAlmostPickupM = 2000

// suggestedBid считает минимальную ставку, при которой rate дотянет
// до порога водителя. Ниже цены пассажира не опускаемся: в данных
// таких ставок нет, а P(win) максимален ровно по цене пассажира.
func suggestedBid(
	order domain.Order,
	pickupM int,
	at time.Time,
	threshold float64,
	model domain.PricingModel,
	settings domain.DriverSettings,
) int {
	pickupS := model.PickupSeconds(pickupM)
	idleS := model.IdleSeconds(order.ToZone, domain.ArrivalTime(order, pickupS, at))
	denom := pickupS + float64(order.TripDurationS) + idleS

	value := order.PassengerPrice
	if denom > 0 && threshold > 0 {
		required := int(math.Ceil(threshold * denom / 3600))
		if required > value {
			value = required
		}
	}
	if settings.MinPrice > value {
		value = settings.MinPrice
	}

	// Ставки в данных круглые: 200, 250, 300.
	if value%10 != 0 {
		value = (value/10 + 1) * 10
	}
	return value
}

// SetLastOrder фиксирует заказ, который реально ушёл водителю.
// Нужен speech-режиму: политика может выбросить фразу из очереди,
// и тогда команда не должна применяться к невидимому заказу.
func (r *Recommend) SetLastOrder(shiftID, orderID int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if s, ok := r.sessions[shiftID]; ok {
		s.lastOrderID = orderID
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
	if pickupM > 0 {
		return fmt.Sprintf("Бери: %.1f км, %d ₽", float64(pickupM)/1000, order.PassengerPrice)
	}
	return fmt.Sprintf("Бери: %d ₽", order.PassengerPrice)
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
