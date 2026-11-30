package container

import (
	"driver_server_settings/internal/config"
	hellohandler "driver_server_settings/internal/handlers/http/handlers/hello"
	settingshandler "driver_server_settings/internal/handlers/http/handlers/settings"
	"driver_server_settings/internal/handlers/http/router"
)

type Handlers struct {
	HTTP *router.Handlers
}

func NewHandlers(cfg *config.Config, services *Services) *Handlers {
	handlers := &Handlers{
		HTTP: &router.Handlers{
			Hello:    hellohandler.New(cfg, services.Hello),
			Settings: settingshandler.New(cfg, services.Settings),
		},
	}
	return handlers
}
