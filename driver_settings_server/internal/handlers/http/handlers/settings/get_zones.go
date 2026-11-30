package settings

import (
	"context"
)

type getZonesRequest struct {
	DriverID int64 `json:"driver_id"`
}

type getZonesResponse struct {
	PriorityZoneIDs []int64 `json:"priority_zone_ids"`
	IgnoredZoneIDs  []int64 `json:"ignored_zone_ids"`
}

func (h *Handler) GetZones(ctx context.Context, request getZonesRequest) (getZonesResponse, error) {
	zones, err := h.settingsService.GetZones(ctx, request.DriverID)
	if err != nil {
		return getZonesResponse{}, err
	}

	return getZonesResponse{
		PriorityZoneIDs: zones.PriorityZoneIDs,
		IgnoredZoneIDs:  zones.IgnoredZoneIDs,
	}, nil
}
