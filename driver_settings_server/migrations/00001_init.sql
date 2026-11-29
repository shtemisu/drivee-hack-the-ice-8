-- +goose Up
CREATE TABLE IF NOT EXISTS zones (
    id BIGSERIAL PRIMARY KEY,
    info JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE IF NOT EXISTS driver_settings (
    driver_id BIGINT PRIMARY KEY,
    min_price INT NOT NULL,
    desired_income_per_hour INT NOT NULL,
    max_order_distance_km DOUBLE PRECISION NOT NULL,
    max_pickup_distance_km DOUBLE PRECISION NOT NULL
);

CREATE TABLE IF NOT EXISTS driver_zones_priority (
    driver_id BIGINT NOT NULL REFERENCES driver_settings(driver_id) ON DELETE CASCADE,
    zone_id BIGINT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    PRIMARY KEY (driver_id, zone_id)
);

CREATE TABLE IF NOT EXISTS driver_zones_ignore (
    driver_id BIGINT NOT NULL REFERENCES driver_settings(driver_id) ON DELETE CASCADE,
    zone_id BIGINT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    PRIMARY KEY (driver_id, zone_id)
);

-- +goose Down
DROP TABLE IF EXISTS driver_zones_ignore;
DROP TABLE IF EXISTS driver_zones_priority;
DROP TABLE IF EXISTS driver_settings;
DROP TABLE IF EXISTS zones;
