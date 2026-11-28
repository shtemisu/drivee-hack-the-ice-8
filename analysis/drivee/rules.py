"""Проверка правил-гипотез (PLAN.md 7.3.1) и выбор порога.

Правило — это SQL-выражение над колонками ``dataset_labeled``. Оцениваем на
holdout-днях, сравнивая с эталонным лейблом (по умолчанию — «подражание
опытным»). Все пороги считаются по train-периоду, не по holdout.

Выбор лучшего правила: по F1 на train (precision и recall в жюри весят
одинаково, 20+20). Метрики на holdout показываем отдельно — на них не
подбираемся, иначе это переобучение.
"""

from __future__ import annotations

import duckdb

from .features import TRAIN_FILTER
from .metrics import metrics_from_counts


def _quantile(con: duckdb.DuckDBPyConnection, quantile: float, where: str, column: str) -> float | None:
    row = con.execute(
        f"SELECT quantile_cont({column}, {quantile}) FROM dataset_labeled "
        f"WHERE {where} AND status = 'done' AND {column} IS NOT NULL"
    ).fetchone()
    return None if not row or row[0] is None else float(row[0])


def build_candidates(
    con: duckdb.DuckDBPyConnection, train_where: str, label_col: str
) -> tuple[list[dict], dict]:
    """Список правил. SQL — булево выражение, NULL трактуется как «нет»."""
    thresholds = {
        f"p{int(q * 100)}": _quantile(con, q, train_where, "rate_expected_per_hour")
        for q in (0.50, 0.60, 0.70, 0.80)
    }

    candidates: list[dict] = [
        {
            "name": "price_ratio_ge_1.00",
            "expr": "coalesce(price_ratio, 0.0) >= 1.00",
            "description": "цена пассажира не ниже рекомендованной",
        },
        {
            "name": "price_ratio_ge_0.95",
            "expr": "coalesce(price_ratio, 0.0) >= 0.95",
            "description": "цена не ниже 95% рекомендованной",
        },
        {
            "name": "rate_ge_group_threshold",
            "expr": "rate_expected_per_hour >= rate_threshold",
            "description": "₽/час не ниже порога по (зона, день недели, слот) из train",
        },
        {
            "name": "rel_price_km_ge_1.10",
            "expr": "coalesce(rel_price_km, 0.0) >= 1.10",
            "description": "цена за км на 10% выше медианы зоны и слота",
        },
        {
            "name": "rel_price_min_ge_1.10",
            "expr": "coalesce(rel_price_min, 0.0) >= 1.10",
            "description": "цена за минуту на 10% выше медианы зоны и слота",
        },
        {
            "name": "price_ratio_ge_1.00_and_pickup_le_half_trip",
            "expr": "coalesce(price_ratio, 0.0) >= 1.00 AND coalesce(pickup_over_trip, 0.0) <= 0.5",
            "description": "цена ≥ рекомендованной и подача ≤ половины поездки",
        },
        {
            "name": "price_ratio_ge_1.00_and_low_cancel_zone",
            "expr": "coalesce(price_ratio, 0.0) >= 1.00 AND coalesce(to_zone_cancel_rate, 0.0) <= 0.30",
            "description": "цена ≥ рекомендованной и в зоне высадки мало отмен",
        },
    ]

    for key, value in thresholds.items():
        if value is None:
            continue
        candidates.append(
            {
                "name": f"rate_ge_{key}",
                "expr": f"rate_expected_per_hour >= {value:.2f}",
                "description": f"₽/час не ниже {key}-квантиля train ({value:.0f} ₽/ч)",
            }
        )

    return candidates, thresholds


def _evaluate(
    con: duckdb.DuckDBPyConnection, expr: str, label_col: str, where: str
) -> dict | None:
    total = con.execute(
        f"SELECT count(*) FROM dataset_labeled WHERE {where} AND {label_col} IS NOT NULL"
    ).fetchone()[0]
    if not total:
        return None
    row = con.execute(
        f"""
SELECT
    count(*) FILTER (WHERE ({label_col} = 1) AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 1),
    count(*) FILTER (WHERE ({label_col} = 0) AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 1),
    count(*) FILTER (WHERE ({label_col} = 1) AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 0),
    count(*) FILTER (WHERE ({label_col} = 0) AND (CASE WHEN {expr} THEN 1 ELSE 0 END) = 0)
FROM dataset_labeled
WHERE {where} AND {label_col} IS NOT NULL
"""
    ).fetchone()
    tp, fp, fn, tn = (int(value or 0) for value in row)
    return metrics_from_counts(tp, fp, fn, tn)


def run(con: duckdb.DuckDBPyConnection, cfg: dict, label_col: str | None = None) -> dict:
    label_col = label_col or "label_experienced"

    available = con.execute(
        f"SELECT count(*) FILTER (WHERE {label_col} = 1) FROM dataset_labeled"
    ).fetchone()[0]
    if not available:
        return {"skipped": f"в {label_col} нет положительных примеров", "label": label_col}

    split = con.execute("SELECT test_from FROM split_info").fetchone()
    test_from = split[0] if split else None

    train_where = f"{TRAIN_FILTER} AND order_date < DATE '{test_from.isoformat()}'"
    if test_from is None:
        test_where = TRAIN_FILTER
    else:
        test_where = f"{TRAIN_FILTER} AND order_date >= DATE '{test_from.isoformat()}'"

    candidates, thresholds = build_candidates(con, train_where, label_col)

    rows = []
    for candidate in candidates:
        train_metrics = _evaluate(con, candidate["expr"], label_col, train_where)
        test_metrics = _evaluate(con, candidate["expr"], label_col, test_where)
        rows.append(
            {
                **candidate,
                "train": train_metrics,
                "test": test_metrics,
            }
        )

    rankable = [row for row in rows if row["train"] and row["train"]["f1"] is not None]
    best = None
    if rankable:
        best = max(rankable, key=lambda row: (row["train"]["f1"], row["train"]["precision"]))
        best = {
            "name": best["name"],
            "expr": best["expr"],
            "selected_by": "train_f1",
            "train": best["train"],
            "test": best["test"],
        }

    return {
        "label": label_col,
        "train_where": train_where,
        "test_where": test_where,
        "rate_quantiles_train": {
            key: (None if value is None else round(value, 1)) for key, value in thresholds.items()
        },
        "candidates": rows,
        "best": best,
    }
