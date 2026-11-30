package settings

import (
	"context"
	"fmt"
)

type Zones struct {
	Priority []int64
	Ignored  []int64
}

func (r *Repository) GetZones(ctx context.Context, driverID int64) (Zones, error) {
	const selectPriorityZonesQuery = `
		SELECT COALESCE(array_agg(zone_id ORDER BY zone_id), '{}'::bigint[]) FROM driver_zones_priority WHERE driver_id = $1
	`
	const selectIgnoredZonesQuery = `
		SELECT COALESCE(array_agg(zone_id ORDER BY zone_id), '{}'::bigint[]) FROM driver_zones_ignore WHERE driver_id = $1
	`

	priority, err := r.getZoneIDs(ctx, selectPriorityZonesQuery, driverID)
	if err != nil {
		return Zones{}, err
	}

	ignored, err := r.getZoneIDs(ctx, selectIgnoredZonesQuery, driverID)
	if err != nil {
		return Zones{}, err
	}

	return Zones{Priority: priority, Ignored: ignored}, nil
}

func (r *Repository) getZoneIDs(ctx context.Context, query string, driverID int64) ([]int64, error) {
	var zoneIDs []int64
	err := r.pgx.QueryRow(ctx, query, driverID).Scan(&zoneIDs)
	if err != nil {
		return nil, fmt.Errorf("get zones: scan: %w", err)
	}

	return zoneIDs, nil
}
