package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase/intent"
)

// CommandResult — то, что контроллер отдаёт фронту и голосу.
// Text всегда короткий: ответ водителю должен занимать 1–6 слов.
type CommandResult struct {
	Intent intent.Type `json:"intent"`
	// Text — для интерфейса, Speech — для TTS (без ₽ и сокращений).
	Text    string `json:"text"`
	Speech  string `json:"speech,omitempty"`
	OrderID int    `json:"orderId,omitempty"`
	Bid     int    `json:"bid,omitempty"`
	Quiet   bool   `json:"quiet"`
	// Speak — озвучивать ли ответ. Для «тихо» ответ только текстом,
	// иначе политика уже не сможет его произнести.
	Speak    bool                   `json:"speak"`
	Settings *domain.DriverSettings `json:"settings,omitempty"`
}

// DispatcherDeps — зависимости диспетчера. Он не знает про WebSocket,
// микрофон и базу: только про политику, настройки и текущую сессию.
type DispatcherDeps struct {
	ShiftID   int
	DriverID  int
	Settings  SettingsStore
	Speech    SpeechControl
	Recommend *Recommend
	Recorder  Recorder
	Clock     Clock
	Advisor   ZoneAdvisor
}

// Dispatcher применяет разобранную команду водителя к состоянию смены.
type Dispatcher struct {
	shiftID   int
	driverID  int
	settings  SettingsStore
	speech    SpeechControl
	recommend *Recommend
	recorder  Recorder
	clock     Clock
	advisor   ZoneAdvisor

	settingsMu sync.Mutex
	prefs      domain.DriverSettings

	contextMu sync.Mutex
	zone      string
	zoneTS    time.Time

	// handleMu сериализует команды одной сессии: два одновременных
	// «бери» не должны принять один заказ дважды.
	handleMu sync.Mutex

	mu       sync.Mutex
	quiet    bool
	accepted map[int]domain.Order
}

func NewDispatcher(ctx context.Context, deps DispatcherDeps) (*Dispatcher, error) {
	switch {
	case deps.Settings == nil:
		return nil, errors.New("dispatcher: settings store is required")
	case deps.Speech == nil:
		return nil, errors.New("dispatcher: speech control is required")
	case deps.Recommend == nil:
		return nil, errors.New("dispatcher: recommend service is required")
	case deps.Clock == nil:
		return nil, errors.New("dispatcher: clock is required")
	}

	// Как и Recommend, не валим сессию, если сервис настроек недоступен:
	// глобальное правило работает и с нулевыми настройками. Команды
	// сохранятся, когда хранилище оживёт, либо вернут «Не сохранил».
	prefs, err := deps.Settings.Get(ctx, deps.DriverID)
	if err != nil {
		prefs = domain.DefaultDriverSettings()
	}
	prefs = domain.NormalizeDriverSettings(prefs)

	return &Dispatcher{
		shiftID:   deps.ShiftID,
		driverID:  deps.DriverID,
		settings:  deps.Settings,
		speech:    deps.Speech,
		recommend: deps.Recommend,
		recorder:  deps.Recorder,
		clock:     deps.Clock,
		advisor:   deps.Advisor,
		prefs:     cloneSettings(prefs),
		accepted:  make(map[int]domain.Order),
	}, nil
}

// Handle разбирает текст, применяет команду и пишет две строки в лог:
// command — что сказал водитель, info — что ответил ассистент.
//
// eventTS — время события из replay/WebSocket. Если оно нулевое,
// используется реальное время.
func (d *Dispatcher) Handle(ctx context.Context, text string, eventTS time.Time) (CommandResult, error) {
	return d.HandleAt(ctx, text, eventTS, time.Time{}, false)
}

// HandleAt — как Handle, но spokenAt задаёт реальное время, когда водитель
// закончил говорить. auto=true — микрофон включился сам после рекомендации:
// в этом режиме принимаем только ответ по заказу, а не случайно
// услышанные настройки.
func (d *Dispatcher) HandleAt(
	ctx context.Context,
	text string,
	eventTS, spokenAt time.Time,
	auto bool,
) (CommandResult, error) {
	d.handleMu.Lock()
	defer d.handleMu.Unlock()

	// dataTS — время смены для проверки доступности заказа. Если его нет,
	// eventTS заменяется реальным временем и для TTL уже не годится.
	dataTS := eventTS
	if eventTS.IsZero() {
		eventTS = d.clock.Now()
	}
	parsed := intent.Parse(text)
	// auto больше не ограничивает набор команд: в демо управление только
	// голосом, поэтому во время активной рекомендации можно назвать и
	// настройку, и повторить команду после «Не понял».
	_ = auto

	result, applyErr := d.apply(ctx, parsed, dataTS)
	if result.Speech == "" && result.Text != "" {
		result.Speech = speechText(result.Text)
	}
	// Пустой результат — шум (например, голое число без активного заказа).
	// Не отвечаем и не пишем в лог.
	if result.Text == "" && result.Settings == nil {
		return result, applyErr
	}

	realTS := d.clock.Now()
	driverRealTS := realTS
	if !spokenAt.IsZero() {
		driverRealTS = spokenAt
	}
	if err := d.record(ctx, Record{
		TS:      eventTS,
		Speaker: "driver",
		OrderID: result.OrderID,
		Action:  domain.ActionCommand,
		Text:    text,
		RealTS:  driverRealTS,
		Bid:     result.Bid,
	}); err != nil {
		return result, err
	}
	if err := d.record(ctx, Record{
		TS:      eventTS,
		Speaker: "assistant",
		OrderID: result.OrderID,
		Action:  domain.ActionInfo,
		Text:    result.Speech,
		Bid:     result.Bid,
		RealTS:  realTS,
	}); err != nil {
		return result, err
	}

	return result, applyErr
}

func (d *Dispatcher) apply(
	ctx context.Context,
	parsed intent.Intent,
	dataTS time.Time,
) (CommandResult, error) {
	result := CommandResult{
		Intent: parsed.Type,
		Quiet:  d.isQuiet(),
		Speak:  true,
	}

	switch parsed.Type {
	case intent.Accept, intent.Yes:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			result.Text = "Нет активного заказа"
			return result, nil
		}
		if d.orderGone(dataTS) {
			d.recommend.ClearLastOrder(d.shiftID)
			result.OrderID = order.ID
			result.Text = "Заказ уже ушёл"
			result.Speech = "Заказ уже ушёл."
			return result, nil
		}

		d.mu.Lock()
		d.accepted[order.ID] = order
		d.mu.Unlock()
		d.recommend.ClearLastOrder(d.shiftID)

		result.OrderID = order.ID
		result.Text = fmt.Sprintf("Принял: %d ₽", order.PassengerPrice)
		result.Speech = fmt.Sprintf("Принял %d %s", order.PassengerPrice, rublesWord(order.PassengerPrice))
		return result, nil

	case intent.Skip, intent.No:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			result.Text = "Нет активного заказа"
			return result, nil
		}
		if d.orderGone(dataTS) {
			d.recommend.ClearLastOrder(d.shiftID)
			result.OrderID = order.ID
			result.Text = "Заказ уже ушёл"
			result.Speech = "Заказ уже ушёл."
			return result, nil
		}
		d.recommend.ClearLastOrder(d.shiftID)

		result.OrderID = order.ID
		result.Text = "Пропустил"
		return result, nil

	case intent.Bid:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			// Без активного заказа ставка бессмысленна: не отвечаем,
			// чтобы не реагировать на число/шум в салоне.
			return result, nil
		}
		if d.orderGone(dataTS) {
			d.recommend.ClearLastOrder(d.shiftID)
			result.OrderID = order.ID
			result.Text = "Заказ уже ушёл"
			result.Speech = "Заказ уже ушёл."
			return result, nil
		}

		// STT иногда склеивает лишние числа: «четыре четыреста триста».
		// Даже если глагол «ставь» распознан, сумма всех числительных
		// неверна — выбираем самый правдоподобный вариант по цене заказа.
		amount := chooseBidAmount(
			intent.BidCandidates(parsed.Raw),
			order.PassengerPrice,
			parsed.Amount,
		)
		if amount <= 0 {
			// Без числа используем рекомендованную цену: не переспрашиваем.
			amount = order.RecommendedPrice
			if amount <= 0 {
				amount = order.PassengerPrice
			}
		}
		if amount <= 0 {
			result.OrderID = order.ID
			result.Text = "Скажи сумму"
			return result, nil
		}
		// Защита от шума/галлюцинации STT: «ставь 2» на заказ за 300 ₽ —
		// это не ставка, а случайно распознанный звук.
		if amount < 50 {
			result.OrderID = order.ID
			result.Text = "Слишком низкая ставка"
			result.Speech = "Слишком низкая ставка."
			return result, nil
		}
		// В данных кейса водители не ставят ниже цены пассажира:
		// оптимальная ставка — ровно цена пассажира. Ниже не принимаем.
		if order.PassengerPrice > 0 && amount < order.PassengerPrice {
			result.OrderID = order.ID
			result.Text = "Ставка ниже цены пассажира"
			result.Speech = "Ставка ниже цены пассажира."
			return result, nil
		}
		// Больше 2× цены пассажира — почти наверняка шум/ошибка STT.
		// Такая ставка не должна ни применяться, ни попадать в лог как bid.
		if amount > 1_000_000 ||
			(order.PassengerPrice > 0 && amount > order.PassengerPrice*2) {
			result.OrderID = order.ID
			result.Text = "Слишком большая ставка"
			result.Speech = "Слишком большая ставка."
			return result, nil
		}

		result.OrderID = order.ID
		result.Bid = amount
		result.Text = fmt.Sprintf("Ставлю %d ₽", amount)
		result.Speech = fmt.Sprintf("Ставка %d %s", amount, rublesWord(amount))
		return result, nil

	case intent.ResetPrefs:
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			voice := s.VoiceEnabled
			goal := s.DailyEarningsGoal
			*s = domain.DefaultDriverSettings()
			s.VoiceEnabled = voice
			s.DailyEarningsGoal = goal
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = "Сбросил условия"
		result.Speech = "Сбросил условия."
		return result, nil

	case intent.SetMinPrice:
		if parsed.Amount <= 0 {
			result.Text = "Скажи сумму"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.MinPrice = parsed.Amount
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = fmt.Sprintf("Минимум %d ₽", parsed.Amount)
		result.Speech = fmt.Sprintf("Минимум %d %s", parsed.Amount, rublesWord(parsed.Amount))
		return result, nil

	case intent.SetDesiredEarnings:
		if parsed.Amount <= 0 {
			result.Text = "Скажи сумму"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.DesiredEarningsPerHour = float64(parsed.Amount)
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = fmt.Sprintf("В час %d ₽", parsed.Amount)
		result.Speech = fmt.Sprintf("В час %d %s", parsed.Amount, rublesWord(parsed.Amount))
		return result, nil

	case intent.SetMaxDistance:
		if parsed.DistanceM <= 0 {
			result.Text = "Скажи расстояние"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.MaxOrderDistanceM = parsed.DistanceM
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = "Дистанция до " + formatDistance(parsed.DistanceM)
		result.Speech = "Дистанция " + formatDistanceSpeech(parsed.DistanceM)
		return result, nil

	case intent.SetMaxPickup:
		if parsed.DistanceM <= 0 {
			result.Text = "Скажи расстояние"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.MaxPickupM = parsed.DistanceM
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = "Подача до " + formatDistance(parsed.DistanceM)
		result.Speech = "Подача " + formatDistanceSpeech(parsed.DistanceM)
		return result, nil

	case intent.IgnoreZone:
		if parsed.Zone == "" {
			result.Text = "Скажи зону"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.IgnoreZones = appendUnique(s.IgnoreZones, parsed.Zone)
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = "Без " + zoneLabel(parsed.Zone)
		result.Speech = "Не беру зону " + parsed.Zone
		return result, nil

	case intent.SetDailyGoal:
		if parsed.Amount <= 0 {
			result.Text = "Скажи сумму"
			return result, nil
		}
		settings, err := d.updateSettings(ctx, func(s *domain.DriverSettings) {
			s.DailyEarningsGoal = parsed.Amount
		})
		if err != nil {
			result.Text = "Не сохранил"
			return result, err
		}
		result.Settings = &settings
		result.Text = fmt.Sprintf("Цель %d ₽", parsed.Amount)
		result.Speech = fmt.Sprintf("Цель %d %s", parsed.Amount, rublesWord(parsed.Amount))
		return result, nil

	case intent.Earnings:
		total, count := d.earnings()
		goal := d.currentPrefs().DailyEarningsGoal

		switch {
		case count == 0 && goal > 0:
			result.Text = fmt.Sprintf("Пока 0 из %d ₽", goal)
			result.Speech = fmt.Sprintf("Пока ноль. Цель %d %s", goal, rublesWord(goal))
		case count == 0:
			result.Text = "Пока пусто"
		case goal > 0:
			result.Text = fmt.Sprintf("Заработал %d из %d ₽", total, goal)
			result.Speech = fmt.Sprintf("Заработал %d %s. Цель %d %s",
				total, rublesWord(total), goal, rublesWord(goal))
		case count == 1:
			result.Text = fmt.Sprintf("Заработал %d ₽", total)
			result.Speech = fmt.Sprintf("Заработал %d %s", total, rublesWord(total))
		default:
			result.Text = fmt.Sprintf("Заработал %d ₽ за %d %s", total, count, ordersWord(count))
			result.Speech = fmt.Sprintf("Заработал %d рублей за %d %s", total, count, ordersWord(count))
		}
		return result, nil

	case intent.Quiet:
		d.speech.SetQuiet(true)
		d.setQuiet(true)
		result.Quiet = true
		result.Speak = false
		result.Text = "Молчу"
		return result, nil

	case intent.Speak:
		d.speech.SetQuiet(false)
		d.setQuiet(false)
		result.Quiet = false
		result.Text = "Говорю"
		return result, nil

	case intent.Thanks:
		result.Text = "Пожалуйста"
		result.Speech = "Пожалуйста."
		return result, nil

	case intent.ZoneAdvice:
		zone, at := d.context()
		if d.advisor == nil || zone == "" || at.IsZero() {
			result.Text = "Нет данных по зонам"
			return result, nil
		}
		advice, ok := d.advisor.BestZone(zone, at)
		if !ok {
			result.Text = "Сейчас здесь лучшая зона"
			result.Speech = "Сейчас здесь лучшая зона"
			return result, nil
		}

		if advice.CurrentOrders <= 1 {
			result.Text = fmt.Sprintf("Здесь мало заказов. В зоне %s больше, ехать %d минут.", advice.Zone, advice.EtaMinutes)
			result.Speech = fmt.Sprintf("Здесь мало заказов. В зоне %s больше, ехать %d минут.", advice.Zone, advice.EtaMinutes)
		} else if advice.AvgPrice > 0 {
			result.Text = fmt.Sprintf("Сейчас больше заказов в зоне %s, средний чек %d ₽.",
				advice.Zone, int(advice.AvgPrice))
			result.Speech = fmt.Sprintf("Сейчас больше заказов в зоне %s, средний чек %d рублей.",
				advice.Zone, int(advice.AvgPrice))
		} else {
			result.Text = fmt.Sprintf("Сейчас больше заказов в зоне %s.", advice.Zone)
			result.Speech = fmt.Sprintf("Сейчас больше заказов в зоне %s.", advice.Zone)
		}
		return result, nil

	case intent.Help:
		result.Text = "Бери, ставь, пропусти, тихо"
		return result, nil

	default:
		result.Text = "Не понял"
		return result, nil
	}
}

// SetContext запоминает последнюю зону и время события: по ним
// считаются советы «куда ехать» и «когда будет спрос».
func (d *Dispatcher) SetContext(zone string, at time.Time) {
	d.contextMu.Lock()
	defer d.contextMu.Unlock()
	d.zone = zone
	d.zoneTS = at
}

func (d *Dispatcher) context() (string, time.Time) {
	d.contextMu.Lock()
	defer d.contextMu.Unlock()
	return d.zone, d.zoneTS
}

func (d *Dispatcher) currentPrefs() domain.DriverSettings {
	d.settingsMu.Lock()
	defer d.settingsMu.Unlock()
	return cloneSettings(d.prefs)
}

// SetPrefs применяет настройки, пришедшие из панели, без разбора команды.
func (d *Dispatcher) SetPrefs(settings domain.DriverSettings) {
	d.settingsMu.Lock()
	defer d.settingsMu.Unlock()

	d.prefs = cloneSettings(settings)
	d.recommend.UpdateSettings(d.shiftID, settings)
}

func (d *Dispatcher) updateSettings(
	ctx context.Context,
	mutate func(*domain.DriverSettings),
) (domain.DriverSettings, error) {
	d.settingsMu.Lock()
	defer d.settingsMu.Unlock()

	next := cloneSettings(d.prefs)
	mutate(&next)

	if err := d.settings.Update(ctx, d.driverID, next); err != nil {
		return domain.DriverSettings{}, fmt.Errorf("update driver settings: %w", err)
	}
	d.recommend.UpdateSettings(d.shiftID, next)
	d.prefs = next

	return cloneSettings(next), nil
}

func (d *Dispatcher) earnings() (total, count int) {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, order := range d.accepted {
		total += order.PassengerPrice
	}
	return total, len(d.accepted)
}

func (d *Dispatcher) isQuiet() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.quiet
}

func (d *Dispatcher) setQuiet(quiet bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.quiet = quiet
}

func chooseBidAmount(candidates []int, passengerPrice, fallback int) int {
	min := 50
	if passengerPrice > 0 {
		min = (passengerPrice + 1) / 2
		if min < 50 {
			min = 50
		}
	}
	max := passengerPrice * 2

	bestRound, bestOther := 0, 0
	for _, value := range candidates {
		if value < min {
			continue
		}
		if passengerPrice > 0 && value > max {
			continue
		}
		if value%10 == 0 {
			if value > bestRound {
				bestRound = value
			}
		} else if value > bestOther {
			bestOther = value
		}
	}
	if bestRound > 0 {
		return bestRound
	}
	if bestOther > 0 {
		return bestOther
	}
	return fallback
}

// orderGone проверяет, не истекло ли время последнего заказа к моменту
// команды. Нулевое dataTS означает «время неизвестно» — не блокируем.
func (d *Dispatcher) orderGone(dataTS time.Time) bool {
	if dataTS.IsZero() {
		return false
	}
	until := d.recommend.LastOrderUntil(d.shiftID)
	return !until.IsZero() && dataTS.After(until)
}

func (d *Dispatcher) record(ctx context.Context, record Record) error {
	if d.recorder == nil {
		return nil
	}
	return d.recorder.Record(ctx, record)
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func formatDistance(meters int) string {
	if meters < 1000 {
		return fmt.Sprintf("%d м", meters)
	}
	if meters%1000 == 0 {
		return fmt.Sprintf("%d км", meters/1000)
	}
	return fmt.Sprintf("%.1f км", float64(meters)/1000)
}

// speechText убирает из фразы символы, которые Piper читает неразборчиво.
// Текст в интерфейсе при этом остаётся с ₽ и сокращениями.
func speechText(text string) string {
	text = strings.ReplaceAll(text, "₽", "рублей")
	text = strings.ReplaceAll(text, "км", "километров")
	text = strings.ReplaceAll(text, ":", "")
	return strings.TrimSpace(text)
}

func formatDistanceSpeech(meters int) string {
	if meters >= 1000 && meters%1000 == 0 {
		km := meters / 1000
		return fmt.Sprintf("%d %s", km, kilometersWord(km))
	}
	return fmt.Sprintf("%d %s", meters, metersWord(meters))
}

func metersWord(n int) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return "метр"
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return "метра"
	default:
		return "метров"
	}
}

func kilometersWord(n int) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return "километр"
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return "километра"
	default:
		return "километров"
	}
}

// ordersWord — русское склонение: 1 заказ, 2 заказа, 5 заказов.
func ordersWord(n int) string {
	switch {
	case n%10 == 1 && n%100 != 11:
		return "заказ"
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return "заказа"
	default:
		return "заказов"
	}
}

func zoneLabel(zone string) string {
	if zone == "other" {
		return "области"
	}
	return "зоны " + strings.TrimSpace(zone)
}
