package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"driver_server_settings/internal/app/server"
	"driver_server_settings/internal/config"
	"driver_server_settings/internal/container"
	"driver_server_settings/internal/handlers/http/router"
)

func main() {
	err := run()
	if err != nil {
		panic(err)
	}
}

func run() error {
	cfg := config.Load()

	app := container.NewApp(cfg)
	defer app.Close()

	repositories := container.NewRepositories(app)
	services := container.NewServices(repositories)
	handlers := container.NewHandlers(cfg, services)
	mux := router.New(cfg, handlers.HTTP)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := server.New(cfg, mux).Run(ctx)
	return err
}
