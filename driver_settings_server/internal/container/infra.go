package container

import (
	"driver_server_settings/internal/config"
	"driver_server_settings/internal/infrastructure/postgres"
	"driver_server_settings/internal/infrastructure/redis"
)

type Infra struct {
	Redis    *redis.Client
	Postgres *postgres.Client
}

func NewInfra(cfg *config.Config) *Infra {
	redisClient := redis.New(cfg)

	pgClient, err := postgres.New(cfg)
	if err != nil {
		_ = redisClient.Close()
		panic(err)
	}

	infra := &Infra{
		Redis:    redisClient,
		Postgres: pgClient,
	}

	return infra
}

func (i *Infra) Close() {
	if i == nil {
		return
	}
	_ = i.Redis.Close()
	if i.Postgres != nil {
		i.Postgres.Close()
	}
}
