package save_settings

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func replaceZones(
	ctx context.Context,
	tx pgx.Tx,
	deleteQuery string,
	insertQuery string,
	driverID int64,
	zoneIDs []int64,
) error {
	if zoneIDs == nil {
		return nil
	}

	_, err := tx.Exec(ctx, deleteQuery, driverID)
	if err != nil {
		return fmt.Errorf("save settings: delete zones: %w", err)
	}

	if len(zoneIDs) == 0 {
		return nil
	}

	_, err = tx.Exec(ctx, insertQuery, driverID, zoneIDs)
	if err != nil {
		return fmt.Errorf("save settings: insert zones: %w", err)
	}

	return nil
}
