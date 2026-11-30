package settings

import (
	"context"
	"fmt"

	"driver_server_settings/internal/domain"
	"driver_server_settings/internal/storage/settings/save_settings"
)

func (s *Service) SaveSettings(ctx context.Context, driverID int64, settings domain.DriverSettings) error {
	if driverID <= 0 {
		return fmt.Errorf("%w: driver_id must be positive", domain.ErrInvalidSettings)
	}

	err := s.settingsRepository.SaveSettings(ctx, driverID, save_settings.Settings{
		MinPrice:             settings.MinPrice,
		DesiredIncomePerHour: settings.DesiredIncomePerHour,
		MaxOrderDistanceKm:   settings.MaxOrderDistanceKm,
		MaxPickupDistanceKm:  settings.MaxPickupDistanceKm,
		PriorityZoneIDs:      settings.PriorityZoneIDs,
		IgnoredZoneIDs:       settings.IgnoredZoneIDs,
	})
	if err != nil {
		return err
	}

	return nil
}
