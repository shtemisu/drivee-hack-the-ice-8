"""Лейблы «выгодный заказ» (PLAN.md 7.3).

Источники:
  1. ``label_experienced`` — «подражание опытным»: заказ был взят и довезен
     водителем из верхнего квантиля по заработку в час (7.3.2).
  2. ``label_rule`` — правило-гипотеза: rate заказа в верхних (1-q) по группе
     (зона, день недели, слот). Порог считается ТОЛЬКО по train-дням и только
     на выполненных заказах (7.3.1).
  3. ``label_model`` — вероятность LightGBM (model.py), цель — label_experienced.

holdout: последние ``evaluation.holdout_days`` дней по датам заказов.
"""

from __future__ import annotations

import datetime as dt

import duckdb

from .features import TRAIN_FILTER


def _driver_profile(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    exp = cfg["experienced"]
    min_h = float(exp["min_shift_hours"])
    max_h = float(exp["max_shift_hours"])
    min_rides = int(exp["min_rides_per_shift"])
    min_shifts = int(exp["min_shifts"])
    quantile = float(exp["quantile"])

    con.execute(
        f"""
CREATE OR REPLACE TABLE shift_hourly AS
SELECT
    shift_id,
    driver_id,
    hours,
    rides,
    earnings,
    CASE WHEN hours > 0 THEN earnings / hours END AS hourly
FROM (
    SELECT
        shift_id,
        driver_id,
        CAST(date_diff('second', shift_start, shift_end) / 3600.0 AS DOUBLE) AS hours,
        CAST(coalesce(rides, 0) AS INTEGER) AS rides,
        coalesce(earnings, 0) AS earnings
    FROM shifts
    WHERE shift_start IS NOT NULL AND shift_end IS NOT NULL
) AS s
WHERE hours BETWEEN {min_h} AND {max_h}
  AND rides >= {min_rides}
"""
    )

    con.execute(
        f"""
CREATE OR REPLACE TABLE driver_profile AS
SELECT
    driver_id,
    CAST(count(*) AS INTEGER) AS n_shifts,
    CAST(sum(rides) AS INTEGER) AS rides,
    sum(earnings) AS earnings,
    sum(hours) AS hours,
    median(hourly) AS median_hourly,
    sum(earnings) / NULLIF(sum(hours), 0) AS overall_hourly
FROM shift_hourly
WHERE hourly IS NOT NULL
GROUP BY driver_id
HAVING count(*) >= {min_shifts}
"""
    )

    row = con.execute(
        f"SELECT quantile_cont(median_hourly, {quantile}) FROM driver_profile"
    ).fetchone()
    threshold = float(row[0]) if row and row[0] is not None else None

    if threshold is None:
        con.execute(
            "CREATE OR REPLACE TABLE experienced_drivers AS "
            "SELECT driver_id, CAST(NULL AS DOUBLE) AS median_hourly, "
            "CAST(NULL AS INTEGER) AS is_experienced "
            "FROM driver_profile WHERE 1 = 0"
        )
    else:
        con.execute(
            f"""
CREATE OR REPLACE TABLE experienced_drivers AS
SELECT
    driver_id,
    median_hourly,
    CAST(median_hourly >= {threshold} AS INTEGER) AS is_experienced
FROM driver_profile
"""
        )

    total, experienced = con.execute(
        "SELECT count(*), count(*) FILTER (WHERE is_experienced = 1) FROM experienced_drivers"
    ).fetchone()

    return {
        "threshold_rub_per_hour": None if threshold is None else round(threshold, 1),
        "quantile": quantile,
        "drivers_with_profile": int(total or 0),
        "experienced_drivers": int(experienced or 0),
    }


def _split_dates(con: duckdb.DuckDBPyConnection, cfg: dict) -> tuple[dt.date | None, dt.date | None]:
    dates = [
        row[0]
        for row in con.execute(
            "SELECT DISTINCT order_date FROM dataset WHERE order_date IS NOT NULL ORDER BY 1"
        ).fetchall()
    ]
    if not dates:
        return None, None
    holdout = int(cfg["evaluation"]["holdout_days"])
    if len(dates) <= holdout + 1:
        holdout = max(1, len(dates) // 5)
    cutoff = dates[-holdout]
    return cutoff, dates[0]


def _build_train_dates(con: duckdb.DuckDBPyConnection, cutoff: dt.date | None) -> None:
    if cutoff is None:
        con.execute(
            "CREATE OR REPLACE TABLE train_dates AS "
            "SELECT CAST(NULL AS DATE) AS order_date WHERE 1 = 0"
        )
    else:
        con.execute(
            "CREATE OR REPLACE TABLE train_dates AS "
            f"SELECT DISTINCT order_date FROM dataset WHERE order_date < DATE '{cutoff.isoformat()}'"
        )


def _rule_thresholds(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    rule = cfg["rule"]
    quantile = float(rule["quantile"])
    min_rows = int(rule["min_group_rows"])
    group = list(rule["group"])

    allowed = {"from_zone", "to_zone", "dow", "slot", "hour_of_day"}
    unknown = [column for column in group if column not in allowed]
    if unknown:
        raise ValueError(f"rule.group содержит неизвестные колонки: {unknown}")
    # Порог: ₽/час в верхних (1 - q) среди ВЫПОЛНЕННЫХ заказов train-периода.
    con.execute(
        f"""
CREATE OR REPLACE TABLE rule_threshold_group AS
SELECT
    {", ".join(group)},
    CAST(count(*) AS INTEGER) AS n,
    quantile_cont(rate_expected_per_hour, {quantile}) AS threshold
FROM dataset
JOIN train_dates USING (order_date)
WHERE {TRAIN_FILTER}
  AND status = 'done'
  AND rate_expected_per_hour IS NOT NULL
GROUP BY ALL
HAVING count(*) >= {min_rows}
"""
    )

    global_row = con.execute(
        f"""
SELECT quantile_cont(rate_expected_per_hour, {quantile})
FROM dataset
JOIN train_dates USING (order_date)
WHERE {TRAIN_FILTER} AND status = 'done' AND rate_expected_per_hour IS NOT NULL
"""
    ).fetchone()
    global_threshold = float(global_row[0]) if global_row and global_row[0] is not None else None

    return {
        "quantile": quantile,
        "group": group,
        "min_group_rows": min_rows,
        "global_threshold_rub_per_hour": None
        if global_threshold is None
        else round(global_threshold, 1),
        "groups_with_threshold": int(
            con.execute("SELECT count(*) FROM rule_threshold_group").fetchone()[0]
        ),
        "threshold_basis": "status='done', rate_expected_per_hour, train dates only",
    }


def build(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    experienced = _driver_profile(con, cfg)
    cutoff, first_date = _split_dates(con, cfg)
    _build_train_dates(con, cutoff)
    rule_params = _rule_thresholds(con, cfg)

    group = list(cfg["rule"]["group"])
    group_join = " AND ".join(f'd."{column}" = g."{column}"' for column in group)

    if cutoff is not None:
        con.execute(
            f"CREATE OR REPLACE TABLE split_info AS "
            f"SELECT DATE '{cutoff.isoformat()}' AS test_from, "
            f"DATE '{first_date.isoformat()}' AS data_from"
        )
    else:
        con.execute(
            "CREATE OR REPLACE TABLE split_info AS "
            "SELECT CAST(NULL AS DATE) AS test_from, CAST(NULL AS DATE) AS data_from"
        )

    global_threshold_sql = (
        "NULL"
        if rule_params["global_threshold_rub_per_hour"] is None
        else str(rule_params["global_threshold_rub_per_hour"])
    )

    con.execute(
        f"""
CREATE OR REPLACE TABLE dataset_labeled AS
WITH exp_done AS (
    SELECT DISTINCT b.order_id
    FROM bids AS b
    JOIN experienced_drivers AS e ON e.driver_id = b.driver_id
    WHERE b.outcome = 'done' AND e.is_experienced = 1
),
scored AS (
    SELECT
        d.*,
        CAST(CASE WHEN d.status = 'done' THEN 1 ELSE 0 END AS INTEGER) AS is_done,
        CAST(CASE WHEN d.order_id IN (SELECT order_id FROM exp_done) THEN 1 ELSE 0 END
            AS INTEGER) AS label_experienced,
        coalesce(g.threshold, {global_threshold_sql}) AS rate_threshold
    FROM dataset AS d
    LEFT JOIN rule_threshold_group AS g ON {group_join}
)
SELECT
    *,
    CAST(
        CASE WHEN rate_expected_per_hour IS NOT NULL
                  AND rate_threshold IS NOT NULL
                  AND rate_expected_per_hour >= rate_threshold
             THEN 1 ELSE 0 END AS INTEGER
    ) AS label_rule
FROM scored
"""
    )

    if cutoff is not None:
        stats_row = con.execute(
            f"""
SELECT
    count(*) AS rows,
    count(*) FILTER (WHERE label_experienced = 1) AS positive_experienced,
    count(*) FILTER (WHERE label_rule = 1) AS positive_rule,
    count(*) FILTER (WHERE {TRAIN_FILTER}) AS trainable_rows,
    count(*) FILTER (WHERE {TRAIN_FILTER} AND label_experienced = 1) AS trainable_positive,
    count(*) FILTER (WHERE order_date >= DATE '{cutoff.isoformat()}') AS holdout_rows,
    count(*) FILTER (WHERE order_date >= DATE '{cutoff.isoformat()}' AND label_experienced = 1)
        AS holdout_positive
FROM dataset_labeled
"""
        ).fetchone()
    else:
        stats_row = con.execute(
            "SELECT count(*) AS rows, "
            "count(*) FILTER (WHERE label_experienced = 1), "
            "count(*) FILTER (WHERE label_rule = 1), "
            "0, 0, 0, 0 FROM dataset_labeled"
        ).fetchone()

    stat_keys = [
        "rows",
        "positive_experienced",
        "positive_rule",
        "trainable_rows",
        "trainable_positive",
        "holdout_rows",
        "holdout_positive",
    ]

    return {
        "experienced": experienced,
        "rule": rule_params,
        "test_from": None if cutoff is None else cutoff.isoformat(),
        "data_from": None if first_date is None else first_date.isoformat(),
        "stats": {key: int(value or 0) for key, value in zip(stat_keys, stats_row)},
    }
