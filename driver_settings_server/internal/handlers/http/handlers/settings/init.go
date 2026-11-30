package settings

import (
	"driver_server_settings/internal/config"
	settingsservice "driver_server_settings/internal/services/settings"
)

type Handler struct {
	cfg             *config.Config
	settingsService *settingsservice.Service
}

func New(cfg *config.Config, settingsService *settingsservice.Service) *Handler {
	return &Handler{
		cfg:             cfg,
		settingsService: settingsService,
	}
}
