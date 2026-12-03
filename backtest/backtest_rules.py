#!/usr/bin/env python3
"""Backtest правил «выгодный заказ» на исторических 15-минутных окнах.

Что делает:
1. Берёт `data/processed/dataset.parquet` (экспозиции водитель × заказ).
2. Сэмплирует смены, чтобы окна были целыми, и режет их на 15-минутные окна
   по `first_seen_ts`.
3. Считает несколько определений «выгодного»:
   - `price`: passenger_price >= recommended_price;
   - `rate`: rate >= порога 60-го квантиля по (from_zone, dow, slot);
   - `rate_global`: rate >= глобального 60-го квантиля;
   - `done`: заказ фактически выполнен.
4. Прогоняет библиотеку правил и считает precision/recall/F1/покрытие,
   прокси очков жюри 20*(precision+recall), ожидаемую ценность объявления
   по PLAN.md 2.5 (+2.6 за верное, -2.7 за ложное) и число объявлений
   на окно.
5. Пишет `data/processed/backtest_report.md` и `backtest_results.json`.

Пороги подбираются ТОЛЬКО на train-днях; holdout — последние
`evaluation.holdout_days` дней.

Запуск:
  analysis/.venv/bin/python backtest/backtest_rules.py --config /tmp/drivee_fast.json \
      --shifts 6000
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "analysis"))

import duckdb

from drivee.cli import add_common_arguments, config_from_args
from drivee.config import ensure_out_dir
from drivee.db import connect
from drivee.metrics import metrics_from_counts

# Только нужные колонки: parquet читается вдвое быстрее
COLUMNS = [
    "shift_id", "order_id", "first_seen_ts", "order_date",
    "from_zone", "to_zone", "dow", "slot", "hour_of_day",
    "status", "passenger_price", "recommended_price",
    "trip_distance_m", "trip_distance_m", "trip_duration_s_eff",
    "pickup_m_direct", "pickup_over_trip", "seen_delay_s",
    "price_ratio", "price_per_km", "price_per_min",
    "rel_price_km", "rel_price_min",
    "ref_med_price", "ref_med_price_km",
    "from_zone_orders_per_driver", "from_zone_cancel_rate",
    "to_zone_orders_per_driver", "to_zone_cancel_rate",
    "to_zone_idle_s", "to_zone_avg_price",
    "rate_expected_per_hour", "rate_realized_per_hour",
    "is_smartnotif", "wave_num",
]
# убираем случайный дубль, если появился при правках
COLUMNS = list(dict.fromkeys(COLUMNS))

RULE_SEPARATOR = "\n"


def _num(value) -> str:
    return f"{value:.4f}" if isinstance(value, float) else str(value)


def build_windows(con, cfg: dict, parquet: Path, shifts: int) -> str:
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
    # Сэмплируем смены целиком, чтобы окна не распадались
    con.execute(
        f"""
CREATE OR REPLACE TABLE shift_sample AS
SELECT shift_id FROM (
    SELECT DISTINCT shift_id FROM d
) USING SAMPLE {int(shifts)} ROWS (reservoir, 42)
"""
    )
    con.execute(
        """
CREATE OR REPLACE TABLE w0 AS
SELECT d.*, time_bucket(INTERVAL '15 minutes', first_seen_ts) AS win
FROM d JOIN shift_sample USING (shift_id)
"""
    )
    return "w0"


def split_dates(con, cfg: dict) -> str:
    dates = [
        row[0]
        for row in con.execute("SELECT DISTINCT order_date FROM w0 ORDER BY 1").fetchall()
        if row[0] is not None
    ]
    if not dates:
        raise RuntimeError("в выборке нет дат")
    holdout = min(int(cfg["evaluation"]["holdout_days"]), max(1, len(dates) // 3))
    cutoff = dates[-holdout]
    return cutoff.isoformat()


def build_thresholds(con, cutoff: str) -> dict:
    row = con.execute(
        f"""
SELECT
  quantile_cont(rate_expected_per_hour, 0.40),
  quantile_cont(rate_expected_per_hour, 0.50),
  quantile_cont(rate_expected_per_hour, 0.60),
  quantile_cont(rate_expected_per_hour, 0.70),
  quantile_cont(rate_expected_per_hour, 0.75),
  quantile_cont(rate_expected_per_hour, 0.80),
  median(from_zone_orders_per_driver),
  median(to_zone_orders_per_driver),
  median(trip_distance_m),
  median(pickup_m_direct)
FROM w0
WHERE order_date < DATE '{cutoff}'
  AND status = 'done'
  AND rate_expected_per_hour IS NOT NULL
"""
    ).fetchone()
    keys = ["p40", "p50", "p60", "p70", "p75", "p80",
            "from_opd_med", "to_opd_med", "dist_med", "pickup_med"]
    thresholds = {k: (None if v is None else float(v)) for k, v in zip(keys, row)}
    if thresholds["p60"] is None:
        raise RuntimeError("не удалось посчитать порог rate на train")

    con.execute(
        f"""
CREATE OR REPLACE TABLE rate_group AS
SELECT
    from_zone, dow, slot,
    quantile_cont(rate_expected_per_hour, 0.60) AS thr,
    count(*) AS n
FROM w0
WHERE order_date < DATE '{cutoff}'
  AND status = 'done'
  AND rate_expected_per_hour IS NOT NULL
GROUP BY 1, 2, 3
HAVING count(*) >= 30
"""
    )
    con.execute(
        f"""
CREATE OR REPLACE TABLE w AS
SELECT w0.*, coalesce(g.thr, {thresholds['p60']}) AS rate_thr
FROM w0 LEFT JOIN rate_group g USING (from_zone, dow, slot)
"""
    )
    return thresholds


def build_labels(con, thresholds: dict) -> None:
    p60 = thresholds["p60"]
    con.execute(
        f"""
CREATE OR REPLACE TABLE wl AS
SELECT *,
    CAST(coalesce(price_ratio, 0) >= 1.0 AS INTEGER) AS label_price,
    CAST(rate_expected_per_hour >= rate_thr AS INTEGER) AS label_rate,
    CAST(rate_expected_per_hour >= {p60} AS INTEGER) AS label_rate_global,
    CAST(status = 'done' AS INTEGER) AS label_done
FROM w
"""
    )


def rule_library(thresholds: dict) -> list[dict]:
    rules: list[dict] = []

    def add(name: str, expr: str, family: str) -> None:
        rules.append({"name": name, "expr": expr, "family": family})

    for t in (0.90, 0.95, 1.00, 1.05, 1.10):
        add(f"price_ratio_ge_{t:.2f}", f"coalesce(price_ratio, 0) >= {t}", "price")
    for q in ("p40", "p50", "p60", "p70", "p80"):
        value = thresholds.get(q)
        if value is not None:
            add(f"rate_ge_{q}", f"coalesce(rate_expected_per_hour, -1) >= {value:.2f}", "rate")
    add("rate_ge_group", "coalesce(rate_expected_per_hour, -1) >= rate_thr", "rate")

    for t in (1.00, 1.10, 1.20):
        add(f"rel_price_km_ge_{t:.2f}", f"coalesce(rel_price_km, 0) >= {t}", "relative")
    for t in (1.00, 1.10):
        add(f"rel_price_min_ge_{t:.2f}", f"coalesce(rel_price_min, 0) >= {t}", "relative")

    base = "coalesce(price_ratio, 0) >= 1.0"
    add("price_and_rate_p40", f"{base} AND coalesce(rate_expected_per_hour,-1) >= {thresholds['p40']:.2f}", "combo")
    add("price_and_rate_p60", f"{base} AND coalesce(rate_expected_per_hour,-1) >= {thresholds['p60']:.2f}", "combo")
    add("price_and_rate_group", f"{base} AND coalesce(rate_expected_per_hour,-1) >= rate_thr", "combo")
    add("price_or_rate_p60", f"{base} OR coalesce(rate_expected_per_hour,-1) >= {thresholds['p60']:.2f}", "combo")
    add("price_or_rel_km_1.10", f"{base} OR coalesce(rel_price_km,0) >= 1.10", "combo")
    add("price_and_rel_km_1.10", f"{base} AND coalesce(rel_price_km,0) >= 1.10", "combo")
    add("price_and_rel_km_1.00", f"{base} AND coalesce(rel_price_km,0) >= 1.00", "combo")

    for d in (3000, 5000, 8000, 10000, 15000):
        add(f"price_and_dist_le_{d}", f"{base} AND coalesce(trip_distance_m, 0) <= {d}", "geo")
    for p in (2000, 3000, 5000, 8000):
        add(f"price_and_pickup_le_{p}", f"{base} AND coalesce(pickup_m_direct, 999999) <= {p}", "geo")
    for r in (0.5, 1.0):
        add(f"price_and_pickup_over_trip_le_{r}", f"{base} AND coalesce(pickup_over_trip, 0) <= {r}", "geo")
    for c in (0.2, 0.3):
        add(f"price_and_to_cancel_le_{c}", f"{base} AND coalesce(to_zone_cancel_rate, 0) <= {c}", "geo")

    add("price_and_area_not_other", f"{base} AND to_zone <> 'other'", "geo")
    add("price_and_busy_from_zone", f"{base} AND coalesce(from_zone_orders_per_driver,0) >= {thresholds['from_opd_med']:.3f}", "demand")
    add("price_and_busy_to_zone", f"{base} AND coalesce(to_zone_orders_per_driver,0) >= {thresholds['to_opd_med']:.3f}", "demand")
    add("price_and_high_value", f"{base} AND ref_med_price IS NOT NULL AND recommended_price >= ref_med_price", "demand")
    add("price_and_premium_price", f"{base} AND ref_med_price IS NOT NULL AND recommended_price >= 1.10 * ref_med_price", "demand")
    add("price_and_daytime", f"{base} AND slot BETWEEN 28 AND 88", "time")
    add("price_and_rush", f"{base} AND (slot BETWEEN 32 AND 44 OR slot BETWEEN 68 AND 84)", "time")
    add("price_and_short_trip", f"{base} AND coalesce(trip_duration_s_eff,0) <= 1800", "geo")
    add("price_and_medium_trip", f"{base} AND coalesce(trip_distance_m,0) BETWEEN 1000 AND 10000", "geo")

    # Гипотеза: внутри price>=1 высокий rate — это «дорогие и долгие» заказы,
    # которые выполняются хуже. Проверяем, не лучше ли исключить верхний квартиль.
    add("price_and_rate_le_p75", f"{base} AND coalesce(rate_expected_per_hour,-1) <= {thresholds['p75']:.2f}", "combo")
    add("price_and_rate_between_p40_p75",
        f"{base} AND coalesce(rate_expected_per_hour,-1) BETWEEN {thresholds['p40']:.2f} AND {thresholds['p75']:.2f}",
        "combo")

    # Многопараметровое правило, найденное логистической регрессией на цели
    # «выполнен и высокий фактический ₽/час»: rate сам по себе уже включает
    # цену, подачу, поездку и простой; добавляется спрос в зоне высадки.
    # Порог 478 ₽/ч — p60 фактического rate на train.
    add("rate_ge_478", "coalesce(rate_expected_per_hour,-1) >= 478.0", "rate")
    add("tree_rate_demand",
        "(coalesce(rate_expected_per_hour,-1) >= 478.0) OR "
        "(coalesce(rate_expected_per_hour,-1) >= 400.0 "
        " AND coalesce(to_zone_orders_per_driver,0) >= 0.9)",
        "combo")
    add("rate_478_and_price_floor_0.9",
        "coalesce(rate_expected_per_hour,-1) >= 478.0 AND coalesce(price_ratio,0) >= 0.9",
        "combo")
    add("rate_478_and_price_floor_1.0",
        "coalesce(rate_expected_per_hour,-1) >= 478.0 AND coalesce(price_ratio,0) >= 1.0",
        "combo")

    return rules


def eval_rule(
    con, expr: str, label: str, where: str
) -> dict:
    row = con.execute(
        f"""
SELECT
  count(*) FILTER (WHERE {label} = 1 AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 1),
  count(*) FILTER (WHERE {label} = 0 AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 1),
  count(*) FILTER (WHERE {label} = 1 AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 0),
  count(*) FILTER (WHERE {label} = 0 AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 0),
  count(*) FILTER (WHERE (CASE WHEN {expr} THEN 1 ELSE 0 END) = 1),
  count(*) FILTER (WHERE {label} = 1)
FROM wl
WHERE {where} AND {label} IS NOT NULL
"""
    ).fetchone()
    tp, fp, fn, tn, announced, positives = (int(v or 0) for v in row)
    metrics = metrics_from_counts(tp, fp, fn, tn)
    precision, recall = metrics["precision"], metrics["recall"]
    metrics["announced"] = announced
    metrics["positives"] = positives
    metrics["jury_proxy"] = (
        None if precision is None or recall is None else round(20 * (precision + recall), 2)
    )
    # PLAN.md 2.5: +2.6 за верный, -2.7 за ложный совет
    metrics["expected_value_per_announcement"] = (
        None if announced == 0 else round((2.6 * tp - 2.7 * fp) / announced, 3)
    )
    return metrics


def run(con, cfg: dict, shifts: int) -> dict:
    out = ensure_out_dir(cfg)
    parquet = Path(cfg["_out_dir"]) / "dataset.parquet"
    if not parquet.exists():
        raise FileNotFoundError(f"нет {parquet}; сначала запустите 02_build_dataset.py")

    build_windows(con, cfg, parquet, shifts)
    cutoff = split_dates(con, cfg)
    thresholds = build_thresholds(con, cutoff)
    build_labels(con, thresholds)

    train_where = f"order_date < DATE '{cutoff}'"
    test_where = f"order_date >= DATE '{cutoff}'"
    n_windows = con.execute(
        f"""
SELECT count(*) FROM (
    SELECT DISTINCT shift_id, win FROM wl WHERE {test_where}
)
"""
    ).fetchone()[0]

    labels = ["label_price", "label_rate", "label_rate_global", "label_done"]
    rules = rule_library(thresholds)
    results = []
    for rule in rules:
        row = {
            "name": rule["name"],
            "expr": rule["expr"],
            "family": rule["family"],
            "labels": {},
        }
        for label in labels:
            metrics = eval_rule(con, rule["expr"], label, test_where)
            metrics["announcements_per_window"] = (
                None if not n_windows else round(metrics["announced"] / n_windows, 3)
            )
            row["labels"][label] = metrics
        results.append(row)

    # Сводные оценки: очки жюри против разных определений
    for row in results:
        def score(label: str):
            value = row["labels"][label].get("jury_proxy")
            return -1.0 if value is None else value

        row["score_price"] = score("label_price")
        row["score_rate"] = score("label_rate")
        row["score_rate_global"] = score("label_rate_global")
        row["score_done"] = score("label_done")
        row["robust_min"] = round(min(row["score_price"], row["score_rate"]), 2)
        row["robust_avg"] = round(
            (row["score_price"] + row["score_rate"]) / 2, 2
        )

    results.sort(key=lambda r: (-r["score_price"], -r["score_rate"]))
    best_price = results[0] if results else None
    best_robust = max(results, key=lambda r: (r["robust_min"], r["score_price"])) if results else None
    best_done = max(results, key=lambda r: (r["score_done"], r["score_price"])) if results else None

    summary = {
        "cutoff": cutoff,
        "n_windows": int(n_windows),
        "shifts_sampled": int(shifts),
        "thresholds": thresholds,
        "labels": {
            "label_price": "passenger_price >= recommended_price",
            "label_rate": "rate >= p60 по (from_zone, dow, slot), train only",
            "label_rate_global": "rate >= глобального p60, train only",
            "label_done": "status = 'done'",
        },
        "n_rules": len(results),
        "best_by_price": best_price,
        "best_robust": best_robust,
        "best_by_done": best_done,
        "rules": results,
    }

    (out / "backtest_results.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    (out / "backtest_report.md").write_text(render_report(summary), encoding="utf-8")
    return summary


def _pct(value) -> str:
    if value is None:
        return "—"
    return f"{value * 100:.1f}%"


def render_report(summary: dict) -> str:
    lines = [
        "# Backtest правил: 15-минутные окна\n",
        f"Train до **{summary['cutoff']}**, holdout — с {summary['cutoff']}. "
        f"Окон в holdout: **{summary['n_windows']:,}**, смен в выборке: "
        f"**{summary['shifts_sampled']:,}**.\n",
        "\nОпределения «выгодного»:\n",
    ]
    for key, text in summary["labels"].items():
        lines.append(f"- `{key}` — {text}\n")

    lines.append(
        "\n## Топ по определению `price` (оценка жюри 20×(precision+recall))\n\n"
        "| правило | precision | recall | F1 | покрытие | очки price | очки rate | "
        "очки done | объявлений/окно | EV на объявление |\n"
        "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n"
    )
    for rule in summary["rules"][:20]:
        m = rule["labels"]["label_price"]
        mr = rule["labels"]["label_rate"]
        md = rule["labels"]["label_done"]
        lines.append(
            f"| `{rule['name']}` | {_pct(m['precision'])} | {_pct(m['recall'])} | "
            f"{_pct(m['f1'])} | {_pct(m['coverage'])} | {rule['score_price']:.1f} | "
            f"{rule['score_rate']:.1f} | {rule['score_done']:.1f} | "
            f"{m.get('announcements_per_window')} | "
            f"{m.get('expected_value_per_announcement')} |\n"
        )

    for title, key in (
        ("лучшее по робастности min(price, rate)", "best_robust"),
        ("лучшее по фактическому выполнению (`done`)", "best_by_done"),
    ):
        best = summary.get(key)
        if not best:
            continue
        lines.append(f"\n## {title}\n\n`{best['name']}`\n\n```sql\n{best['expr']}\n```\n")
        for label, metrics in best["labels"].items():
            lines.append(
                f"- {label}: precision {_pct(metrics['precision'])}, "
                f"recall {_pct(metrics['recall'])}, F1 {_pct(metrics['f1'])}, "
                f"покрытие {_pct(metrics['coverage'])}\n"
            )

    lines.append(
        "\n## Как читать\n\n"
        "- `очки price` — прокси очков жюри, если скрытая разметка = цена ≥ рекомендованной. "
        "У правила `price_ratio_ge_1.00` здесь максимум 40 по построению: это проверка "
        "согласованности, а не доказательство.\n"
        "- `очки rate` — если скрытая разметка построена на ₽/час.\n"
        "- `очки done` — если «выгодный» ≈ «заказ, который состоялся»; база высокая "
        "(~78%), поэтому смотреть на F1 и lift, а не на абсолютную precision.\n"
        "- `EV на объявление` = (2.6×TP − 2.7×FP)/объявления. Положительно — совет "
        "в среднем приносит больше, чем штраф за ложный.\n"
        "- Пороги rate посчитаны только на train; holdout не использовался для выбора.\n"
    )
    return "".join(lines)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    parser.add_argument("--shifts", type=int, default=6000,
                        help="сколько смен сэмплировать (по умолчанию 6000)")
    args = parser.parse_args()
    cfg = config_from_args(args)
    con = connect(cfg)
    summary = run(con, cfg, args.shifts)
    print(json.dumps(
        {
            "cutoff": summary["cutoff"],
            "n_windows": summary["n_windows"],
            "n_rules": summary["n_rules"],
            "best_by_price": summary["best_by_price"]["name"],
            "best_robust": summary["best_robust"]["name"],
            "best_by_done": summary["best_by_done"]["name"],
        },
        ensure_ascii=False,
        indent=2,
    ))
    print(f"\nОтчёт: {Path(cfg['_out_dir']) / 'backtest_report.md'}")


if __name__ == "__main__":
    main()
