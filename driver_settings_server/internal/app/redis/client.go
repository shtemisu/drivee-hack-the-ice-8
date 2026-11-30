package redis

import (
	goredis "github.com/redis/go-redis/v9"

	"driver_server_settings/internal/config"
)

type Client struct {
	goredis.Client
}

func New(cfg *config.Config) *Client {
	options := &goredis.Options{
		Addr:         cfg.Redis.Addr,
		Password:     cfg.Redis.Password,
		DB:           cfg.Redis.DB,
		DialTimeout:  cfg.Redis.DialTimeout,
		ReadTimeout:  cfg.Redis.DialTimeout,
		WriteTimeout: cfg.Redis.DialTimeout,
	}

	return &Client{*goredis.NewClient(options)}
}
