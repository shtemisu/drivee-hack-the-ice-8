package settings

import (
	"context"
	"fmt"

	"driver_server_settings/internal/domain"
)

func (s *Service) GetZones(ctx context.Context, driverID int64) (domain.Zones, error) {
	if driverID <= 0 {
		return domain.Zones{}, fmt.Errorf("%w: driver_id must be positive", domain.ErrInvalidSettings)
	}

	zones, err := s.settingsRepository.GetZones(ctx, driverID)
	if err != nil {
		return domain.Zones{}, err
	}

	return domain.Zones{
		PriorityZoneIDs: zones.Priority,
		IgnoredZoneIDs:  zones.Ignored,
	}, nil
}
