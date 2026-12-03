"""Базовая линия спроса и ожидаемый простой (PLAN.md 7.1, 7.3).

Строим агрегаты по (зона, день недели, 15-мин слот) из ``zone_demand``.

Критично не подглядывать в будущее: для каждого дня агрегат считается по
остальным дням того же слота (leave-one-date-out, LODO). Иначе при подсчете
rate в пятницу мы бы использовали спрос пятницы целиком, включая её конец.

Иерархия фолбэка при джойне:
    (zone, dow, slot) -> (zone, slot) -> (zone) -> NULL
"""

from __future__ import annotations

import duckdb
from pathlib import Path

from .db import write_parquet


SLOT_SECONDS = 15 * 60


def build_zone_demand_base(con: duckdb.DuckDBPyConnection) -> None:
    con.execute(
        """
CREATE OR REPLACE TABLE zd AS
SELECT
    zone,
    CAST(isodow(slot_start) AS INTEGER) AS dow,          -- 1=пн .. 7=вс
    CAST(hour(slot_start) * 4 + floor(minute(slot_start) / 15) AS INTEGER) AS slot,
    CAST(slot_start AS DATE) AS d,
    CAST(coalesce(orders, 0) AS INTEGER) AS orders,
    CAST(coalesce(rides, 0) AS INTEGER) AS rides,
    CAST(coalesce(cancelled_no_driver, 0) AS INTEGER) AS cancelled_no_driver,
    coalesce(avg_passenger_price, 0) AS avg_passenger_price,
    CAST(coalesce(drivers_in_feed, 0) AS INTEGER) AS drivers_in_feed,
    CAST(coalesce(drivers_with_bids, 0) AS INTEGER) AS drivers_with_bids
FROM zone_demand
WHERE zone IS NOT NULL AND slot_start IS NOT NULL
"""
    )


def _build_lodo(con: duckdb.DuckDBPyConnection, keys: list[str], out: str, cfg: dict) -> None:
    keys_sql = ", ".join(f'"{key}"' for key in keys)
    select_keys = ", ".join(f't."{key}"' for key in keys)
    on_sql = " AND ".join(f't."{key}" = dd."{key}"' for key in keys)

    baseline = cfg["baseline"]
    min_idle = float(baseline["min_idle_s"])
    max_idle = float(baseline["max_idle_s"])

    if baseline["demand_mode"] == "orders_plus_cancelled":
        demand_expr = "(coalesce(orders, 0) + coalesce(cancelled_no_driver, 0))"
    else:
        demand_expr = "coalesce(orders, 0)"

    # Кого считать конкурентами за заказ.
    # drivers_in_feed — «у кого зона была в ленте» (по описанию кейса),
    # drivers_with_bids — кто реально ставил (активная конкуренция).
    driver_mode = baseline.get("idle_driver_mode", "bids")
    feed_weight = float(baseline.get("idle_blend_feed_weight", 0.5))
    if driver_mode == "feed":
        driver_expr = "CAST(drivers_in_feed AS DOUBLE)"
    elif driver_mode == "blend":
        driver_expr = (
            f"({feed_weight:.4f} * CAST(drivers_in_feed AS DOUBLE) "
            f"+ {1.0 - feed_weight:.4f} * CAST(drivers_with_bids AS DOUBLE))"
        )
    else:  # bids
        driver_expr = "CAST(drivers_with_bids AS DOUBLE)"

    con.execute(
        f"""
CREATE OR REPLACE TABLE "{out}" AS
WITH aggregated AS (
    SELECT *,
           CAST(coalesce(orders, 0) * coalesce(avg_passenger_price, 0) AS DOUBLE) AS price_value
    FROM zd
),
tot AS (
    SELECT
        {keys_sql},
        CAST(sum(orders) AS INTEGER) AS orders,
        CAST(sum(rides) AS INTEGER) AS rides,
        CAST(sum(cancelled_no_driver) AS INTEGER) AS cancelled_no_driver,
        sum(price_value) AS price_value,
        CAST(sum(drivers_in_feed) AS INTEGER) AS drivers_in_feed,
        CAST(sum(drivers_with_bids) AS INTEGER) AS drivers_with_bids,
        CAST(count(DISTINCT d) AS INTEGER) AS n_days
    FROM aggregated
    GROUP BY ALL
),
by_day AS (
    SELECT
        {keys_sql},
        d,
        CAST(sum(orders) AS INTEGER) AS orders,
        CAST(sum(rides) AS INTEGER) AS rides,
        CAST(sum(cancelled_no_driver) AS INTEGER) AS cancelled_no_driver,
        sum(price_value) AS price_value,
        CAST(sum(drivers_in_feed) AS INTEGER) AS drivers_in_feed,
        CAST(sum(drivers_with_bids) AS INTEGER) AS drivers_with_bids
    FROM aggregated
    GROUP BY ALL
),
excluded AS (
    SELECT
        {select_keys},
        dd.d AS exclude_date,
        CAST(t.orders - coalesce(dd.orders, 0) AS INTEGER) AS orders,
        CAST(t.rides - coalesce(dd.rides, 0) AS INTEGER) AS rides,
        CAST(t.cancelled_no_driver - coalesce(dd.cancelled_no_driver, 0) AS INTEGER)
            AS cancelled_no_driver,
        t.price_value - coalesce(dd.price_value, 0) AS price_value,
        CAST(t.drivers_in_feed - coalesce(dd.drivers_in_feed, 0) AS INTEGER) AS drivers_in_feed,
        CAST(t.drivers_with_bids - coalesce(dd.drivers_with_bids, 0) AS INTEGER)
            AS drivers_with_bids,
        CAST(t.n_days - CASE WHEN dd.d IS NOT NULL THEN 1 ELSE 0 END AS INTEGER) AS n_days_excl
    FROM tot AS t
    LEFT JOIN by_day AS dd ON {on_sql}
)
SELECT
    *,
    CAST(orders AS DOUBLE) / NULLIF(n_days_excl, 0) AS orders_per_day,
    CAST(drivers_in_feed AS DOUBLE) / NULLIF(n_days_excl, 0) AS drivers_avg,
    CAST(orders AS DOUBLE) / greatest(CAST(drivers_in_feed AS DOUBLE), 1.0) AS orders_per_driver,
    CAST(cancelled_no_driver AS DOUBLE) / NULLIF(orders, 0) AS cancel_rate,
    CASE WHEN orders > 0 THEN price_value / orders END AS avg_price,
    least(
        greatest(
            {SLOT_SECONDS}.0 * (({driver_expr}) / NULLIF(n_days_excl, 0))
              / greatest(
                    ({demand_expr})::DOUBLE / NULLIF(n_days_excl, 0),
                    1.0
                ),
            {min_idle}
        ),
        {max_idle}
    ) AS idle_s
FROM excluded
"""
    )


def build_price_reference(con: duckdb.DuckDBPyConnection) -> None:
    """Медианы цены/км/мин по (зона, слот) — тоже leave-one-date-out."""
    con.execute(
        """
CREATE OR REPLACE TABLE price_day AS
SELECT
    from_zone AS zone,
    CAST(isodow(created_ts) AS INTEGER) AS dow,
    CAST(hour(created_ts) * 4 + floor(minute(created_ts) / 15) AS INTEGER) AS slot,
    CAST(created_ts AS DATE) AS d,
    count(*) AS n,
    median(passenger_price) AS med_price,
    median(passenger_price / NULLIF(trip_distance_m / 1000.0, 0)) AS med_price_km,
    median(passenger_price / NULLIF(trip_duration_s / 60.0, 0)) AS med_price_min
FROM order_facts
WHERE is_outlier = 0
  AND created_ts IS NOT NULL
  AND from_zone IS NOT NULL
GROUP BY ALL
"""
    )
    con.execute(
        """
CREATE OR REPLACE TABLE price_ref AS
SELECT
    a.zone,
    a.dow,
    a.slot,
    a.d AS exclude_date,
    median(b.med_price) AS med_price,
    median(b.med_price_km) AS med_price_km,
    median(b.med_price_min) AS med_price_min,
    CAST(count(*) AS INTEGER) AS n_days
FROM price_day AS a
JOIN price_day AS b
  ON a.zone = b.zone AND a.dow = b.dow AND a.slot = b.slot AND b.d <> a.d
GROUP BY a.zone, a.dow, a.slot, a.d
"""
    )


def build(con: duckdb.DuckDBPyConnection, cfg: dict) -> None:
    build_zone_demand_base(con)
    _build_lodo(con, ["zone", "dow", "slot"], "zone_baseline", cfg)
    _build_lodo(con, ["zone", "slot"], "zone_baseline_zs", cfg)
    _build_lodo(con, ["zone"], "zone_baseline_z", cfg)
    build_price_reference(con)


def save(con: duckdb.DuckDBPyConnection, out_dir: Path) -> None:
    for table in ("zone_baseline", "zone_baseline_zs", "zone_baseline_z", "price_ref"):
        if con.execute(
            "SELECT count(*) FROM information_schema.tables WHERE table_name = ?", [table]
        ).fetchone()[0]:
            write_parquet(con, table, Path(out_dir) / f"{table}.parquet")
