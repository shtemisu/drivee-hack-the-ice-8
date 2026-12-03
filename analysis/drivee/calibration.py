"""Калибровка подачи: из «по прямой» (лента/уведомления) в секунды.

PLAN.md 7.1: в ленте и уведомлениях ``pickup_m`` — расстояние по прямой,
в ставках ``pickup_m`` — по дорогам, ``pickup_s`` — фактическое время подачи.
Напрямую сравнивать нельзя, нужен коэффициент.

Важно: feed_presence здесь — не вся лента, а только снимки для выборки
ставок (``calibration.max_bid_samples``). Это удешевляет джойн.

Делаем две вещи:
  1. Регрессия ``pickup_s ~ pickup_m_direct`` -> intercept + slope (Huber,
     устойчива к выбросам).
  2. Медианный коэффициент ``road / direct`` — чтобы видеть, насколько
     дорожное расстояние больше прямого.

Результат применяется через SQL-макрос ``pickup_time_s(pickup_m)``.
Если ставок недостаточно — используются значения по умолчанию из конфига,
и в калибровке ставится ``"fallback": true``.
"""

from __future__ import annotations

import json
from pathlib import Path

import duckdb
import numpy as np
import pandas as pd

from .config import save_json


def build_samples(con: duckdb.DuckDBPyConnection, cfg: dict) -> int:
    """Собирает пары (прямое расстояние, время подачи, дорожное расстояние).

    Чтобы не тащить всю ленту, для калибровки берём выборку ставок из ленты
    (``calibration.max_bid_samples``): коэффициентов регрессии это не меняет,
    а объём join'а с снимками падает на порядок.
    """
    cal = cfg["calibration"]
    min_s = int(cal["min_pickup_s"])
    max_s = int(cal["max_pickup_s"])
    max_m = int(cal["max_pickup_m"])
    max_age = int(cal["max_snapshot_age_s"])
    max_bids = int(cal.get("max_bid_samples", 100_000))

    # Фильтруем ставки, затем берём репрезентативную выборку
    con.execute(
        f"""
CREATE OR REPLACE TABLE bid_feed_keys AS
SELECT * FROM (
    SELECT
        shift_id,
        order_id,
        bid_ts,
        driver_id,
        source,
        pickup_m AS pickup_m_road,
        pickup_s
    FROM bids
    WHERE source = 'feed'
      AND bid_ts IS NOT NULL
      AND order_id IS NOT NULL
      AND pickup_s IS NOT NULL
      AND pickup_m IS NOT NULL
      AND pickup_s BETWEEN {min_s} AND {max_s}
      AND pickup_m BETWEEN 1 AND {max_m}
) USING SAMPLE {max_bids} ROWS (reservoir, 42)
"""
    )

    # Для каждой ставки — последний снимок ленты до bid_ts, где заказ виден.
    # pickup_m — параллельный order_ids список, поэтому достаём по позиции.
    con.execute(
        f"""
CREATE OR REPLACE TABLE feed_presence AS
WITH cand AS (
    SELECT
        b.shift_id,
        b.order_id,
        b.bid_ts,
        fs.ts,
        TRY_CAST(
            trim(
                list_extract(
                    string_split(fs.pickup_m, ';'),
                    list_position(string_split(fs.order_ids, ';'), b.order_id)
                )
            ) AS INTEGER
        ) AS pickup_m_direct
    FROM bid_feed_keys AS b
    JOIN feed_snapshots AS fs
      ON fs.shift_id = b.shift_id
     AND fs.ts <= b.bid_ts
     AND list_contains(string_split(fs.order_ids, ';'), b.order_id)
    WHERE fs.pickup_m IS NOT NULL
      AND date_diff('second', fs.ts, b.bid_ts) <= {max_age}
)
SELECT shift_id, order_id, bid_ts, ts, pickup_m_direct
FROM (
    SELECT
        *,
        row_number() OVER (
            PARTITION BY shift_id, order_id, bid_ts ORDER BY ts DESC
        ) AS rn
    FROM cand
)
WHERE rn = 1
"""
    )

    con.execute(
        f"""
CREATE OR REPLACE TABLE pickup_samples AS
SELECT
    b.shift_id,
    b.order_id,
    b.driver_id,
    b.bid_ts,
    b.source,
    b.pickup_m_road,
    b.pickup_s,
    p.pickup_m_direct,
    p.ts AS snapshot_ts,
    date_diff('second', p.ts, b.bid_ts) AS snapshot_age_s
FROM bid_feed_keys AS b
JOIN feed_presence AS p
  ON b.shift_id = p.shift_id
 AND b.order_id = p.order_id
 AND b.bid_ts = p.bid_ts
WHERE p.pickup_m_direct IS NOT NULL
  AND p.pickup_m_direct > 0
"""
    )
    return con.execute("SELECT count(*) FROM pickup_samples").fetchone()[0]


def _fit_bins(df: pd.DataFrame, max_m: int) -> list[dict]:
    if df.empty:
        return []
    edges = np.linspace(0, max_m, 13)  # 12 корзин по 2.5 км при max=30 км
    df = df.copy()
    df["bin"] = pd.cut(df["pickup_m_direct"], bins=edges, labels=False, include_lowest=True)
    rows = []
    for bin_id, group in df.groupby("bin"):
        if len(group) < 30:
            continue
        median_m = float(group["pickup_m_direct"].median())
        median_s = float(group["pickup_s"].median())
        rows.append(
            {
                "bin": int(bin_id),
                "m_from": float(edges[int(bin_id)]),
                "m_to": float(edges[int(bin_id) + 1]),
                "n": int(len(group)),
                "median_pickup_m_direct": round(median_m, 1),
                "median_pickup_s": round(median_s, 1),
                "median_s_per_m": round(median_s / median_m, 5),
                "median_road_over_direct": round(
                    float((group["pickup_m_road"] / group["pickup_m_direct"]).median()), 3
                ),
            }
        )
    return rows


def fit(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    cal = cfg["calibration"]
    # build_samples создаёт таблицу pickup_samples; нужна feed_presence из exposures
    n = build_samples(con, cfg)

    intercept = float(cal["default_intercept_s"])
    slope = float(cal["default_slope_s_per_m"])
    fallback = True
    metrics: dict = {"samples": int(n)}
    bins: list[dict] = []

    if n >= int(cal["min_samples"]):
        df = con.execute(
            "SELECT pickup_m_direct, pickup_s, pickup_m_road FROM pickup_samples"
        ).df()
        try:
            from sklearn.linear_model import HuberRegressor

            model = HuberRegressor(epsilon=1.35, alpha=1e-4, max_iter=500)
            x = df[["pickup_m_direct"]].to_numpy(dtype=float)
            y = df["pickup_s"].to_numpy(dtype=float)
            model.fit(x, y)
            intercept = float(model.intercept_)
            slope = float(model.coef_[0])
            pred = model.predict(x)
            resid = y - pred
            metrics.update(
                {
                    "r2": round(float(model.score(x, y)), 4),
                    "mae_s": round(float(np.mean(np.abs(resid))), 1),
                    "median_abs_error_s": round(float(np.median(np.abs(resid))), 1),
                }
            )
            fallback = False
            bins = _fit_bins(df, int(cal["max_pickup_m"]))
        except Exception as exc:  # noqa: BLE001 — без sklearn работаем на дефолтах
            metrics["fit_error"] = f"{type(exc).__name__}: {exc}"

    slope = max(slope, 1e-6)
    result = {
        "fallback": fallback,
        "fit": "huber_linear" if not fallback else "default",
        "intercept_s": round(intercept, 2),
        "slope_s_per_m": round(slope, 6),
        "implied_speed_kmh": round(3.6 / slope, 1),
        "samples": int(n),
        "min_samples": int(cal["min_samples"]),
        "apply_min_s": float(cal["min_apply_s"]),
        "apply_max_s": float(cal["max_apply_s"]),
        "bins": bins,
        **metrics,
    }

    if not df_is_empty(con, "pickup_samples"):
        result["road_over_direct_median"] = round(
            float(
                con.execute(
                    "SELECT median(pickup_m_road / pickup_m_direct) FROM pickup_samples"
                ).fetchone()[0]
            ),
            3,
        )

    install_macro(con, result)
    return result


def df_is_empty(con: duckdb.DuckDBPyConnection, table: str) -> bool:
    return con.execute(f'SELECT count(*) FROM "{table}"').fetchone()[0] == 0


def install_macro(con: duckdb.DuckDBPyConnection, cal: dict) -> None:
    """pickup_time_s(m) — секунды подачи по прямому расстоянию."""
    intercept = float(cal["intercept_s"])
    slope = float(cal["slope_s_per_m"])
    lo = float(cal["apply_min_s"])
    hi = float(cal["apply_max_s"])
    con.execute(
        f"""
CREATE OR REPLACE MACRO pickup_time_s(pickup_m) AS
    CASE WHEN pickup_m IS NULL THEN NULL
         ELSE least(greatest({intercept} + {slope} * pickup_m, {lo}), {hi})
    END
"""
    )


def save(cal: dict, out_dir: Path, con: duckdb.DuckDBPyConnection) -> None:
    save_json(cal, out_dir / "calibration.json")
    if not df_is_empty(con, "pickup_samples"):
        safe = str(out_dir / "pickup_samples_summary.parquet").replace("'", "''")
        con.execute(
            f"""
COPY (
    SELECT
        floor(pickup_m_direct / 500) * 500 AS pickup_bin_m,
        count(*) AS n,
        median(pickup_s) AS median_pickup_s,
        median(pickup_m_road / pickup_m_direct) AS road_over_direct
    FROM pickup_samples
    GROUP BY 1 ORDER BY 1
) TO '{safe}' (FORMAT PARQUET, COMPRESSION ZSTD)
"""
        )


def load_calibration(out_dir: Path) -> dict | None:
    path = Path(out_dir) / "calibration.json"
    if not path.exists():
        return None
    with open(path, "r", encoding="utf-8") as fh:
        return json.load(fh)
