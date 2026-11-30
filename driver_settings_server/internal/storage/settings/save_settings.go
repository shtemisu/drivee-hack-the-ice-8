package settings

import (
	"context"

	"driver_server_settings/internal/storage/settings/save_settings"
)

func (r *Repository) SaveSettings(ctx context.Context, driverID int64, settings save_settings.Settings) error {
	return save_settings.Save(ctx, r.pgx, driverID, settings)
}
