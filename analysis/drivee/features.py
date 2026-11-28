"""Таблица для обучения: одна строка = (смена, водитель, заказ) + фичи.

Фичи (PLAN.md 7.2) берутся ТОЛЬКО из данных, доступных в момент first_seen_ts:
цена и рекомендация, маршрут, расстояние подачи, зона/час/слот, спрос в зоне
из LODO-базовой линии, тип источника, wave.

Поля-исходы (status, final_price, cancel_ts) остаются в таблице, но
используются только для лейблов и метрик — в признаки они не попадают.
"""

from __future__ import annotations

from pathlib import Path

import duckdb

from .db import write_parquet

# Строки, которые идут в обучение и в оценку правил
TRAIN_FILTER = "is_outlier = 0 AND is_recreation = 0"

# Признаки для модели/правила — только доступные в момент решения
FEATURES = [
    "passenger_price",
    "recommended_price",
    "price_ratio",
    "trip_distance_m",
    "trip_duration_s_eff",
    "price_per_km",
    "price_per_min",
    "pickup_m_direct",
    "pickup_s_cal",
    "pickup_over_trip",
    "from_zone_orders_per_driver",
    "from_zone_cancel_rate",
    "to_zone_orders_per_driver",
    "to_zone_cancel_rate",
    "to_zone_idle_s",
    "to_zone_avg_price",
    "rel_price_km",
    "rel_price_min",
    "dow",
    "slot",
    "is_smartnotif",
    "wave_num",
    "seen_delay_s",
]

CATEGORICAL = ["dow", "slot"]


def build(con: duckdb.DuckDBPyConnection, cfg: dict) -> None:
    feat = cfg["features"]
    speed_mps = float(feat["trip_fallback_speed_kmh"]) / 3.6
    min_trip_m = float(feat["min_trip_distance_m"])
    default_idle = float(feat["default_idle_s"])

    dow_expr = "CAST(isodow(o.created_ts) AS INTEGER)"
    slot_expr = (
        "CAST(hour(o.created_ts) * 4 + floor(minute(o.created_ts) / 15) AS INTEGER)"
    )
    date_expr = "CAST(o.created_ts AS DATE)"

    con.execute(
        f"""
CREATE OR REPLACE TABLE dataset AS
WITH joined AS (
    SELECT
        e.shift_id,
        e.driver_id,
        e.order_id,
        e.source,
        e.first_seen_ts,
        e.pickup_m_direct,
        o.created_ts,
        o.from_zone,
        o.to_zone,
        o.trip_distance_m,
        o.trip_duration_s,
        o.passenger_price,
        o.recommended_price,
        o.status,
        o.final_price,
        o.cancel_ts,
        o.is_recreation,
        o.recreation_index,
        o.is_outlier,
        o.is_outlier_duration,
        o.is_outlier_distance,
        o.is_invalid_price,
        {dow_expr} AS dow,
        {slot_expr} AS slot,
        CAST(hour(o.created_ts) AS INTEGER) AS hour_of_day,
        {date_expr} AS order_date,
        pickup_time_s(e.pickup_m_direct) AS pickup_s_cal,
        CAST(date_diff('second', o.created_ts, e.first_seen_ts) AS INTEGER) AS seen_delay_s,
        TRY_CAST(wave AS INTEGER) AS wave_num,
        CAST(e.source = 'smartnotif' AS INTEGER) AS is_smartnotif,

        b.orders_per_driver AS fz_orders_per_driver,
        b.cancel_rate AS fz_cancel_rate,
        b.avg_price AS fz_avg_price,
        b.idle_s AS fz_idle_s,
        b2.orders_per_driver AS fz2_orders_per_driver,
        b2.cancel_rate AS fz2_cancel_rate,
        b2.avg_price AS fz2_avg_price,
        b2.idle_s AS fz2_idle_s,
        b3.orders_per_driver AS fz3_orders_per_driver,
        b3.cancel_rate AS fz3_cancel_rate,
        b3.avg_price AS fz3_avg_price,
        b3.idle_s AS fz3_idle_s,

        d.orders_per_driver AS tz_orders_per_driver,
        d.cancel_rate AS tz_cancel_rate,
        d.avg_price AS tz_avg_price,
        d.idle_s AS tz_idle_s,
        d2.orders_per_driver AS tz2_orders_per_driver,
        d2.cancel_rate AS tz2_cancel_rate,
        d2.avg_price AS tz2_avg_price,
        d2.idle_s AS tz2_idle_s,
        d3.orders_per_driver AS tz3_orders_per_driver,
        d3.cancel_rate AS tz3_cancel_rate,
        d3.avg_price AS tz3_avg_price,
        d3.idle_s AS tz3_idle_s,

        pr.med_price AS ref_med_price,
        pr.med_price_km AS ref_med_price_km,
        pr.med_price_min AS ref_med_price_min
    FROM order_exposures AS e
    JOIN order_facts AS o USING (order_id)
    LEFT JOIN zone_baseline AS b
           ON b.zone = o.from_zone AND b.dow = {dow_expr}
          AND b.slot = {slot_expr} AND b.exclude_date = {date_expr}
    LEFT JOIN zone_baseline_zs AS b2
           ON b2.zone = o.from_zone AND b2.slot = {slot_expr}
          AND b2.exclude_date = {date_expr}
    LEFT JOIN zone_baseline_z AS b3
           ON b3.zone = o.from_zone AND b3.exclude_date = {date_expr}
    LEFT JOIN zone_baseline AS d
           ON d.zone = o.to_zone AND d.dow = {dow_expr}
          AND d.slot = {slot_expr} AND d.exclude_date = {date_expr}
    LEFT JOIN zone_baseline_zs AS d2
           ON d2.zone = o.to_zone AND d2.slot = {slot_expr}
          AND d2.exclude_date = {date_expr}
    LEFT JOIN zone_baseline_z AS d3
           ON d3.zone = o.to_zone AND d3.exclude_date = {date_expr}
    LEFT JOIN price_ref AS pr
           ON pr.zone = o.from_zone AND pr.dow = {dow_expr}
          AND pr.slot = {slot_expr} AND pr.exclude_date = {date_expr}
)
SELECT
    * EXCLUDE (
        fz_orders_per_driver, fz_cancel_rate, fz_avg_price, fz_idle_s,
        fz2_orders_per_driver, fz2_cancel_rate, fz2_avg_price, fz2_idle_s,
        fz3_orders_per_driver, fz3_cancel_rate, fz3_avg_price, fz3_idle_s,
        tz_orders_per_driver, tz_cancel_rate, tz_avg_price, tz_idle_s,
        tz2_orders_per_driver, tz2_cancel_rate, tz2_avg_price, tz2_idle_s,
        tz3_orders_per_driver, tz3_cancel_rate, tz3_avg_price, tz3_idle_s
    ),

    coalesce(fz_orders_per_driver, fz2_orders_per_driver, fz3_orders_per_driver)
        AS from_zone_orders_per_driver,
    coalesce(fz_cancel_rate, fz2_cancel_rate, fz3_cancel_rate) AS from_zone_cancel_rate,
    coalesce(tz_orders_per_driver, tz2_orders_per_driver, tz3_orders_per_driver)
        AS to_zone_orders_per_driver,
    coalesce(tz_cancel_rate, tz2_cancel_rate, tz3_cancel_rate) AS to_zone_cancel_rate,
    coalesce(tz_idle_s, tz2_idle_s, tz3_idle_s, {default_idle}) AS to_zone_idle_s,
    coalesce(tz_avg_price, tz2_avg_price, tz3_avg_price) AS to_zone_avg_price,

    coalesce(trip_duration_s, CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER))
        AS trip_duration_s_eff,

    CASE WHEN passenger_price > 0 AND recommended_price > 0
         THEN passenger_price / recommended_price END AS price_ratio,
    CASE WHEN trip_distance_m >= {min_trip_m}
         THEN passenger_price / (trip_distance_m / 1000.0) END AS price_per_km,
    CASE WHEN coalesce(trip_duration_s, CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER))
              > 0
         THEN passenger_price
              / (coalesce(trip_duration_s, CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER))
                 / 60.0) END AS price_per_min,
    CASE WHEN trip_distance_m >= {min_trip_m}
         THEN pickup_m_direct / CAST(trip_distance_m AS DOUBLE) END AS pickup_over_trip,
    CASE WHEN ref_med_price_km > 0 AND trip_distance_m > 0
         THEN (passenger_price / (trip_distance_m / 1000.0)) / ref_med_price_km END
        AS rel_price_km,
    CASE WHEN ref_med_price_min > 0
              AND coalesce(trip_duration_s,
                           CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER)) > 0
         THEN (passenger_price
               / (coalesce(trip_duration_s,
                           CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER))
                  / 60.0)) / ref_med_price_min END
        AS rel_price_min,

    -- Целевая метрика 7.1: цена / (подача + поездка + ожидаемый простой после высадки)
    3600.0 * passenger_price
        / NULLIF(
            coalesce(pickup_s_cal, 0)
            + coalesce(trip_duration_s,
                       CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER), 0)
            + coalesce(tz_idle_s, tz2_idle_s, tz3_idle_s, {default_idle}),
          0) AS rate_expected_per_hour,

    -- То же, но с фактической ценой поездки (для лейблов)
    3600.0 * coalesce(final_price, passenger_price)
        / NULLIF(
            coalesce(pickup_s_cal, 0)
            + coalesce(trip_duration_s,
                       CAST(trip_distance_m / NULLIF({speed_mps}, 0) AS INTEGER), 0)
            + coalesce(tz_idle_s, tz2_idle_s, tz3_idle_s, {default_idle}),
          0) AS rate_realized_per_hour
FROM joined
"""
    )


def save(con: duckdb.DuckDBPyConnection, out_dir: Path) -> None:
    write_parquet(con, "dataset", Path(out_dir) / "dataset.parquet")


def summary(con: duckdb.DuckDBPyConnection) -> dict:
    row = con.execute(
        f"""
SELECT
    count(*) AS rows,
    count(DISTINCT shift_id) AS shifts,
    count(DISTINCT driver_id) AS drivers,
    count(DISTINCT order_id) AS orders,
    sum(is_outlier) AS outliers,
    sum(is_recreation) AS recreations,
    count(*) FILTER (WHERE {TRAIN_FILTER}) AS trainable_rows,
    count(*) FILTER (WHERE {TRAIN_FILTER} AND rate_realized_per_hour IS NOT NULL)
        AS rows_with_rate,
    min(first_seen_ts) AS first_ts,
    max(first_seen_ts) AS last_ts
FROM dataset
"""
    ).fetchone()
    keys = [
        "rows",
        "shifts",
        "drivers",
        "orders",
        "outliers",
        "recreations",
        "trainable_rows",
        "rows_with_rate",
        "first_ts",
        "last_ts",
    ]
    return {
        key: (value.isoformat() if hasattr(value, "isoformat") else value)
        for key, value in zip(keys, row)
    }
