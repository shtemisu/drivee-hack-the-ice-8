package router

import (
	"net/http"

	"driver_server_settings/internal/config"
	hellohandler "driver_server_settings/internal/handlers/http/handlers/hello"
	"driver_server_settings/internal/infrastructure/server"
)

type Handlers struct {
	Hello *hellohandler.Handler
}

func New(cfg *config.Config, handlers *Handlers) *http.ServeMux {
	mux := http.NewServeMux()
	
	mux.HandleFunc("POST /hello", server.Bind(cfg, handlers.Hello.Hello))
	
	return mux
}
