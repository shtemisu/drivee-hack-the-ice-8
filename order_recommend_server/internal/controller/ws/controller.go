// Package ws — WebSocket-адаптер Recommendation Service.
// Он переводит сообщения фронта в вызовы usecase и обратно.
package ws

import (
	"errors"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"personal-ai-assistant/internal/domain"
	"personal-ai-assistant/internal/usecase"
)

// Deps — то, что контроллеру нужно для создания сессии.
type Deps struct {
	Repository usecase.ShiftRepository
	Model      domain.PricingModel
	Settings   usecase.SettingsStore
	Recorder   usecase.Recorder
	Clock      usecase.Clock

	// PhraseDuration — сколько «звучит» фраза без TTS. Ноль = 800 мс.
	PhraseDuration time.Duration
}

type Controller struct {
	deps     Deps
	upgrader websocket.Upgrader
}

func New(deps Deps) (*Controller, error) {
	switch {
	case deps.Repository == nil:
		return nil, errors.New("ws: shift repository is required")
	case deps.Model == nil:
		return nil, errors.New("ws: pricing model is required")
	case deps.Settings == nil:
		return nil, errors.New("ws: settings store is required")
	case deps.Clock == nil:
		return nil, errors.New("ws: clock is required")
	}

	if deps.PhraseDuration <= 0 {
		deps.PhraseDuration = 800 * time.Millisecond
	}

	return &Controller{
		deps: deps,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			// Демо: фронт может ходить с любого origin.
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}, nil
}

func (c *Controller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/ws" {
		http.NotFound(w, r)
		return
	}

	conn, err := c.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	sess := newSession(c, conn)
	defer sess.close()
	sess.serve(r.Context())
}
