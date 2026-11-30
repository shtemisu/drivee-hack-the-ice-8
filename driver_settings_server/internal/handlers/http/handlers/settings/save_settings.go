package settings

import (
	"context"

	"driver_server_settings/internal/domain"
)

type saveSettingsRequest struct {
	DriverID             int64    `json:"driver_id"`
	MinPrice             *int32   `json:"min_price"`
	DesiredIncomePerHour *int32   `json:"desired_income_per_hour"`
	MaxOrderDistanceKm   *float64 `json:"max_order_distance_km"`
	MaxPickupDistanceKm  *float64 `json:"max_pickup_distance_km"`
	PriorityZoneIDs      []int64  `json:"priority_zone_ids"`
	IgnoredZoneIDs       []int64  `json:"ignored_zone_ids"`
}

func (h *Handler) SaveSettings(ctx context.Context, request saveSettingsRequest) (struct{}, error) {
	settings, err := domain.NewDriverSettings(
		request.MinPrice,
		request.DesiredIncomePerHour,
		request.MaxOrderDistanceKm,
		request.MaxPickupDistanceKm,
		request.PriorityZoneIDs,
		request.IgnoredZoneIDs,
	)
	if err != nil {
		return struct{}{}, err
	}

	err = h.settingsService.SaveSettings(ctx, request.DriverID, settings)
	if err != nil {
		return struct{}{}, err
	}

	return struct{}{}, nil
}
