package settings

import (
	"context"

	"personal-ai-assistant/internal/domain"
)

// Static возвращает настройки по умолчанию: без личных фильтров.
// Позже на этом месте появится PostgreSQL-реализация.
type Static struct{}

func NewStatic() Static {
	return Static{}
}

func (Static) Get(ctx context.Context, driverID int) (domain.DriverSettings, error) {
	if err := ctx.Err(); err != nil {
		return domain.DriverSettings{}, err
	}
	return domain.DriverSettings{}, nil
}
