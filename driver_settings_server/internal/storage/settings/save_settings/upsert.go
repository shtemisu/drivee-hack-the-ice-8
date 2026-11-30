package save_settings

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func upsert(ctx context.Context, tx pgx.Tx, driverID int64, settings Settings) error {
	const upsertQuery = `
		INSERT INTO driver_settings (
			driver_id,
			min_price,
			desired_income_per_hour,
			max_order_distance_km,
			max_pickup_distance_km
		) VALUES ($1, COALESCE($2, 0), COALESCE($3, 0), COALESCE($4, 0), COALESCE($5, 0))
		ON CONFLICT (driver_id) DO UPDATE SET
			min_price = COALESCE($2, driver_settings.min_price),
			desired_income_per_hour = COALESCE($3, driver_settings.desired_income_per_hour),
			max_order_distance_km = COALESCE($4, driver_settings.max_order_distance_km),
			max_pickup_distance_km = COALESCE($5, driver_settings.max_pickup_distance_km)`

	_, err := tx.Exec(
		ctx,
		upsertQuery,
		driverID,
		settings.MinPrice,
		settings.DesiredIncomePerHour,
		settings.MaxOrderDistanceKm,
		settings.MaxPickupDistanceKm,
	)
	if err != nil {
		return fmt.Errorf("save settings: upsert: %w", err)
	}

	return nil
}
