package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

var errNotStarted = errors.New("session is not started")

const (
	readLimit    = 2 << 20 // 2 МиБ: снимок ленты с десятками заказов
	writeTimeout = 5 * time.Second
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
	cancel     context.CancelFunc
	started    bool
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
		return s.recommend.OnFeed(s.ctx, snapshot)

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
		return s.recommend.OnNotification(s.ctx, notification)

	case "driver.command":
		var message commandMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return fmt.Errorf("invalid driver.command: %w", err)
		}
		return s.command(message)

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

	runCtx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel

	s.speaker = &wsSpeaker{session: s, duration: s.controller.deps.PhraseDuration}
	s.policy = usecase.NewPolicy(s.speaker, s.controller.deps.Recorder, s.controller.deps.Clock)

	var sink usecase.PhraseSink = s.policy
	if s.mode == "decision" {
		sink = &wsSink{session: s}
	}

	s.recommend = usecase.NewRecommend(s.controller.deps.Model, s.controller.deps.Settings, sink)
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
	})
	if err != nil {
		return fmt.Errorf("create dispatcher: %w", err)
	}
	s.dispatcher = dispatcher

	if s.mode == "speech" {
		go s.policy.Run(runCtx)
	}
	s.started = true

	settings, err := s.controller.deps.Settings.Get(s.ctx, shift.DriverID)
	if err != nil {
		settings = domain.DriverSettings{}
	}

	if err := s.send(readyMessage{
		Type:      "session.ready",
		SessionID: s.id,
		TTS:       false,
		Settings:  settingsView(settings),
	}); err != nil {
		return err
	}
	return s.sendState()
}

func (s *session) command(message commandMessage) error {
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

	result, handleErr := s.dispatcher.Handle(s.ctx, message.Text, eventTS)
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

// reply отправляет ответ на команду. Ответ идёт напрямую, минуя очередь
// политики: иначе в тихом режиме он бы потерялся. Озвучку ответов
// подключим вместе с TTS; поле result.Speak говорит, нужна ли она.
// Пока текст отправляется сразу и read-loop не блокируется.
func (s *session) reply(result usecase.CommandResult, eventTS time.Time) error {
	phrase := domain.Phrase{
		OrderID: result.OrderID,
		Text:    result.Text,
		Action:  domain.ActionInfo,
		Bid:     result.Bid,
		EventTS: eventTS,
	}
	if phrase.EventTS.IsZero() {
		phrase.EventTS = s.controller.deps.Clock.Now()
	}
	return s.sendPhrase(phrase, s.controller.deps.Clock.Now())
}

func (s *session) now() time.Time {
	return s.controller.deps.Clock.Now()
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

func (s *session) sendPhrase(phrase domain.Phrase, started time.Time) error {
	eventTS := phrase.EventTS
	if eventTS.IsZero() {
		eventTS = started
	}

	return s.send(phraseMessage{
		Type:      "assistant.phrase",
		SessionID: s.id,
		OrderID:   orderIDPointer(phrase.OrderID),
		Action:    string(phrase.Action),
		Text:      phrase.Text,
		Bid:       phrase.Bid,
		TS:        eventTS.Format(eventTimeLayout),
		StartedAt: started.Format(startedTimeLayout),
	})
}

func (s *session) recordPhrase(ctx context.Context, phrase domain.Phrase, started time.Time) error {
	recorder := s.controller.deps.Recorder
	if recorder == nil {
		return nil
	}
	return recorder.Record(ctx, usecase.Record{
		TS:      phrase.EventTS,
		Speaker: "assistant",
		OrderID: phrase.OrderID,
		Action:  phrase.Action,
		Text:    phrase.Text,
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
