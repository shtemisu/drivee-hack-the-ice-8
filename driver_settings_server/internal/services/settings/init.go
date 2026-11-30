package settings

import (
	"context"

	storagesettings "driver_server_settings/internal/storage/settings"
	"driver_server_settings/internal/storage/settings/save_settings"
)

type SettingsRepository interface {
	SaveSettings(ctx context.Context, driverID int64, settings save_settings.Settings) error
	GetZones(ctx context.Context, driverID int64) (storagesettings.Zones, error)
}

type Service struct {
	settingsRepository SettingsRepository
}

func New(settingsRepository SettingsRepository) *Service {
	return &Service{settingsRepository: settingsRepository}
}
