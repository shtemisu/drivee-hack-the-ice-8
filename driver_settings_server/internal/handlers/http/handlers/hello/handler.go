package hello

import (
	"driver_server_settings/internal/config"
	helloservice "driver_server_settings/internal/services/hello"
)

type Handler struct {
	cfg          *config.Config
	helloService *helloservice.Service
}

func New(cfg *config.Config, helloService *helloservice.Service) *Handler {
	return &Handler{cfg: cfg, helloService: helloService}
}
