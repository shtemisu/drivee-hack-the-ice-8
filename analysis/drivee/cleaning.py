"""Очистка заказов: выбросы и пересоздания (PLAN.md 4.4, 4.5).

Ничего не удаляем — только помечаем. Удаление на этапе обучения скрывает
проблемы данных и мешает считать, сколько заказов было на самом деле.
"""

from __future__ import annotations

import duckdb


def build_order_facts(con: duckdb.DuckDBPyConnection, cfg: dict) -> None:
    cleaning = cfg["cleaning"]

    min_duration = int(cleaning["min_trip_duration_s"])
    max_duration = int(cleaning["max_trip_duration_s"])
    min_distance = int(cleaning["min_trip_distance_m"])
    max_distance = int(cleaning["max_trip_distance_m"])
    min_price = float(cleaning["min_price"])
    window = int(cleaning["recreation_window_s"])
    include_distance = bool(cleaning["recreation_include_distance"])

    key_parts = [
        "coalesce(from_zone, '')",
        "coalesce(to_zone, '')",
        "coalesce(CAST(passenger_price AS VARCHAR), '')",
    ]
    if include_distance:
        key_parts.append("coalesce(CAST(trip_distance_m AS VARCHAR), '')")
        key_parts.append("coalesce(CAST(trip_duration_s AS VARCHAR), '')")
    key_sql = "concat_ws('|', %s)" % ", ".join(key_parts)

    # Пересоздание: пассажир отменил заказ и создал заново (PLAN.md 4.5).
    # Считаем два заказа одним «пересозданием», если ключ (зоны, цена, путь)
    # совпадает и новый создан не позже чем через window секунд после
    # окончания предыдущего. Момент окончания: cancel_ts, иначе оценка
    # created_ts + trip_duration_s.
    duration_expr = (
        f"coalesce(cancel_ts, created_ts + to_seconds(coalesce(trip_duration_s, 0)))"
    )

    con.execute(
        f"""
CREATE OR REPLACE TABLE order_facts AS
WITH base AS (
    SELECT *, {key_sql} AS recreation_key
    FROM orders
    WHERE order_id IS NOT NULL
),
lagged AS (
    SELECT
        *,
        lag({duration_expr}) OVER (
            PARTITION BY recreation_key ORDER BY created_ts, order_id
        ) AS prev_end_ts
    FROM base
),
flagged AS (
    SELECT
        *,
        CAST(
            CASE
                WHEN prev_end_ts IS NOT NULL
                 AND date_diff('second', prev_end_ts, created_ts) <= {window}
                THEN 0 ELSE 1
            END AS INTEGER
        ) AS is_new_recreation_group
    FROM lagged
),
numbered AS (
    SELECT
        *,
        CAST(sum(is_new_recreation_group) OVER (
            PARTITION BY recreation_key
            ORDER BY created_ts, order_id
            ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
        ) AS INTEGER) AS recreation_group
    FROM flagged
),
ranked AS (
    SELECT
        *,
        CAST(row_number() OVER (
            PARTITION BY recreation_key, recreation_group
            ORDER BY created_ts, order_id
        ) AS INTEGER) AS recreation_index
    FROM numbered
)
SELECT
    order_id,
    created_ts,
    from_zone,
    to_zone,
    trip_distance_m,
    trip_duration_s,
    passenger_price,
    recommended_price,
    status,
    final_price,
    cancel_ts,
    recreation_key,
    recreation_group,
    recreation_index,
    CAST(CASE WHEN recreation_index > 1 THEN 1 ELSE 0 END AS INTEGER) AS is_recreation,
    CAST(CASE WHEN trip_duration_s IS NOT NULL
               AND (trip_duration_s < {min_duration} OR trip_duration_s > {max_duration})
              THEN 1 ELSE 0 END AS INTEGER) AS is_outlier_duration,
    CAST(CASE WHEN trip_distance_m IS NOT NULL
               AND (trip_distance_m < {min_distance} OR trip_distance_m > {max_distance})
              THEN 1 ELSE 0 END AS INTEGER) AS is_outlier_distance,
    CAST(CASE WHEN passenger_price IS NULL OR passenger_price < {min_price}
              THEN 1 ELSE 0 END AS INTEGER) AS is_invalid_price,
    CAST(CASE WHEN (trip_duration_s IS NOT NULL
                    AND (trip_duration_s < {min_duration} OR trip_duration_s > {max_duration}))
                   OR (trip_distance_m IS NOT NULL
                       AND (trip_distance_m < {min_distance} OR trip_distance_m > {max_distance}))
                   OR passenger_price IS NULL OR passenger_price < {min_price}
                   OR created_ts IS NULL
              THEN 1 ELSE 0 END AS INTEGER) AS is_outlier
FROM ranked
"""
    )
