.PHONY: db migrate up down logs ps

include .env
export

COMPOSE = docker compose
GOOSE = go run github.com/pressly/goose/v3/cmd/goose@latest
MIGRATIONS_DIR = ./migrations
PG_DSN = postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@localhost:$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=disable

db:
	$(COMPOSE) up -d postgres
	@echo "Waiting for postgres..."
	@until docker exec drivee-postgres pg_isready -U $(POSTGRES_USER) -d $(POSTGRES_DB) >/dev/null 2>&1; do sleep 1; done

migrate: db
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$(PG_DSN)" up

up: migrate
	# $(COMPOSE) up -d --build
	$(COMPOSE) up -d --build driver_settings_server

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f driver_settings_server

ps:
	$(COMPOSE) ps
