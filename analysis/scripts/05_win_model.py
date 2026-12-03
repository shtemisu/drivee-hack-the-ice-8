#!/usr/bin/env python3
"""Модель вероятности выигрыша ставки P(win) для совета «ставь N».

Обучаем логистическую регрессию по bids.csv:
  target = outcome == 'done'
  features = bid_price / passenger_price, pickup_s, pickup_m, source,
             slot, dow, trip distance/duration, price_ratio.

Пишет:
  data/processed/win_model.json — коэффициенты, AUC, калибровка;
  data/processed/win_lookup.csv — таблица P(win) по (source, pickup-бин, bid_ratio)
                                  для быстрого lookup в Go.

Запуск:
  analysis/.venv/bin/python analysis/scripts/05_win_model.py --config /tmp/drivee_fast.json
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import duckdb
import numpy as np
import pandas as pd
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import roc_auc_score
from sklearn.preprocessing import StandardScaler

from drivee.cli import add_common_arguments, config_from_args
from drivee.config import ensure_out_dir
from drivee.db import connect

FEATURES = [
    "bid_ratio",
    "log_bid_price",
    "log_passenger_price",
    "price_ratio",
    "pickup_s",
    "pickup_m",
    "source_smartnotif",
    "slot",
    "dow",
    "trip_distance_m",
    "trip_duration_s",
]


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    args = parser.parse_args()
    cfg = config_from_args(args)
    out = ensure_out_dir(cfg)
    con = connect(cfg)

    data_dir = Path(cfg["_data_dir"])
    bids_path = str(data_dir / "bids.csv").replace("'", "''")
    orders_path = str(data_dir / "orders.csv").replace("'", "''")

    con.execute(
        f"""
CREATE OR REPLACE VIEW bids_raw AS
SELECT * FROM read_csv('{bids_path}', header=true, all_varchar=true, nullstr=[''], delim=',')
"""
    )
    con.execute(
        f"""
CREATE OR REPLACE VIEW orders_raw AS
SELECT * FROM read_csv('{orders_path}', header=true, all_varchar=true, nullstr=[''], delim=',')
"""
    )
    con.execute(
        """
CREATE OR REPLACE TABLE samples AS
SELECT
    CAST(b.bid_ts AS TIMESTAMP) AS bid_ts,
    b.source,
    CAST(b.bid_price AS DOUBLE) AS bid_price,
    CAST(b.pickup_m AS DOUBLE) AS pickup_m,
    CAST(b.pickup_s AS DOUBLE) AS pickup_s,
    b.outcome,
    CAST(o.passenger_price AS DOUBLE) AS passenger_price,
    CAST(o.recommended_price AS DOUBLE) AS recommended_price,
    CAST(o.trip_distance_m AS DOUBLE) AS trip_distance_m,
    CAST(o.trip_duration_s AS DOUBLE) AS trip_duration_s,
    CAST(b.bid_price AS DOUBLE) / NULLIF(CAST(o.passenger_price AS DOUBLE), 0) AS bid_ratio,
    CAST(o.passenger_price AS DOUBLE) / NULLIF(CAST(o.recommended_price AS DOUBLE), 0) AS price_ratio,
    CAST(hour(CAST(b.bid_ts AS TIMESTAMP)) * 4
         + floor(minute(CAST(b.bid_ts AS TIMESTAMP)) / 15) AS INTEGER) AS slot,
    CAST(isodow(CAST(b.bid_ts AS TIMESTAMP)) AS INTEGER) AS dow,
    CAST(b.source = 'smartnotif' AS INTEGER) AS source_smartnotif,
    CAST(b.outcome = 'done' AS INTEGER) AS won
FROM bids_raw b
JOIN orders_raw o USING (order_id)
WHERE b.bid_ts IS NOT NULL
  AND b.pickup_s IS NOT NULL
  AND b.pickup_m IS NOT NULL
  AND o.passenger_price IS NOT NULL
  AND CAST(o.passenger_price AS DOUBLE) > 0
"""
    )
    df = con.execute("SELECT * FROM samples").df()
    df["log_bid_price"] = np.log1p(df["bid_price"].clip(lower=0))
    df["log_passenger_price"] = np.log1p(df["passenger_price"].clip(lower=0))

    dates = sorted(pd.to_datetime(df["bid_ts"]).dt.date.unique())
    cutoff = dates[-7] if len(dates) > 8 else dates[len(dates) // 2]
    df["date"] = pd.to_datetime(df["bid_ts"]).dt.date
    train = df[df["date"] < cutoff].copy()
    test = df[df["date"] >= cutoff].copy()

    x_train = train[FEATURES].fillna(train[FEATURES].median())
    x_test = test[FEATURES].fillna(train[FEATURES].median())
    y_train = train["won"].astype(int)
    y_test = test["won"].astype(int)

    scaler = StandardScaler().fit(x_train)
    model = LogisticRegression(max_iter=2000, C=1.0)
    model.fit(scaler.transform(x_train), y_train)
    p_train = model.predict_proba(scaler.transform(x_train))[:, 1]
    p_test = model.predict_proba(scaler.transform(x_test))[:, 1]

    coefficients = sorted(
        [
            {"feature": name, "coef_std": round(float(value), 4)}
            for name, value in zip(FEATURES, model.coef_[0])
        ],
        key=lambda item: -abs(item["coef_std"]),
    )

    # Калибровка по source × pickup-бин × bid_ratio
    test = test.copy()
    test["pickup_bin"] = pd.cut(
        test["pickup_s"], bins=[0, 180, 360, 600, 900, 1800, 10_000],
        labels=["<3м", "3-6м", "6-10м", "10-15м", "15-30м", "30м+"],
    )
    test["ratio_bin"] = pd.cut(
        test["bid_ratio"], bins=[0, 0.9, 0.99, 1.01, 1.1, 1.25, 2.0, 10.0],
        labels=["<0.90", "0.90-0.99", "≈1.0", "1.01-1.10", "1.10-1.25", "1.25-2.0", ">2.0"],
    )
    calib = (
        test.groupby(["source", "pickup_bin", "ratio_bin"], observed=True)
        .agg(n=("won", "size"), win_rate=("won", "mean"), mean_bid_ratio=("bid_ratio", "mean"))
        .reset_index()
    )
    calib["n"] = calib["n"].astype(int)
    calib["win_rate"] = calib["win_rate"].round(4)
    calib["mean_bid_ratio"] = calib["mean_bid_ratio"].round(3)

    # Ожидаемая выручка от ставки: P(win) * bid_price (в долях цены пассажира)
    calib["expected_revenue_ratio"] = (
        calib["win_rate"] * calib["mean_bid_ratio"]
    ).round(4)
    lookup = calib[[
        "source", "pickup_bin", "ratio_bin", "n", "win_rate",
        "mean_bid_ratio", "expected_revenue_ratio",
    ]].copy()

    result = {
        "rows": int(len(df)),
        "train_rows": int(len(train)),
        "test_rows": int(len(test)),
        "cutoff": str(cutoff),
        "base_win_rate_train": round(float(y_train.mean()), 4),
        "base_win_rate_test": round(float(y_test.mean()), 4),
        "auc_train": round(float(roc_auc_score(y_train, p_train)), 4),
        "auc_test": round(float(roc_auc_score(y_test, p_test)), 4),
        "features": FEATURES,
        "coefficients": coefficients,
        "scaler_mean": {k: round(float(v), 6) for k, v in zip(FEATURES, scaler.mean_)},
        "scaler_scale": {k: round(float(v), 6) for k, v in zip(FEATURES, scaler.scale_)},
        "intercept": round(float(model.intercept_[0]), 6),
        "calibration": calib.to_dict(orient="records"),
    }
    (out / "win_model.json").write_text(
        json.dumps(result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    lookup.to_csv(out / "win_lookup.csv", index=False)
    print(json.dumps(
        {
            "rows": result["rows"],
            "cutoff": result["cutoff"],
            "base_win_rate_test": result["base_win_rate_test"],
            "auc_train": result["auc_train"],
            "auc_test": result["auc_test"],
            "top_coefficients": coefficients[:8],
        },
        ensure_ascii=False,
        indent=2,
    ))
    print(f"\nМодель: {out / 'win_model.json'}")
    print(f"Lookup: {out / 'win_lookup.csv'}")


if __name__ == "__main__":
    main()
