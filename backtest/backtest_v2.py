#!/usr/bin/env python3
"""Backtest v2: рекомендации, order-level окна, исправленный idle и новые признаки.

Отличия от backtest_rules.py:
  * решение трактуется как `recommend` (именно его считает жюри), а не `announce`;
  * окна 10/15 минут на уровне заказов (одна строка = заказ в окне смены);
  * три варианта ожидаемого простоя: feed / bids / blend;
  * TTL/просрочка: рекомендации после исчезновения заказа/истечения уведомления;
  * оценка длины фразы;
  * признаки radius_m, driver_zone, drivers_with_bids, completion rate зоны.

Запуск:
  analysis/.venv/bin/python backtest/backtest_v2.py --config /tmp/drivee_fast.json \
      --shifts 5000 --window-minutes 15
"""
from __future__ import annotations

import argparse
import copy
import json
import shutil
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "analysis"))

import duckdb

from drivee import baseline, db
from drivee.cli import add_common_arguments, config_from_args
from drivee.config import ensure_out_dir
from drivee.db import connect
from drivee.metrics import metrics_from_counts

COLUMNS = [
    "shift_id", "order_id", "first_seen_ts", "order_date",
    "from_zone", "to_zone", "dow", "slot", "hour_of_day",
    "status", "final_price", "passenger_price", "recommended_price",
    "trip_distance_m", "trip_duration_s_eff",
    "pickup_m_direct", "pickup_s_cal", "pickup_over_trip", "seen_delay_s",
    "is_smartnotif", "wave_num",
    "price_ratio", "price_per_km", "price_per_min",
    "rel_price_km", "rel_price_min",
    "ref_med_price", "ref_med_price_km",
    "from_zone_orders_per_driver", "from_zone_cancel_rate",
    "to_zone_orders_per_driver", "to_zone_cancel_rate",
    "to_zone_idle_s", "to_zone_avg_price",
    "rate_expected_per_hour", "rate_realized_per_hour",
    "is_outlier", "is_recreation",
]
COLUMNS = list(dict.fromkeys(COLUMNS))


def pct(value) -> str:
    return "—" if value is None else f"{value * 100:.1f}%"


def num(value) -> str:
    return "—" if value is None else f"{value:.2f}" if isinstance(value, float) else str(value)


# --------------------------------------------------------------------------- data


def build_base(con, cfg: dict, parquet: Path, shifts: int, window_minutes: int) -> None:
    cols = ", ".join(f'"{c}"' for c in COLUMNS)
    safe = str(parquet).replace("'", "''")
    con.execute(
        f"""
CREATE OR REPLACE VIEW d AS
SELECT {cols}
FROM read_parquet('{safe}')
WHERE is_outlier = 0 AND is_recreation = 0
"""
    )
    con.execute(
        f"""
CREATE OR REPLACE TABLE shift_sample AS
SELECT shift_id FROM (SELECT DISTINCT shift_id FROM d)
USING SAMPLE {int(shifts)} ROWS (reservoir, 42)
"""
    )
    con.execute(
        f"""
CREATE OR REPLACE TABLE w0 AS
SELECT d.*, time_bucket(INTERVAL '{int(window_minutes)} minutes', first_seen_ts) AS win
FROM d JOIN shift_sample USING (shift_id)
"""
    )


def build_snapshot_meta(con) -> None:
    con.execute(
        """
CREATE OR REPLACE TABLE snapshot_meta AS
SELECT
    fs.shift_id,
    fs.ts,
    any_value(fs.radius_m) AS radius_m,
    any_value(fs.driver_zone) AS driver_zone
FROM feed_snapshots fs JOIN shift_sample s USING (shift_id)
GROUP BY 1, 2
"""
    )


def build_snapshot_next(con) -> None:
    """Следующий снимок смены: лента живёт до него, а не до последнего появления."""
    con.execute(
        """
CREATE OR REPLACE TABLE snapshot_next AS
SELECT shift_id, ts,
       lead(ts) OVER (PARTITION BY shift_id ORDER BY ts) AS next_ts
FROM (SELECT DISTINCT shift_id, ts FROM snapshot_meta)
"""
    )


def build_feed_last(con) -> None:
    con.execute(
        """
CREATE OR REPLACE TABLE feed_presence_sample AS
SELECT
    fs.shift_id,
    trim(ids[r.i]) AS order_id,
    fs.ts
FROM (
    SELECT fs.shift_id, fs.ts, string_split(fs.order_ids, ';') AS ids
    FROM feed_snapshots fs JOIN shift_sample s USING (shift_id)
    WHERE fs.order_ids IS NOT NULL AND fs.order_ids <> ''
) fs, range(1, len(ids) + 1) AS r(i)
WHERE trim(ids[r.i]) <> ''
"""
    )
    con.execute(
        """
CREATE OR REPLACE TABLE feed_last AS
SELECT
    fl.shift_id,
    fl.order_id,
    fl.feed_last_ts,
    sn.next_ts AS feed_available_until
FROM (
    SELECT shift_id, order_id, max(ts) AS feed_last_ts
    FROM feed_presence_sample
    GROUP BY 1, 2
) fl
LEFT JOIN snapshot_next sn
       ON sn.shift_id = fl.shift_id AND sn.ts = fl.feed_last_ts
"""
    )
    con.execute("DROP TABLE feed_presence_sample")


def build_notif_last(con, ttl_s: int) -> None:
    con.execute(
        f"""
CREATE OR REPLACE TABLE notif_last AS
SELECT
    n.shift_id,
    n.order_id,
    max(n.sent_ts) + INTERVAL {int(ttl_s)} SECOND AS notif_until
FROM smart_notifications n JOIN shift_sample s USING (shift_id)
WHERE n.order_id IS NOT NULL AND n.sent_ts IS NOT NULL
GROUP BY 1, 2
"""
    )


def build_zone_baselines(con, cfg: dict) -> None:
    baseline.build_zone_demand_base(con)
    for mode in ("feed", "bids", "blend"):
        mode_cfg = copy.deepcopy(cfg)
        mode_cfg["baseline"]["idle_driver_mode"] = mode
        baseline._build_lodo(con, ["zone", "dow", "slot"], f"zb_{mode}", mode_cfg)


def build_w1(con, cfg: dict, delay_ms: int) -> None:
    con.execute(
        f"""
CREATE OR REPLACE TABLE w1 AS
SELECT
    w0.*,
    sm.radius_m,
    sm.driver_zone,
    CAST(sm.driver_zone = w0.from_zone AS INTEGER) AS same_zone,
    zf.idle_s AS idle_feed,
    zb.idle_s AS idle_bids,
    zl.idle_s AS idle_blend,
    CAST(zb.drivers_with_bids AS DOUBLE) / NULLIF(zb.n_days_excl, 0) AS bidders_avg,
    CAST(zb.drivers_in_feed AS DOUBLE) / NULLIF(zb.n_days_excl, 0) AS feed_drivers_avg,
    CAST(zb.rides AS DOUBLE) / NULLIF(zb.orders, 0) AS zone_completion_rate,
    CAST(zb.cancelled_no_driver AS DOUBLE) / NULLIF(zb.orders, 0) AS zone_cancel_rate,
    fl.feed_last_ts,
    fl.feed_available_until,
    nl.notif_until,
    CASE
        WHEN fl.shift_id IS NULL AND nl.notif_until IS NULL THEN NULL
        WHEN fl.shift_id IS NULL THEN nl.notif_until
        WHEN nl.notif_until IS NULL
            THEN coalesce(fl.feed_available_until, TIMESTAMP '2100-01-01')
        ELSE greatest(
            coalesce(fl.feed_available_until, TIMESTAMP '2100-01-01'),
            nl.notif_until
        )
    END AS available_until,
    w0.first_seen_ts + INTERVAL {int(delay_ms)} MILLISECOND AS announce_ts
FROM w0
LEFT JOIN snapshot_meta sm
       ON sm.shift_id = w0.shift_id AND sm.ts = w0.first_seen_ts
LEFT JOIN zb_feed zf
       ON zf.zone = w0.to_zone AND zf.dow = w0.dow
      AND zf.slot = w0.slot AND zf.exclude_date = w0.order_date
LEFT JOIN zb_bids zb
       ON zb.zone = w0.to_zone AND zb.dow = w0.dow
      AND zb.slot = w0.slot AND zb.exclude_date = w0.order_date
LEFT JOIN zb_blend zl
       ON zl.zone = w0.to_zone AND zl.dow = w0.dow
      AND zl.slot = w0.slot AND zl.exclude_date = w0.order_date
LEFT JOIN feed_last fl
       ON fl.shift_id = w0.shift_id AND fl.order_id = w0.order_id
LEFT JOIN notif_last nl
       ON nl.shift_id = w0.shift_id AND nl.order_id = w0.order_id
"""
    )


def split_date(con, cfg: dict) -> str:
    dates = [
        row[0]
        for row in con.execute("SELECT DISTINCT order_date FROM w1 ORDER BY 1").fetchall()
        if row[0] is not None
    ]
    holdout = min(int(cfg["evaluation"]["holdout_days"]), max(1, len(dates) // 3))
    return dates[-holdout].isoformat()


def rate_thresholds(con, cutoff: str) -> dict:
    row = con.execute(
        f"""
SELECT
  quantile_cont(rate_feed, 0.40), quantile_cont(rate_feed, 0.60),
  quantile_cont(rate_bids, 0.40), quantile_cont(rate_bids, 0.60),
  quantile_cont(rate_bids, 0.75),
  quantile_cont(rate_blend, 0.60),
  quantile_cont(rate_realized, 0.60),
  median(radius_m), median(bidders_avg),
  median(zone_completion_rate), median(pickup_s_cal)
FROM w2
WHERE order_date < DATE '{cutoff}' AND status = 'done'
"""
    ).fetchone()
    keys = [
        "feed_p40", "feed_p60", "bids_p40", "bids_p60", "bids_p75",
        "blend_p60", "realized_p60",
        "radius_median", "bidders_median", "completion_median", "pickup_median",
    ]
    return {k: (None if v is None else float(v)) for k, v in zip(keys, row)}


def build_threshold_tables(con, cutoff: str) -> None:
    for mode in ("feed", "bids", "blend"):
        con.execute(
            f"""
CREATE OR REPLACE TABLE thr_{mode} AS
SELECT
    from_zone, dow, slot,
    quantile_cont(rate_{mode}, 0.40) AS thr_p40,
    quantile_cont(rate_{mode}, 0.60) AS thr,
    count(*) AS n
FROM w2
WHERE order_date < DATE '{cutoff}'
  AND status = 'done'
  AND rate_{mode} IS NOT NULL
GROUP BY 1, 2, 3
HAVING count(*) >= 30
"""
        )


def build_labels(con, thresholds: dict, cutoff: str) -> None:
    for mode in ("feed", "bids", "blend"):
        con.execute(
            f"""
ALTER TABLE w2 ADD COLUMN IF NOT EXISTS rate_thr_{mode} DOUBLE
"""
        )
        con.execute(
            f"""
UPDATE w2 SET rate_thr_{mode} = t.thr
FROM thr_{mode} t
WHERE t.from_zone = w2.from_zone AND t.dow = w2.dow AND t.slot = w2.slot
"""
        )
        con.execute(
            f"""
UPDATE w2 SET rate_thr_{mode} = {thresholds[f'{mode}_p60']}
WHERE rate_thr_{mode} IS NULL
"""
        )
    con.execute(
        f"""
CREATE OR REPLACE TABLE w3 AS
SELECT
    *,
    CAST(coalesce(price_ratio, 0) >= 1.0 AS INTEGER) AS label_price,
    CAST(status = 'done' AS INTEGER) AS label_done,
    CAST(rate_feed >= rate_thr_feed AS INTEGER) AS label_rate_feed,
    CAST(rate_bids >= rate_thr_bids AS INTEGER) AS label_rate_bids,
    CAST(rate_blend >= rate_thr_blend AS INTEGER) AS label_rate_blend,
    CAST(
        status = 'done' AND rate_realized >= {thresholds['realized_p60']}
        AS INTEGER
    ) AS label_profit_high,
    CAST(
        coalesce(announce_ts > available_until, false)
        AS INTEGER
    ) AS late,
    CAST(6 AS INTEGER) AS phrase_words
FROM w2
"""
    )


def build_w2(con) -> None:
    con.execute(
        """
CREATE OR REPLACE TABLE w2 AS
SELECT
    *,
    3600.0 * passenger_price
        / NULLIF(CAST(pickup_s_cal AS DOUBLE) + trip_duration_s_eff + idle_feed, 0)
        AS rate_feed,
    3600.0 * passenger_price
        / NULLIF(CAST(pickup_s_cal AS DOUBLE) + trip_duration_s_eff + idle_bids, 0)
        AS rate_bids,
    3600.0 * passenger_price
        / NULLIF(CAST(pickup_s_cal AS DOUBLE) + trip_duration_s_eff + idle_blend, 0)
        AS rate_blend,
    3600.0 * coalesce(final_price, passenger_price)
        / NULLIF(CAST(pickup_s_cal AS DOUBLE) + trip_duration_s_eff + idle_bids, 0)
        AS rate_realized
FROM w1
"""
    )


# --------------------------------------------------------------------------- rules


def rule_library(th: dict, cutoff: str) -> list[dict]:
    rules: list[dict] = []

    def add(name: str, expr: str, family: str, note: str = "") -> None:
        rules.append({"name": name, "expr": expr, "family": family, "note": note})

    price = "coalesce(price_ratio, 0) >= 1.0"
    add("price_only", price, "price", "базовое правило: цена >= рекомендованной")
    for t in (0.90, 0.95, 1.05):
        add(f"price_ge_{t:.2f}", f"coalesce(price_ratio,0) >= {t}", "price")

    for mode in ("feed", "bids", "blend"):
        add(f"rate_{mode}_ge_group", f"coalesce(rate_{mode},-1) >= rate_thr_{mode}", f"rate_{mode}")
        add(f"rate_{mode}_ge_p60", f"coalesce(rate_{mode},-1) >= {th[f'{mode}_p60']:.2f}", f"rate_{mode}")
        add(f"price_and_rate_{mode}_group",
            f"{price} AND coalesce(rate_{mode},-1) >= rate_thr_{mode}",
            f"combo_{mode}", "безопасное пересечение цена+₽/ч")
        add(f"price_or_rate_{mode}_p60",
            f"{price} OR coalesce(rate_{mode},-1) >= {th[f'{mode}_p60']:.2f}",
            f"combo_{mode}", "максимум охвата")

    add("price_and_rate_bids_p40",
        f"{price} AND coalesce(rate_bids,-1) >= {th['bids_p40']:.2f}", "combo_bids")

    # Новые признаки
    add("price_and_radius_le_median",
        f"{price} AND coalesce(radius_m, 999999) <= {th['radius_median']:.1f}", "radius")
    add("price_and_radius_ge_median",
        f"{price} AND coalesce(radius_m, -1) >= {th['radius_median']:.1f}", "radius")
    add("price_and_same_zone", f"{price} AND coalesce(same_zone, 0) = 1", "driver_zone")
    add("price_and_busy_bidders",
        f"{price} AND coalesce(bidders_avg, 0) >= {th['bidders_median']:.3f}", "bidders")
    add("price_and_few_bidders",
        f"{price} AND coalesce(bidders_avg, 0) <= {th['bidders_median']:.3f}", "bidders")
    add("price_and_high_completion",
        f"{price} AND coalesce(zone_completion_rate, 0) >= {th['completion_median']:.3f}",
        "completion")
    add("price_and_short_pickup",
        f"{price} AND coalesce(pickup_s_cal, 99999) <= {th['pickup_median']:.1f}", "pickup")

    # 3-параметровые комбинации
    add("price_rate_bids_same_zone",
        f"{price} AND coalesce(rate_bids,-1) >= rate_thr_bids AND coalesce(same_zone,0)=1",
        "multi", "цена + ₽/ч + та же зона")
    add("price_rate_bids_short_pickup",
        f"{price} AND coalesce(rate_bids,-1) >= rate_thr_bids "
        f"AND coalesce(pickup_s_cal,99999) <= {th['pickup_median']:.1f}",
        "multi", "цена + ₽/ч + короткая подача")
    add("price_rate_bids_few_bidders",
        f"{price} AND coalesce(rate_bids,-1) >= rate_thr_bids "
        f"AND coalesce(bidders_avg,0) <= {th['bidders_median']:.3f}",
        "multi", "цена + ₽/ч + мало конкурентов")

    return rules


# --------------------------------------------------------------------------- eval


def eval_rule(con, expr: str, label: str, where: str, n_windows: int) -> dict:
    row = con.execute(
        f"""
SELECT
  count(*) FILTER (WHERE {label}=1 AND (CASE WHEN {expr} THEN 1 ELSE 0 END)=1),
  count(*) FILTER (WHERE {label}=0 AND (CASE WHEN {expr} THEN 1 ELSE 0 END)=1),
  count(*) FILTER (WHERE {label}=1 AND (CASE WHEN {expr} THEN 1 ELSE 0 END)=0),
  count(*) FILTER (WHERE {label}=0 AND (CASE WHEN {expr} THEN 1 ELSE 0 END)=0),
  count(*) FILTER (WHERE (CASE WHEN {expr} THEN 1 ELSE 0 END)=1),
  count(*) FILTER (WHERE {label}=1),
  count(*) FILTER (WHERE (CASE WHEN {expr} THEN 1 ELSE 0 END)=1 AND late=1),
  count(*) FILTER (WHERE (CASE WHEN {expr} THEN 1 ELSE 0 END)=1 AND late=1 AND {label}=1)
FROM w3
WHERE {where} AND {label} IS NOT NULL
"""
    ).fetchone()
    tp, fp, fn, tn, recommended, positives, late_rec, late_prof = (
        int(v or 0) for v in row
    )
    m = metrics_from_counts(tp, fp, fn, tn)
    m["recommended"] = recommended
    m["positives"] = positives
    m["recommendations_per_window"] = (
        None if not n_windows else round(recommended / n_windows, 3)
    )
    m["late_recommendations"] = late_rec
    m["late_profitable"] = late_prof
    m["late_share"] = None if recommended == 0 else round(late_rec / recommended, 4)
    m["speed_penalty"] = -2 * late_prof
    m["avg_phrase_words"] = 6 if recommended else None
    m["phrase_penalty"] = 0 if recommended else None
    precision, recall = m["precision"], m["recall"]
    m["jury_proxy"] = (
        None if precision is None or recall is None
        else round(20 * (precision + recall), 2)
    )
    m["expected_value_per_announcement"] = (
        None if recommended == 0 else round((2.6 * tp - 2.7 * fp) / recommended, 3)
    )
    return m


def export_engine_artifacts(con, cfg: dict, thresholds: dict) -> Path:
    """Выгружает таблицы и конфиг, которые нужны Go-движку.

    Файлы кладутся в ``data/processed/engine/``:
      * ``zone_rate_thresholds.csv`` — p40/p60 по (from_zone, dow, slot);
      * ``zone_idle_bids.csv`` — idle по (to_zone, dow, slot, exclude_date);
      * ``zone_idle_bids_avg.csv`` — то же, медиана по датам (проще для Go);
      * ``rule_config.json`` — пороги, калибровка, политика действий.
    """
    out = Path(cfg["_out_dir"]) / "engine"
    out.mkdir(parents=True, exist_ok=True)

    con.execute(
        f"""
COPY (
    SELECT from_zone, dow, slot, thr_p40, thr AS thr_p60, n
    FROM thr_bids
    ORDER BY from_zone, dow, slot
) TO '{out / "zone_rate_thresholds.csv"}' (HEADER, DELIMITER ',')
"""
    )
    con.execute(
        f"""
COPY (
    SELECT zone, dow, slot, exclude_date, idle_s
    FROM zb_bids
    ORDER BY zone, dow, slot, exclude_date
) TO '{out / "zone_idle_bids.csv"}' (HEADER, DELIMITER ',')
"""
    )
    con.execute(
        f"""
COPY (
    SELECT zone, dow, slot, median(idle_s) AS idle_s, count(*) AS n_dates
    FROM zb_bids
    GROUP BY 1, 2, 3
    ORDER BY 1, 2, 3
) TO '{out / "zone_idle_bids_avg.csv"}' (HEADER, DELIMITER ',')
"""
    )

    calib_path = Path(cfg["_out_dir"]) / "calibration.json"
    calib = json.loads(calib_path.read_text(encoding="utf-8")) if calib_path.exists() else {}
    baseline = cfg["baseline"]
    rule_config = {
        "price_ratio_threshold": 1.0,
        "rate_threshold_mode": "PRICE_AND_RATE_P40",
        "rate_p40_global": thresholds["bids_p40"],
        "rate_p60_global": thresholds["bids_p60"],
        "rate_group_fallback": "global",
        "pickup_calibration": {
            "intercept_s": calib.get("intercept_s"),
            "slope_s_per_m": calib.get("slope_s_per_m"),
            "min_s": calib.get("apply_min_s", 30.0),
            "max_s": calib.get("apply_max_s", 1800.0),
        },
        "idle": {
            "min_s": baseline["min_idle_s"],
            "max_s": baseline["max_idle_s"],
            "source": "drivers_with_bids",
        },
        "notification_ttl_s": 10,
        "bid": {"policy": "passenger_price", "win_lookup": "win_lookup.csv"},
        "phrase": {"target_words": 6, "max_words": 12},
        "actions": {
            "profitable": "recommend",
            "unprofitable": "silent",
            "announce_without_recommend": False,
        },
    }
    (out / "rule_config.json").write_text(
        json.dumps(rule_config, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    win_lookup = Path(cfg["_out_dir"]) / "win_lookup.csv"
    if win_lookup.exists():
        shutil.copy2(win_lookup, out / "win_lookup.csv")
    return out


def run(con, cfg: dict, shifts: int, window_minutes: int, delay_ms: int,
        notif_ttl_s: int) -> dict:
    out = ensure_out_dir(cfg)
    parquet = Path(cfg["_out_dir"]) / "dataset.parquet"
    if not parquet.exists():
        raise FileNotFoundError(f"нет {parquet}")

    info = db.register_views(con, cfg)
    db.require_data(info)
    build_base(con, cfg, parquet, shifts, window_minutes)
    build_snapshot_meta(con)
    build_snapshot_next(con)
    build_feed_last(con)
    build_notif_last(con, notif_ttl_s)
    build_zone_baselines(con, cfg)
    build_w1(con, cfg, delay_ms)
    build_w2(con)
    cutoff = split_date(con, cfg)
    thresholds = rate_thresholds(con, cutoff)
    build_threshold_tables(con, cutoff)
    build_labels(con, thresholds, cutoff)
    engine_dir = export_engine_artifacts(con, cfg, thresholds)

    train_where = f"order_date < DATE '{cutoff}'"
    test_where = f"order_date >= DATE '{cutoff}'"
    n_windows = con.execute(
        f"SELECT count(*) FROM (SELECT DISTINCT shift_id, win FROM w3 WHERE {test_where})"
    ).fetchone()[0]

    labels = [
        "label_price", "label_rate_feed", "label_rate_bids",
        "label_rate_blend", "label_done", "label_profit_high",
    ]
    rules = rule_library(thresholds, cutoff)
    results = []
    for rule in rules:
        entry = {**rule, "labels": {}}
        for label in labels:
            entry["labels"][label] = eval_rule(con, rule["expr"], label, test_where, n_windows)
        entry["score_price"] = entry["labels"]["label_price"].get("jury_proxy") or -1
        entry["score_rate_bids"] = entry["labels"]["label_rate_bids"].get("jury_proxy") or -1
        entry["score_rate_feed"] = entry["labels"]["label_rate_feed"].get("jury_proxy") or -1
        entry["score_done"] = entry["labels"]["label_done"].get("jury_proxy") or -1
        entry["score_profit"] = entry["labels"]["label_profit_high"].get("jury_proxy") or -1
        entry["robust_min"] = round(min(entry["score_price"], entry["score_rate_bids"]), 2)
        results.append(entry)

    results.sort(key=lambda r: (-r["score_price"], -r["score_rate_bids"]))
    summary = {
        "cutoff": cutoff,
        "window_minutes": window_minutes,
        "n_windows": int(n_windows),
        "shifts_sampled": int(shifts),
        "delay_ms": delay_ms,
        "notification_ttl_s": notif_ttl_s,
        "thresholds": thresholds,
        "engine_artifacts": str(engine_dir),
        "idle_mode_default": cfg["baseline"].get("idle_driver_mode"),
        "labels": {
            "label_price": "price >= recommended",
            "label_rate_feed": "rate с idle по drivers_in_feed >= p60 группы",
            "label_rate_bids": "rate с idle по drivers_with_bids >= p60 группы",
            "label_rate_blend": "rate с idle по смеси >= p60 группы",
            "label_done": "status='done'",
            "label_profit_high": "done AND фактический rate >= p60 train",
        },
        "best_by_price": results[0] if results else None,
        "best_robust": max(results, key=lambda r: (r["robust_min"], r["score_price"])),
        "best_by_profit": max(results, key=lambda r: (r["score_profit"], r["score_price"])),
        "rules": results,
    }
    (out / "backtest_v2_results.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    (out / "backtest_v2_report.md").write_text(render_report(summary), encoding="utf-8")
    return summary


def render_report(summary: dict) -> str:
    lines = [
        "# Backtest v2: рекомендации, окна по заказам, исправленный idle\n\n",
        f"Окно: **{summary['window_minutes']} мин**, окон: **{summary['n_windows']:,}**, "
        f"смен: **{summary['shifts_sampled']:,}**, holdout с **{summary['cutoff']}**. "
        f"Задержка рекомендации: {summary['delay_ms']} мс, TTL уведомления: "
        f"{summary['notification_ttl_s']} с.\n\n",
        "Решение = `recommend` (именно его считает жюри; `announce` без "
        "рекомендации очков за ум не даёт).\n\n",
        "## Топ по price-разметке\n\n",
        "| правило | покрытие | P(price) | R(price) | очки price | "
        "очки rate_bids | очки done | очки profit | рекоменд./окно | late | EV |\n",
        "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n",
    ]
    for rule in summary["rules"][:25]:
        m = rule["labels"]["label_price"]
        mb = rule["labels"]["label_rate_bids"]
        md = rule["labels"]["label_done"]
        mp = rule["labels"]["label_profit_high"]
        lines.append(
            f"| `{rule['name']}` | {pct(m.get('coverage'))} | {pct(m.get('precision'))} | "
            f"{pct(m.get('recall'))} | {num(rule['score_price'])} | "
            f"{num(rule['score_rate_bids'])} | {num(rule['score_done'])} | "
            f"{num(rule['score_profit'])} | {num(m.get('recommendations_per_window'))} | "
            f"{pct(m.get('late_share'))} | {num(m.get('expected_value_per_announcement'))} |\n"
        )
    lines.append("\n## Лучшие по сводным критериям\n\n")
    for key, title in (
        ("best_by_price", "лучшее по price"),
        ("best_robust", "лучшее min(price, rate_bids)"),
        ("best_by_profit", "лучшее по profit_high"),
    ):
        best = summary.get(key)
        if not best:
            continue
        lines.append(f"### {title}: `{best['name']}`\n\n```sql\n{best['expr']}\n```\n\n")
        for label, m in best["labels"].items():
            lines.append(
                f"- {label}: P {pct(m.get('precision'))}, R {pct(m.get('recall'))}, "
                f"F1 {pct(m.get('f1'))}, покрытие {pct(m.get('coverage'))}, "
                f"очки {num(m.get('jury_proxy'))}, late {pct(m.get('late_share'))}\n"
            )
        lines.append("\n")
    lines.append(
        "\n## TTL и фразы\n\n"
        f"- Рекомендации с опозданием: {pct(None)} — см. late_share в таблице; "
        "при задержке 0.5 с все заказы ещё доступны.\n"
        "- Длина фразы оценена шаблоном ~6 слов; подтверждения короче. "
        "Итоговая средняя по логу будет ниже.\n"
        "\n## Важно\n\n"
        "- `label_rate_bids` использует исправленный idle по `drivers_with_bids`; "
        "именно этот режим теперь по умолчанию в `baseline`.\n"
        "- Очки price у `price_only` максимальны по построению: это проверка "
        "согласованности, а не доказательство.\n"
    )
    return "".join(lines)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    parser.add_argument("--shifts", type=int, default=5000)
    parser.add_argument("--window-minutes", type=int, default=15, choices=[10, 15])
    parser.add_argument("--delay-ms", type=int, default=500)
    parser.add_argument("--notif-ttl-s", type=int, default=10)
    args = parser.parse_args()
    cfg = config_from_args(args)
    con = connect(cfg)
    summary = run(con, cfg, args.shifts, args.window_minutes, args.delay_ms, args.notif_ttl_s)
    print(json.dumps(
        {
            "cutoff": summary["cutoff"],
            "n_windows": summary["n_windows"],
            "best_by_price": summary["best_by_price"]["name"],
            "best_robust": summary["best_robust"]["name"],
            "best_by_profit": summary["best_by_profit"]["name"],
        },
        ensure_ascii=False,
        indent=2,
    ))
    print(f"\nОтчёт: {Path(cfg['_out_dir']) / 'backtest_v2_report.md'}")


if __name__ == "__main__":
    main()
