package container

import (
	"driver_server_settings/internal/app/postgres"
	"driver_server_settings/internal/app/redis"
	"driver_server_settings/internal/config"
)

type App struct {
	Redis    *redis.Client
	Postgres *postgres.Pgx
}

func NewApp(cfg *config.Config) *App {
	redisClient := redis.New(cfg)

	pgClient, err := postgres.New(cfg)
	if err != nil {
		_ = redisClient.Close()
		panic(err)
	}

	app := &App{
		Redis:    redisClient,
		Postgres: pgClient,
	}

	return app
}

func (a *App) Close() {
	if a == nil {
		return
	}
	_ = a.Redis.Close()
	if a.Postgres != nil {
		a.Postgres.Close()
	}
}
