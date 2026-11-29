package container

import "driver_server_settings/internal/services/hello"

type Services struct {
	Hello *hello.Service
}

func NewServices(_ *Repositories) *Services {
	services := &Services{
		Hello: hello.New(),
	}

	return services
}
