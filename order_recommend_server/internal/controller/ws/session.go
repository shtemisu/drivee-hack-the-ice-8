package ws

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
	"personal-ai-assistant/internal/usecase/intent"
)

var errNotStarted = errors.New("session is not started")

const (
	readLimit    = 4 << 20 // 4 МиБ: снимок ленты + base64-аудио
	writeTimeout = 5 * time.Second

	// Одна голосовая команда — короткая фраза. 1 МиБ аудио
	// это примерно 30 секунд PCM16 16 кГц mono.
	maxAudioBytes = 1 << 20
	voiceTimeout  = 10 * time.Second
	// Ниже этой средней уверенности Vosk считаем, что это шум, а не
	// команда. Фоновая речь даёт ~0.6, чистая команда — 0.9+.
	minVoiceConfidence = 0.70
)

type session struct {
	controller *Controller
	conn       *websocket.Conn
	sendMu     sync.Mutex

	ctx context.Context

	id       string
	shiftID  int
	driverID int
	mode     string

	recommend  *usecase.Recommend
	policy     *usecase.Policy
	dispatcher *usecase.Dispatcher
	speaker    *wsSpeaker
	voice      Voice
	advisor    usecase.ZoneAdvisor
	tts        bool
	cancel     context.CancelFunc
	started    bool

	shiftStart   time.Time
	shiftEnd     time.Time
	lastZone     string
	lastTS       time.Time
	lastAdviceAt time.Time
	timeTipSent  bool
	restReminded bool
	lastStats    usecase.Stats
	// speakingUntil — до какого момента звучит аудио помощника (UnixNano).
	// Пока оно играет, микрофон может слышать сам себя; такие команды
	// отбрасываем, кроме «тише»/«громче».
	speakingUntil atomic.Int64
}

func newSession(controller *Controller, conn *websocket.Conn) *session {
	return &session{controller: controller, conn: conn}
}

func (s *session) serve(ctx context.Context) {
	s.ctx = ctx
	s.conn.SetReadLimit(readLimit)

	for {
		_, raw, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		if err := s.handle(raw); err != nil {
			_ = s.sendError("bad_request", err.Error())
		}
	}
}

func (s *session) handle(raw []byte) error {
	var envelope clientEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}

	switch envelope.Type {
	case "session.start":
		var message startMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid session.start: %w", err)
		}
		return s.start(message)

	case "feed":
		var message feedMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid feed: %w", err)
		}
		if !s.started {
			return errNotStarted
		}
		snapshot, err := feedSnapshot(s.shiftID, s.driverID, message.Event)
		if err != nil {
			return err
		}
		// Время смены двигаем до обработки: политика должна успеть
		// выбросить фразы, чьи заказы уже ушли из ленты.
		s.policy.SetNow(snapshot.TS)
		if err := s.recommend.OnFeed(s.ctx, snapshot); err != nil {
			return err
		}
		s.observe(snapshot.DriverZone, snapshot.TS)
		return s.sendStats()

	case "notification":
		var message notificationMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid notification: %w", err)
		}
		if !s.started {
			return errNotStarted
		}
		notification, err := notification(s.shiftID, s.driverID, message.Event)
		if err != nil {
			return err
		}
		s.policy.SetNow(notification.SentTS)
		if err := s.recommend.OnNotification(s.ctx, notification); err != nil {
			return err
		}
		s.observe(notification.DriverZone, notification.SentTS)
		return s.sendStats()

	case "driver.command":
		var message commandMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid driver.command: %w", err)
		}
		return s.command(message)

	case "audio.command":
		var message audioCommandMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid audio.command: %w", err)
		}
		return s.audioCommand(message)

	case "settings.update":
		var message settingsUpdateMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid settings.update: %w", err)
		}
		return s.applySettings(message.Settings)

	case "playback.pause", "playback.resume", "playback.speed":
		// Проигрыванием управляет фронт; сервису эти сообщения не нужны.
		return nil

	default:
		return fmt.Errorf("unknown message type %q", envelope.Type)
	}
}

func (s *session) start(message startMessage) error {
	if s.started {
		return errors.New("session is already started")
	}
	if message.ShiftID <= 0 {
		return errors.New("shiftId is required")
	}
	if message.Mode != "speech" && message.Mode != "decision" {
		return fmt.Errorf("mode must be speech or decision, got %q", message.Mode)
	}

	shift, err := s.controller.deps.Repository.LoadShift(s.ctx, message.ShiftID)
	if err != nil {
		return fmt.Errorf("load shift %d: %w", message.ShiftID, err)
	}
	if message.DriverID > 0 && message.DriverID != shift.DriverID {
		return fmt.Errorf("driver %d does not own shift %d", message.DriverID, shift.ID)
	}

	s.id = fmt.Sprintf("s-%d", shift.ID)
	s.shiftID = shift.ID
	s.driverID = shift.DriverID
	s.mode = message.Mode
	s.voice = s.controller.deps.Voice

	settings, err := s.controller.deps.Settings.Get(s.ctx, shift.DriverID)
	if err != nil {
		settings = domain.DefaultDriverSettings()
	}
	settings = domain.NormalizeDriverSettings(settings)

	// Голосом отвечаем только в speech-режиме и только если водитель
	// не выключил голосового ассистента в настройках.
	s.tts = s.mode == "speech" && s.voice != nil && settings.VoiceEnabled

	runCtx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel

	s.speaker = &wsSpeaker{session: s, duration: s.controller.deps.PhraseDuration}
	s.policy = usecase.NewPolicy(s.speaker, s.controller.deps.Recorder, s.controller.deps.Clock)

	var sink usecase.PhraseSink = s.policy
	if s.mode == "decision" {
		sink = &wsSink{session: s}
	}

	s.recommend = usecase.NewRecommend(s.controller.deps.Model, s.controller.deps.Settings, sink)
	s.advisor = s.controller.deps.Advisor
	s.shiftStart = shift.Start
	s.shiftEnd = shift.End
	// В speech-режиме политика может выбросить фразу из очереди.
	// Последний заказ фиксируем только когда фраза реально ушла.
	if s.mode == "speech" {
		s.recommend.SetTrackOnOffer(false)
	}
	if err := s.recommend.StartSession(runCtx, shift); err != nil {
		return fmt.Errorf("start recommend session: %w", err)
	}

	dispatcher, err := usecase.NewDispatcher(runCtx, usecase.DispatcherDeps{
		ShiftID:   shift.ID,
		DriverID:  shift.DriverID,
		Settings:  s.controller.deps.Settings,
		Speech:    s.policy,
		Recommend: s.recommend,
		Recorder:  s.controller.deps.Recorder,
		Clock:     s.controller.deps.Clock,
		Advisor:   s.advisor,
	})
	if err != nil {
		return fmt.Errorf("create dispatcher: %w", err)
	}
	s.dispatcher = dispatcher

	if s.mode == "speech" {
		go s.policy.Run(runCtx)
	}
	s.started = true

	// Silero грузит модель лениво: первый синтез занимает ~1 с.
	// Прогреваем её в фоне, пока водитель проходит онбординг.
	if s.tts {
		go func() {
			warmCtx, cancel := context.WithTimeout(s.ctx, voiceTimeout)
			defer cancel()
			_, _ = s.voice.Synthesize(warmCtx, "Готов")
		}()
	}

	if err := s.send(readyMessage{
		Type:      "session.ready",
		SessionID: s.id,
		TTS:       s.tts,
		STT:       s.voice != nil,
		Settings:  settingsView(settings),
	}); err != nil {
		return err
	}
	if err := s.sendState(); err != nil {
		return err
	}
	return s.sendStats()
}

func (s *session) command(message commandMessage) error {
	return s.commandAt(message, time.Time{}, false)
}

func (s *session) commandAt(message commandMessage, spokenAt time.Time, auto bool) error {
	if !s.started {
		return errNotStarted
	}
	if strings.TrimSpace(message.Text) == "" {
		return errors.New("text is required")
	}

	eventTS, err := parseOptionalTime(message.TS)
	if err != nil {
		return err
	}

	result, handleErr := s.dispatcher.HandleAt(s.ctx, message.Text, eventTS, spokenAt, auto)
	if result.Text != "" {
		if err := s.reply(result, eventTS); err != nil {
			return err
		}
	}
	if err := s.sendState(); err != nil {
		return err
	}
	if result.Settings != nil {
		if err := s.send(settingsMessage{
			Type:      "session.settings",
			SessionID: s.id,
			Settings:  settingsView(*result.Settings),
		}); err != nil {
			return err
		}
	}

	return handleErr
}

// audioCommand принимает WAV/PCM16 в base64, распознаёт речь и передаёт
// текст тому же диспетчеру, что и driver.command.
func (s *session) audioCommand(message audioCommandMessage) error {
	if !s.started {
		return errNotStarted
	}
	if s.voice == nil {
		return errors.New("voice is not configured")
	}
	if strings.TrimSpace(message.AudioBase64) == "" {
		return errors.New("audioBase64 is required")
	}

	audio, err := base64.StdEncoding.DecodeString(message.AudioBase64)
	if err != nil {
		return fmt.Errorf("audioBase64: %w", err)
	}
	if len(audio) == 0 {
		return errors.New("audio is empty")
	}
	if len(audio) > maxAudioBytes {
		return fmt.Errorf("audio is too large: %d bytes, max %d", len(audio), maxAudioBytes)
	}

	sampleRate := message.SampleRate
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	if sampleRate > 48000 {
		return fmt.Errorf("sampleRate %d is too high", sampleRate)
	}

	eventTS, err := parseOptionalTime(message.TS)
	if err != nil {
		return err
	}
	if eventTS.IsZero() {
		eventTS = s.now()
	}

	voiceCtx, cancel := context.WithTimeout(s.ctx, voiceTimeout)
	defer cancel()

	transcript, err := s.voice.Transcribe(voiceCtx, audio, sampleRate, true)
	if err != nil {
		return fmt.Errorf("voice stt: %w", err)
	}
	text := strings.TrimSpace(transcript.Text)
	lowConfidence := transcript.Confidence > 0 &&
		transcript.Confidence < minVoiceConfidence

	// Шум в постоянном прослушивании не показываем даже текстом:
	// микрофон остаётся включённым, но интерфейс не мигает.
	if lowConfidence && message.AutoListen {
		return nil
	}

	if err := s.send(transcriptMessage{
		Type:      "session.transcript",
		SessionID: s.id,
		Text:      text,
		Final:     true,
		TS:        eventTS.Format(eventTimeLayout),
		Engine:    transcript.Engine,
		LatencyMs: transcript.LatencyMs,
	}); err != nil {
		return err
	}

	parsed := intent.Parse(text)

	// Низкая уверенность в PTT: честно просим повторить.
	if lowConfidence {
		return s.reply(usecase.CommandResult{
			Text:   "Не расслышал",
			Speech: "Не слышу.",
			Speak:  true,
		}, eventTS)
	}

	// Постоянное прослушивание слышит и самого помощника. Пропускаем
	// такие команды, кроме «тише»/«громче», чтобы можно было перебить.
	// Push-to-talk не ограничиваем: водитель нажал кнопку осознанно.
	if message.AutoListen && s.now().UnixNano() < s.speakingUntil.Load() {
		switch parsed.Type {
		case intent.Quiet, intent.Speak:
		default:
			return nil
		}
	}

	// В постоянном прослушивании не отвечаем на шум: непонятную фразу
	// молча ждём повтора, микрофон при этом остаётся включённым.
	// Голое «да»/«нет» здесь тоже не принимаем — в фоне они звучат
	// слишком часто. В автомикрофоне после рекомендации и в PTT — работают.
	if message.AutoListen {
		if parsed.Type == intent.Unknown {
			return nil
		}
		if !message.Auto && (parsed.Type == intent.Yes || parsed.Type == intent.No) {
			return nil
		}
	}

	if text == "" {
		return s.reply(usecase.CommandResult{
			Text:   "Не расслышал",
			Speech: "Не слышу.",
			Speak:  true,
		}, eventTS)
	}

	spokenAt := time.Time{}
	if message.FinishedAtMs > 0 {
		spokenAt = time.UnixMilli(message.FinishedAtMs)
	}
	// Команда относится к заказу, который был активен, когда водитель
	// начал говорить, а не к тому, что успел прийти за время речи.
	if message.OrderID > 0 {
		s.recommend.SetLastOrder(s.shiftID, message.OrderID)
	}
	return s.commandAt(commandMessage{
		Type: "driver.command",
		Text: text,
		TS:   eventTS.Format(eventTimeLayout),
	}, spokenAt, message.Auto)
}

// reply отправляет ответ на команду. Ответ идёт напрямую, минуя очередь
// политики: иначе в тихом режиме он бы потерялся. В speech-режиме
// ответ дополнительно синтезируется в WAV и уходит как data URL.
func (s *session) reply(result usecase.CommandResult, eventTS time.Time) error {
	phrase := domain.Phrase{
		OrderID: result.OrderID,
		Text:    result.Text,
		Speech:  result.Speech,
		Action:  domain.ActionInfo,
		Bid:     result.Bid,
		EventTS: eventTS,
	}
	if phrase.EventTS.IsZero() {
		phrase.EventTS = s.now()
	}

	audioURL := ""
	if result.Speak {
		speech := phrase.Speech
		if speech == "" {
			speech = phrase.Text
		}
		var duration time.Duration
		audioURL, duration = s.synthesize(s.ctx, speech)
		if duration > 0 {
			s.speakingUntil.Store(s.now().Add(duration).UnixNano())
		}
	}
	return s.sendPhrase(phrase, s.now(), audioURL)
}

// synthesize возвращает data URL с WAV и длительность фразы.
// Ошибка TTS не ломает ответ: отправляем хотя бы текст.
func (s *session) synthesize(ctx context.Context, text string) (string, time.Duration) {
	if !s.tts || s.voice == nil || strings.TrimSpace(text) == "" {
		return "", 0
	}

	voiceCtx, cancel := context.WithTimeout(ctx, voiceTimeout)
	defer cancel()

	speech, err := s.voice.Synthesize(voiceCtx, text)
	if err != nil || len(speech.WAV) == 0 {
		return "", 0
	}
	return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(speech.WAV), speech.Duration
}

func (s *session) now() time.Time {
	return s.controller.deps.Clock.Now()
}

func (s *session) applySettings(settings domain.DriverSettings) error {
	if !s.started {
		return errNotStarted
	}
	if settings.MinPrice < 0 || settings.DesiredEarningsPerHour < 0 ||
		settings.MaxOrderDistanceM < 0 || settings.MaxPickupM < 0 ||
		settings.DailyEarningsGoal < 0 ||
		settings.MinPassengerRating < 0 || settings.MinPassengerRating > 5 {
		return errors.New("invalid settings")
	}

	if err := s.controller.deps.Settings.Update(s.ctx, s.driverID, settings); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	s.recommend.UpdateSettings(s.shiftID, settings)
	if s.dispatcher != nil {
		s.dispatcher.SetPrefs(settings)
	}
	s.tts = s.mode == "speech" && s.voice != nil && settings.VoiceEnabled

	return s.send(settingsMessage{
		Type:      "session.settings",
		SessionID: s.id,
		Settings:  settingsView(settings),
	})
}

// observe вызывается на каждом событии ленты. Он запоминает зону/время,
// просит отдохнуть после долгой смены и подсказывает, где больше спроса.
func (s *session) observe(zone string, at time.Time) {
	if at.IsZero() {
		return
	}
	s.lastZone = zone
	s.lastTS = at
	if s.dispatcher != nil {
		s.dispatcher.SetContext(zone, at)
	}
	if s.advisor == nil {
		return
	}

	if !s.restReminded && !s.shiftStart.IsZero() {
		restAfter := 4 * time.Hour
		if duration := s.shiftEnd.Sub(s.shiftStart); duration > 0 && duration < 4*time.Hour {
			// На коротком демо-фрагменте не говорим «долго за рулём»
			// через пять минут: напоминание не раньше 45 минут.
			restAfter = duration - 5*time.Minute
			if restAfter < 45*time.Minute {
				restAfter = 45 * time.Minute
			}
		}
		if at.Sub(s.shiftStart) >= restAfter {
			s.restReminded = true
			s.advise("Вы уже долго за рулём. Пора отдохнуть.",
				"Вы уже долго за рулём. Пора отдохнуть.", at)
			return
		}
	}

	if !s.lastAdviceAt.IsZero() && at.Sub(s.lastAdviceAt) < 10*time.Minute {
		return
	}

	if !s.timeTipSent {
		if tip, ok := s.advisor.BestTime(zone, at); ok {
			s.timeTipSent = true
			s.lastAdviceAt = at
			text := fmt.Sprintf("Сегодня %s, после %02d:%02d спрос обычно выше.",
				weekdayRU(at), tip.Hour, tip.Minute)
			speech := fmt.Sprintf("Сегодня %s, в %d часов спрос обычно выше.",
				weekdayRU(at), tip.Hour)
			s.advise(text, speech, at)
			return
		}
	}

	advice, ok := s.advisor.BestZone(zone, at)
	if !ok || advice.CurrentOrders > 1 || advice.Orders < 3 {
		return
	}
	s.lastAdviceAt = at
	text := fmt.Sprintf("Здесь мало заказов. В зоне %s больше.", advice.Zone)
	if advice.EtaMinutes > 0 {
		text = fmt.Sprintf("Здесь мало заказов. В зоне %s больше, ехать %d минут.",
			advice.Zone, advice.EtaMinutes)
	}
	s.advise(text, text, at)
}

func (s *session) advise(text, speech string, at time.Time) {
	phrase := domain.Phrase{
		Text:     text,
		Speech:   speech,
		Action:   domain.ActionAdvice,
		EventTS:  at,
		Priority: -1,
	}
	// В speech-режиме подсказка идёт через ту же политику, что и
	// рекомендации: не перебивает их, соблюдает кулдаун и тихий режим.
	if s.mode == "speech" && s.policy != nil {
		_ = s.policy.Offer(s.ctx, phrase)
		return
	}

	// decision-режим: политика не запущена, отправляем напрямую.
	go func() {
		started := s.now()
		audioURL := ""
		if s.tts {
			var duration time.Duration
			audioURL, duration = s.synthesize(s.ctx, speech)
			if duration > 0 {
				s.speakingUntil.Store(started.Add(duration).UnixNano())
			}
		}
		if err := s.sendPhrase(phrase, started, audioURL); err != nil {
			return
		}
		_ = s.recordPhrase(s.ctx, phrase, started)
	}()
}

func weekdayRU(at time.Time) string {
	switch at.Weekday() {
	case time.Monday:
		return "понедельник"
	case time.Tuesday:
		return "вторник"
	case time.Wednesday:
		return "среда"
	case time.Thursday:
		return "четверг"
	case time.Friday:
		return "пятница"
	case time.Saturday:
		return "суббота"
	default:
		return "воскресенье"
	}
}

func (s *session) sendState() error {
	quiet, speaking, queue := s.policy.State()
	return s.send(stateMessage{
		Type:     "session.state",
		Quiet:    quiet,
		Speaking: speaking,
		Queue:    queue,
	})
}

// sendStats отправляет счётчики только когда они изменились.
func (s *session) sendStats() error {
	if s.recommend == nil {
		return nil
	}
	stats := s.recommend.Stats(s.shiftID)
	if stats == s.lastStats {
		return nil
	}
	s.lastStats = stats
	return s.send(statsMessage{
		Type:      "session.stats",
		SessionID: s.id,
		Stats:     stats,
	})
}

func (s *session) sendPhrase(phrase domain.Phrase, started time.Time, audioURL string) error {
	eventTS := phrase.EventTS
	if eventTS.IsZero() {
		eventTS = started
	}

	return s.send(phraseMessage{
		Type:        "assistant.phrase",
		SessionID:   s.id,
		OrderID:     orderIDPointer(phrase.OrderID),
		Action:      string(phrase.Action),
		Text:        phrase.Text,
		Bid:         phrase.Bid,
		Source:      phrase.Source,
		Reservation: phrase.Reservation,
		WinChance:   phrase.WinChance,
		TS:          eventTS.Format(eventTimeLayout),
		StartedAt:   started.Format(startedTimeLayout),
		AudioURL:    audioURL,
	})
}

func (s *session) recordPhrase(ctx context.Context, phrase domain.Phrase, started time.Time) error {
	recorder := s.controller.deps.Recorder
	if recorder == nil {
		return nil
	}
	text := phrase.Speech
	if text == "" {
		text = phrase.Text
	}
	return recorder.Record(ctx, usecase.Record{
		TS:      phrase.EventTS,
		Speaker: "assistant",
		OrderID: phrase.OrderID,
		Action:  phrase.Action,
		Text:    text,
		RealTS:  started,
		Bid:     phrase.Bid,
	})
}

func (s *session) send(message any) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	_ = s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return s.conn.WriteJSON(message)
}

func (s *session) sendError(code, message string) error {
	return s.send(errorMessage{Type: "error", Code: code, Message: message})
}

func (s *session) close() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.recommend != nil && s.shiftID != 0 {
		s.recommend.EndSession(s.shiftID)
	}
}
