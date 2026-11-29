package config

import (
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	HTTP     HTTP
	Redis    Redis
	Postgres Postgres
}

type HTTP struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	RequestTimeout    time.Duration
	ShutdownTimeout   time.Duration
	MaxBodyBytes      int64
}

type Redis struct {
	Addr        string
	Password    string
	DB          int
	DialTimeout time.Duration
}

type Postgres struct {
	DSN      string
	MaxConns int32
}

func Load() *Config {
	_ = godotenv.Load()

	cfg := &Config{
		HTTP: HTTP{
			Addr:              envString("HTTP_ADDR", ":8080"),
			ReadHeaderTimeout: envDuration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second),
			RequestTimeout:    envDuration("HTTP_REQUEST_TIMEOUT", 5*time.Second),
			ShutdownTimeout:   envDuration("HTTP_SHUTDOWN_TIMEOUT", 5*time.Second),
			MaxBodyBytes:      envInt64("HTTP_MAX_BODY_BYTES", 1<<20),
		},
		Redis: Redis{
			Addr:        envString("REDIS_ADDR", "localhost:6379"),
			Password:    envString("REDIS_PASSWORD", ""),
			DB:          envInt("REDIS_DB", 0),
			DialTimeout: envDuration("REDIS_DIAL_TIMEOUT", 5*time.Second),
		},
		Postgres: Postgres{
			DSN:      envString("PG_DSN", "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"),
			MaxConns: int32(envInt("PG_MAX_CONNS", 8)),
		},
	}
	return cfg
}

func envString(key, fallback string) string {
	value := os.Getenv(key)
	if value != "" {
		return value
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func envInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func envInt64(key string, fallback int64) int64 {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		panic(err)
	}
	return parsed
}
