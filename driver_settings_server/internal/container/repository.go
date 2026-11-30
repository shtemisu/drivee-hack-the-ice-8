package container

import (
	"driver_server_settings/internal/storage/settings"
)

type Repositories struct {
	Settings *settings.Repository
}

func NewRepositories(app *App) *Repositories {
	return &Repositories{
		Settings: settings.New(app.Postgres),
	}
}
