package router

import (
	"net/http"

	"driver_server_settings/internal/app/server"
	"driver_server_settings/internal/config"
	hellohandler "driver_server_settings/internal/handlers/http/handlers/hello"
	settingshandler "driver_server_settings/internal/handlers/http/handlers/settings"
)

type Handlers struct {
	Hello    *hellohandler.Handler
	Settings *settingshandler.Handler
}

func New(cfg *config.Config, handlers *Handlers) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /settings/save", server.Bind(cfg, handlers.Settings.SaveSettings))
	mux.HandleFunc("POST /settings/zones", server.Bind(cfg, handlers.Settings.GetZones))

	return mux
}
