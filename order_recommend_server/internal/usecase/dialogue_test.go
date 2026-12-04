package usecase

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase/intent"
)

type fakeSpeech struct {
	mu    sync.Mutex
	quiet bool
	calls int
}

func (s *fakeSpeech) SetQuiet(quiet bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quiet = quiet
	s.calls++
}

func (s *fakeSpeech) isQuiet() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quiet
}

type fakeStore struct {
	mu       sync.Mutex
	settings domain.DriverSettings
	updates  []domain.DriverSettings
	err      error
}

func (s *fakeStore) Get(ctx context.Context, _ int) (domain.DriverSettings, error) {
	if err := ctx.Err(); err != nil {
		return domain.DriverSettings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.settings), s.err
}

func (s *fakeStore) Update(ctx context.Context, _ int, settings domain.DriverSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.settings = cloneSettings(settings)
	s.updates = append(s.updates, cloneSettings(settings))
	return nil
}

func (s *fakeStore) last() domain.DriverSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.settings)
}

type dispatcherFixture struct {
	dispatcher *Dispatcher
	recommend  *Recommend
	sink       *recordingSink
	store      *fakeStore
	speech     *fakeSpeech
	recorder   *recordingRecorder
	shift      domain.Shift
}

func newDispatcherFixture(t *testing.T, settings domain.DriverSettings) *dispatcherFixture {
	t.Helper()

	store := &fakeStore{settings: settings}
	sink := &recordingSink{}
	recommend := NewRecommend(fakeModel{threshold: 600}, store, sink)
	shift := testShift()

	if err := recommend.StartSession(context.Background(), shift); err != nil {
		t.Fatal(err)
	}

	recorder := &recordingRecorder{}
	speech := &fakeSpeech{}
	dispatcher, err := NewDispatcher(context.Background(), DispatcherDeps{
		ShiftID:   shift.ID,
		DriverID:  shift.DriverID,
		Settings:  store,
		Speech:    speech,
		Recommend: recommend,
		Recorder:  recorder,
		Clock:     fakeClock{},
	})
	if err != nil {
		t.Fatal(err)
	}

	return &dispatcherFixture{
		dispatcher: dispatcher,
		recommend:  recommend,
		sink:       sink,
		store:      store,
		speech:     speech,
		recorder:   recorder,
		shift:      shift,
	}
}

func (f *dispatcherFixture) feed(t *testing.T, orderID, pickupM int, at time.Time) {
	t.Helper()
	err := f.recommend.OnFeed(context.Background(), domain.FeedSnapshot{
		ShiftID:        f.shift.ID,
		TS:             at,
		AvailableUntil: at.Add(time.Minute),
		Offers:         []domain.Offer{{OrderID: orderID, PickupM: &pickupM}},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *dispatcherFixture) handle(t *testing.T, text string) CommandResult {
	t.Helper()
	result, err := f.dispatcher.Handle(context.Background(), text, time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDispatcherBid(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "ставь 450")

	if result.Intent != intent.Bid {
		t.Fatalf("intent: got %q", result.Intent)
	}
	if result.OrderID != 1 || result.Bid != 450 {
		t.Fatalf("result: %+v", result)
	}
	if result.Text != "Ставлю 450 ₽" {
		t.Fatalf("text: %q", result.Text)
	}
	if result.Speech != "Ставка 450 рублей" {
		t.Fatalf("speech: %q", result.Speech)
	}
}

func TestDispatcherRejectsNoiseBid(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "ставь 2")

	if result.Bid != 0 {
		t.Fatalf("bid: got %d, want 0", result.Bid)
	}
	if result.Text != "Слишком низкая ставка" {
		t.Fatalf("text: %q", result.Text)
	}
}

func TestDispatcherRejectsBidAboveDoublePrice(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "ставь 6300")

	if result.Bid != 0 {
		t.Fatalf("bid: got %d, want 0", result.Bid)
	}
	if result.Text != "Слишком большая ставка" {
		t.Fatalf("text: %q", result.Text)
	}
}

func TestDispatcherPicksNumberFromNoisyTranscript(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"четыре четыреста триста", 400},
		{"ставь четыре четыреста триста", 400},
		{"три три тысячи триста", 300},
		{"четыреста пятьдесят", 450},
		{"триста пятьдесят", 350},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			f := newDispatcherFixture(t, domain.DriverSettings{})
			at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
			f.feed(t, 1, 500, at)

			result := f.handle(t, tt.text)
			if result.Bid != tt.want {
				t.Fatalf("bid: got %d, want %d (%+v)", result.Bid, tt.want, result)
			}
		})
	}
}

func TestDispatcherRejectsBidBelowPassengerPrice(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "ставь двести пятьдесят")

	if result.Bid != 0 {
		t.Fatalf("bid must be rejected: %+v", result)
	}
	if result.Text != "Ставка ниже цены пассажира" {
		t.Fatalf("text: %q", result.Text)
	}
}

func TestDispatcherIgnoresBareNumberWithoutOrder(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})

	result := f.handle(t, "четыреста")

	if result.Text != "" || result.Bid != 0 {
		t.Fatalf("result: %+v", result)
	}
	if records := f.recorder.snapshot(); len(records) != 0 {
		t.Fatalf("records: %+v", records)
	}
}

func TestDispatcherAutoAppliesVoiceCommands(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	// Управление только голосом: автомикрофон выполняет и настройки.
	result, err := f.dispatcher.HandleAt(
		context.Background(), "только от 300 рублей", at, time.Time{}, true,
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "Минимум 300 ₽" {
		t.Fatalf("auto settings: %+v", result)
	}
	if got := f.store.last().MinPrice; got != 300 {
		t.Fatalf("stored min price: %d", got)
	}

	// Непонятную фразу не глотаем: отвечаем, чтобы водитель повторил.
	unknown, err := f.dispatcher.HandleAt(
		context.Background(), "блабла", at, time.Time{}, true,
	)
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Text != "Не понял" {
		t.Fatalf("unknown: %+v", unknown)
	}
}

func TestDispatcherRejectsCommandForGoneOrder(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	pickupM := 500

	// Заказ был доступен только две секунды.
	err := f.recommend.OnFeed(context.Background(), domain.FeedSnapshot{
		ShiftID:        f.shift.ID,
		TS:             at,
		AvailableUntil: at.Add(2 * time.Second),
		Offers:         []domain.Offer{{OrderID: 1, PickupM: &pickupM}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Водитель отвечает через три секунды — заказ уже ушёл.
	result, err := f.dispatcher.HandleAt(
		context.Background(), "бери", at.Add(3*time.Second), time.Time{}, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "Заказ уже ушёл" || result.OrderID != 1 {
		t.Fatalf("result: %+v", result)
	}
	if result.Bid != 0 {
		t.Fatalf("expired order must not take a bid: %+v", result)
	}
}

func TestDispatcherAutoAcceptsYesAndNo(t *testing.T) {
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)

	yesFixture := newDispatcherFixture(t, domain.DriverSettings{})
	yesFixture.feed(t, 1, 500, at)
	yes, err := yesFixture.dispatcher.HandleAt(context.Background(), "да", at, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if yes.Text != "Принял: 300 ₽" {
		t.Fatalf("yes: %+v", yes)
	}

	noFixture := newDispatcherFixture(t, domain.DriverSettings{})
	noFixture.feed(t, 1, 500, at)
	no, err := noFixture.dispatcher.HandleAt(context.Background(), "нет", at, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if no.Text != "Пропустил" {
		t.Fatalf("no: %+v", no)
	}
}

func TestDispatcherBidWithoutNumberUsesRecommendedPrice(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "ставь")

	if result.Bid != 300 {
		t.Fatalf("bid: got %d, want recommended price 300", result.Bid)
	}
	if result.Text != "Ставлю 300 ₽" {
		t.Fatalf("text: %q", result.Text)
	}
}

func TestDispatcherDailyGoalAndEarnings(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	goal := f.handle(t, "хочу заработать 10000 за смену")
	if goal.Settings == nil || goal.Settings.DailyEarningsGoal != 10000 {
		t.Fatalf("goal: %+v", goal)
	}
	if goal.Text != "Цель 10000 ₽" {
		t.Fatalf("goal text: %q", goal.Text)
	}

	accept := f.handle(t, "бери")
	if accept.Text != "Принял: 300 ₽" {
		t.Fatalf("accept: %+v", accept)
	}

	earned := f.handle(t, "сколько я заработал")
	if earned.Text != "Заработал 300 из 10000 ₽" {
		t.Fatalf("earnings: %q", earned.Text)
	}
}

func TestDispatcherBidWithoutOrder(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})

	result := f.handle(t, "ставь 450")

	if result.Text != "" || result.Bid != 0 {
		t.Fatalf("result: %+v", result)
	}
}

func TestDispatcherAcceptAndEarnings(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	accepted := f.handle(t, "бери")
	if accepted.Text != "Принял: 300 ₽" || accepted.OrderID != 1 {
		t.Fatalf("accept: %+v", accepted)
	}

	earned := f.handle(t, "сколько я заработал")
	if earned.Text != "Заработал 300 ₽" {
		t.Fatalf("earnings: %q", earned.Text)
	}

	// После accept текущего заказа нет: повторная команда не должна
	// применять его ещё раз.
	again := f.handle(t, "бери")
	if again.Text != "Нет активного заказа" {
		t.Fatalf("second accept: %q", again.Text)
	}
}

func TestDispatcherSkipClearsCurrentOrder(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	result := f.handle(t, "пропусти")
	if result.Text != "Пропустил" || result.OrderID != 1 {
		t.Fatalf("skip: %+v", result)
	}

	earned := f.handle(t, "сколько я заработал")
	if earned.Text != "Пока пусто" {
		t.Fatalf("earnings after skip: %q", earned.Text)
	}
}

func TestDispatcherMinPriceAffectsNextOrders(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	f.shift.Orders[2] = domain.Order{
		ID:               2,
		FromZone:         "1",
		ToZone:           "2",
		TripDurationS:    100,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}
	// Сессия Recommend хранит копию смены, добавленный заказ нужно
	// положить и туда.
	f.recommend.EndSession(f.shift.ID)
	if err := f.recommend.StartSession(context.Background(), f.shift); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)

	result := f.handle(t, "только от 400")
	if result.Text != "Минимум 400 ₽" {
		t.Fatalf("text: %q", result.Text)
	}
	if result.Settings == nil || result.Settings.MinPrice != 400 {
		t.Fatalf("settings: %+v", result.Settings)
	}
	if got := f.store.last().MinPrice; got != 400 {
		t.Fatalf("stored min price: %d", got)
	}

	f.feed(t, 2, 500, at.Add(time.Second))
	if stats := f.recommend.Stats(f.shift.ID); stats.Filtered != 1 {
		t.Fatalf("filtered: %d", stats.Filtered)
	}
}

func TestDispatcherMaxPickupAffectsNextOrders(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	f.shift.Orders[2] = domain.Order{
		ID:               2,
		FromZone:         "1",
		ToZone:           "2",
		TripDurationS:    100,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}
	f.recommend.EndSession(f.shift.ID)
	if err := f.recommend.StartSession(context.Background(), f.shift); err != nil {
		t.Fatal(err)
	}

	result := f.handle(t, "не дальше 2 километров")
	if result.Text != "Подача до 2 км" {
		t.Fatalf("text: %q", result.Text)
	}
	if got := f.store.last().MaxPickupM; got != 2000 {
		t.Fatalf("stored max pickup: %d", got)
	}

	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 2, 2500, at)
	if stats := f.recommend.Stats(f.shift.ID); stats.Filtered != 1 {
		t.Fatalf("filtered: %d", stats.Filtered)
	}
}

func TestDispatcherIgnoreZone(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	f.shift.Orders[2] = domain.Order{
		ID:               2,
		FromZone:         "other",
		ToZone:           "2",
		TripDurationS:    100,
		PassengerPrice:   300,
		RecommendedPrice: 300,
	}
	f.recommend.EndSession(f.shift.ID)
	if err := f.recommend.StartSession(context.Background(), f.shift); err != nil {
		t.Fatal(err)
	}

	result := f.handle(t, "в область не беру")
	if result.Text != "Без области" {
		t.Fatalf("text: %q", result.Text)
	}
	if result.Settings == nil || len(result.Settings.IgnoreZones) != 1 ||
		result.Settings.IgnoreZones[0] != "other" {
		t.Fatalf("settings: %+v", result.Settings)
	}

	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 2, 500, at)
	if stats := f.recommend.Stats(f.shift.ID); stats.Filtered != 1 {
		t.Fatalf("filtered: %d", stats.Filtered)
	}
}

func TestDispatcherQuietAndSpeak(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})

	quiet := f.handle(t, "тихо")
	if quiet.Text != "Молчу" || !quiet.Quiet || quiet.Speak {
		t.Fatalf("quiet: %+v", quiet)
	}
	if !f.speech.isQuiet() {
		t.Fatal("speech policy must be quiet")
	}

	speak := f.handle(t, "говори")
	if speak.Text != "Говорю" || speak.Quiet || !speak.Speak {
		t.Fatalf("speak: %+v", speak)
	}
	if f.speech.isQuiet() {
		t.Fatal("speech policy must be unmuted")
	}
}

func TestDispatcherUnknownAndHelp(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})

	unknown := f.handle(t, "блабла")
	if unknown.Intent != intent.Unknown || unknown.Text != "Не понял" {
		t.Fatalf("unknown: %+v", unknown)
	}

	help := f.handle(t, "что ты умеешь")
	if help.Intent != intent.Help || help.Text == "" {
		t.Fatalf("help: %+v", help)
	}
}

func TestDispatcherLogsCommandAndResponse(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	at := time.Date(2025, 12, 1, 10, 7, 0, 0, time.Local)
	f.feed(t, 1, 500, at)

	f.handle(t, "ставь 450")

	records := f.recorder.snapshot()
	if len(records) != 2 {
		t.Fatalf("records: got %d, want 2", len(records))
	}

	command := records[0]
	if command.Speaker != "driver" || command.Action != domain.ActionCommand ||
		command.Bid != 450 || command.OrderID != 1 || command.Text != "ставь 450" {
		t.Fatalf("command record: %+v", command)
	}
	if command.TS != at {
		t.Fatalf("command ts: %s", command.TS)
	}

	response := records[1]
	if response.Speaker != "assistant" || response.Action != domain.ActionInfo ||
		response.Text != "Ставка 450 рублей" || response.OrderID != 1 {
		t.Fatalf("response record: %+v", response)
	}
}

func TestOrdersWord(t *testing.T) {
	tests := map[int]string{
		1: "заказ", 2: "заказа", 4: "заказа", 5: "заказов",
		11: "заказов", 21: "заказ", 22: "заказа", 25: "заказов",
	}
	for n, want := range tests {
		if got := ordersWord(n); got != want {
			t.Fatalf("%d: got %q, want %q", n, got, want)
		}
	}
}

func TestFormatDistance(t *testing.T) {
	tests := map[int]string{
		800:  "800 м",
		1000: "1 км",
		1500: "1.5 км",
		3000: "3 км",
	}
	for meters, want := range tests {
		if got := formatDistance(meters); got != want {
			t.Fatalf("%d: got %q, want %q", meters, got, want)
		}
	}
}

func TestDispatcherSettingsUpdateError(t *testing.T) {
	f := newDispatcherFixture(t, domain.DriverSettings{})
	f.store.mu.Lock()
	f.store.err = errors.New("db down")
	f.store.mu.Unlock()

	result, err := f.dispatcher.Handle(context.Background(), "минимум 500", time.Time{})
	if err == nil {
		t.Fatal("expected error")
	}
	if result.Text != "Не сохранил" {
		t.Fatalf("text: %q", result.Text)
	}
}
