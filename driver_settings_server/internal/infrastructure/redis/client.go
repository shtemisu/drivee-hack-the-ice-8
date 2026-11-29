package redis

import (
	"context"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"driver_server_settings/internal/config"
)

type Client struct {
	client *goredis.Client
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
	return &Client{client: goredis.NewClient(options)}
}

func (c *Client) Ping(ctx context.Context) error {
	return c.client.Ping(ctx).Err()
}

func (c *Client) Get(ctx context.Context, key string) (string, error) {
	return c.client.Get(ctx, key).Result()
}

func (c *Client) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	return c.client.Set(ctx, key, value, ttl).Err()
}

func (c *Client) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}
