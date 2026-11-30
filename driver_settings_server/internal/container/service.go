package container

import (
	"driver_server_settings/internal/services/hello"
	"driver_server_settings/internal/services/settings"
)

type Services struct {
	Hello    *hello.Service
	Settings *settings.Service
}

func NewServices(repositories *Repositories) *Services {
	services := &Services{
		Hello:    hello.New(),
		Settings: settings.New(repositories.Settings),
	}

	return services
}
