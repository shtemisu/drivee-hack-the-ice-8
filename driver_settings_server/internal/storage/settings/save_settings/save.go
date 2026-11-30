package save_settings

import (
	"context"
	"fmt"

	"driver_server_settings/internal/app/postgres"
)

func Save(ctx context.Context, pg *postgres.Pgx, driverID int64, settings Settings) error {
	const (
		deletePriorityZonesQuery = `
			DELETE FROM driver_zones_priority WHERE driver_id = $1
		`
		insertPriorityZonesQuery = `
			INSERT INTO driver_zones_priority (driver_id, zone_id)
			SELECT $1, unnest($2::bigint[])
			ON CONFLICT DO NOTHING
		`

		deleteIgnoredZonesQuery = `
			DELETE FROM driver_zones_ignore WHERE driver_id = $1
		`
		insertIgnoredZonesQuery = `
			INSERT INTO driver_zones_ignore (driver_id, zone_id)
			SELECT $1, unnest($2::bigint[])
			ON CONFLICT DO NOTHING
		`
	)

	tx, err := pg.Begin(ctx)
	if err != nil {
		return fmt.Errorf("save settings: begin: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	err = upsert(ctx, tx, driverID, settings)
	if err != nil {
		return err
	}

	err = replaceZones(ctx, tx, deletePriorityZonesQuery, insertPriorityZonesQuery, driverID, settings.PriorityZoneIDs)
	if err != nil {
		return err
	}

	err = replaceZones(ctx, tx, deleteIgnoredZonesQuery, insertIgnoredZonesQuery, driverID, settings.IgnoredZoneIDs)
	if err != nil {
		return err
	}

	err = tx.Commit(ctx)
	if err != nil {
		return fmt.Errorf("save settings: commit: %w", err)
	}

	return nil
}
