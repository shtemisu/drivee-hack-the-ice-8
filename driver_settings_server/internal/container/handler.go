package container

import (
	"driver_server_settings/internal/config"
	hellohandler "driver_server_settings/internal/handlers/http/handlers/hello"
	"driver_server_settings/internal/handlers/http/router"
)

type Handlers struct {
	HTTP *router.Handlers
}

func NewHandlers(cfg *config.Config, services *Services) *Handlers {
	handlers := &Handlers{
		HTTP: &router.Handlers{
			Hello: hellohandler.New(cfg, services.Hello),
		},
	}
	return handlers
}
