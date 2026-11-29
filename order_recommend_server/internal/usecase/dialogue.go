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
	Intent  intent.Type `json:"intent"`
	Text    string      `json:"text"`
	OrderID int         `json:"orderId,omitempty"`
	Bid     int         `json:"bid,omitempty"`
	Quiet   bool        `json:"quiet"`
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

	settingsMu sync.Mutex
	prefs      domain.DriverSettings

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
		prefs = domain.DriverSettings{}
	}

	return &Dispatcher{
		shiftID:   deps.ShiftID,
		driverID:  deps.DriverID,
		settings:  deps.Settings,
		speech:    deps.Speech,
		recommend: deps.Recommend,
		recorder:  deps.Recorder,
		clock:     deps.Clock,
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
	d.handleMu.Lock()
	defer d.handleMu.Unlock()

	if eventTS.IsZero() {
		eventTS = d.clock.Now()
	}
	parsed := intent.Parse(text)

	result, applyErr := d.apply(ctx, parsed)

	realTS := d.clock.Now()
	if err := d.record(ctx, Record{
		TS:      eventTS,
		Speaker: "driver",
		OrderID: result.OrderID,
		Action:  domain.ActionCommand,
		Text:    text,
		RealTS:  realTS,
		Bid:     result.Bid,
	}); err != nil {
		return result, err
	}
	if err := d.record(ctx, Record{
		TS:      eventTS,
		Speaker: "assistant",
		OrderID: result.OrderID,
		Action:  domain.ActionInfo,
		Text:    result.Text,
		RealTS:  realTS,
	}); err != nil {
		return result, err
	}

	return result, applyErr
}

func (d *Dispatcher) apply(ctx context.Context, parsed intent.Intent) (CommandResult, error) {
	result := CommandResult{
		Intent: parsed.Type,
		Quiet:  d.isQuiet(),
		Speak:  true,
	}

	switch parsed.Type {
	case intent.Accept:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			result.Text = "Нет активного заказа"
			return result, nil
		}

		d.mu.Lock()
		d.accepted[order.ID] = order
		d.mu.Unlock()
		d.recommend.ClearLastOrder(d.shiftID)

		result.OrderID = order.ID
		result.Text = fmt.Sprintf("Принял: %d ₽", order.PassengerPrice)
		return result, nil

	case intent.Skip:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			result.Text = "Нет активного заказа"
			return result, nil
		}
		d.recommend.ClearLastOrder(d.shiftID)

		result.OrderID = order.ID
		result.Text = "Пропустил"
		return result, nil

	case intent.Bid:
		order, ok := d.recommend.LastOrder(d.shiftID)
		if !ok {
			result.Text = "Нет активного заказа"
			return result, nil
		}

		amount := parsed.Amount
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

		result.OrderID = order.ID
		result.Bid = amount
		result.Text = fmt.Sprintf("Ставлю %d ₽", amount)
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
		return result, nil

	case intent.Earnings:
		total, count := d.earnings()
		switch {
		case count == 0:
			result.Text = "Пока пусто"
		case count == 1:
			result.Text = fmt.Sprintf("Заработал %d ₽", total)
		default:
			result.Text = fmt.Sprintf("Заработал %d ₽ за %d %s", total, count, ordersWord(count))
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

	case intent.ZoneAdvice:
		result.Text = "Нет данных по зонам"
		return result, nil

	case intent.Help:
		result.Text = "Бери, ставь, пропусти, тихо"
		return result, nil

	default:
		result.Text = "Не понял"
		return result, nil
	}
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
