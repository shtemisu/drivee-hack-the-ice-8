package settings

import (
	"driver_server_settings/internal/app/postgres"
)

type Repository struct {
	pgx *postgres.Pgx
}

func New(pgx *postgres.Pgx) *Repository {
	return &Repository{pgx: pgx}
}
