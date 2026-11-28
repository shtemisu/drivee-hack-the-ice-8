"""Сквозной тест пайплайна на синтетике + юнит-тесты метрик."""

from __future__ import annotations

import numpy as np
import pandas as pd

from drivee import db, labels, model, rules
from drivee.config import load_config
from drivee.features import TRAIN_FILTER
from drivee.metrics import best_threshold, binary_metrics


# ---------------------------------------------------------------- unit


def test_metrics_perfect():
    metrics = binary_metrics(np.array([1, 1, 0, 0]), np.array([1, 1, 0, 0]))
    assert metrics["precision"] == 1.0
    assert metrics["recall"] == 1.0
    assert metrics["f1"] == 1.0


def test_metrics_handles_empty_prediction():
    metrics = binary_metrics(np.array([1, 0, 1]), np.array([0, 0, 0]))
    assert metrics["tp"] == 0
    assert metrics["announced"] == 0
    assert metrics["precision"] is None
    assert metrics["recall"] == 0.0


def test_best_threshold_picks_separable_point():
    y = np.array([1, 1, 1, 0, 0, 0])
    score = np.array([0.9, 0.8, 0.7, 0.2, 0.1, 0.05])
    chosen = best_threshold(y, score, thresholds=np.arange(0.1, 0.96, 0.05))
    assert chosen is not None
    assert chosen["precision"] == 1.0
    assert chosen["recall"] == 1.0


# ---------------------------------------------------------------- pipeline


def test_dataset_built(built):
    con, cfg, info, result = built
    rows = con.execute("SELECT count(*) FROM dataset").fetchone()[0]
    assert rows > 0
    assert result["dataset"]["rows"] == rows
    assert result["dataset"]["shifts"] > 0
    # Калибровка на синтетике должна опираться на данные, а не на fallback
    assert result["calibration"]["samples"] > 0
    assert result["calibration"]["slope_s_per_m"] > 0


def test_calibration_monotone(built):
    con, *_ = built
    times = con.execute(
        "SELECT pickup_time_s(1000), pickup_time_s(5000), pickup_time_s(10000)"
    ).fetchone()
    assert times[0] < times[1] < times[2]
    # клип сверху
    assert times[2] <= 1800


def test_cleaning_flags_outliers(built):
    con, *_ = built
    outliers = con.execute("SELECT count(*) FROM order_facts WHERE is_outlier = 1").fetchone()[0]
    # генератор специально добавляет 6 выбросов
    assert outliers >= 6


def test_cleaning_flags_recreations(built):
    con, *_ = built
    recreations = con.execute(
        "SELECT count(*) FROM order_facts WHERE is_recreation = 1"
    ).fetchone()[0]
    assert recreations > 0


def test_labels_have_positives(built):
    con, cfg, *_ = built
    result = labels.build(con, cfg)
    assert result["stats"]["rows"] > 0
    assert result["stats"]["positive_experienced"] > 0


def test_rules_produce_best(built):
    con, cfg, *_ = built
    labels.build(con, cfg)
    result = rules.run(con, cfg)
    assert "skipped" not in result
    assert result["best"] is not None
    assert result["best"]["test"] is not None


def test_model_trains_or_skips_reasonably(built):
    con, cfg, *_ = built
    labels.build(con, cfg)
    result = model.cleanup(model.train(con, cfg))
    if "skipped" in result:
        # допустимо на маленькой синтетике, но причина должна быть внятной
        assert isinstance(result["skipped"], str)
    else:
        assert result["auc_test"] is None or 0.0 <= result["auc_test"] <= 1.0
        assert result["top_features"]


def test_train_filter_excludes_outliers_and_recreations(built):
    con, *_ = built
    leaked = con.execute(
        f"SELECT count(*) FROM dataset WHERE ({TRAIN_FILTER}) AND (is_outlier = 1 OR is_recreation = 1)"
    ).fetchone()[0]
    assert leaked == 0


def test_final_segment_columns_tolerated(synth, tmp_path_factory):
    """Финальный кусок: без status/final_price/cancel_ts и reaction_ts/status."""
    data = tmp_path_factory.mktemp("final") / "data"
    data.mkdir(parents=True)
    for path in synth.glob("*.csv"):
        frame = pd.read_csv(path)
        if path.name == "orders.csv":
            frame = frame.drop(columns=["status", "final_price", "cancel_ts"])
        if path.name == "smart_notifications.csv":
            frame = frame.drop(columns=["reaction_ts", "status"])
        frame.to_csv(data / path.name, index=False)

    cfg = load_config(data_dir=data, out_dir=tmp_path_factory.mktemp("final_out"))
    con, info = db.connect(cfg), None
    info = db.register_views(con, cfg)

    assert info["present"]["orders"]["absent_columns"] == ["status", "final_price", "cancel_ts"]

    non_null = con.execute(
        "SELECT count(status), count(final_price), count(cancel_ts) FROM orders"
    ).fetchone()
    assert non_null == (0, 0, 0)

    # Данные читаются и exposures строятся без исходов
    from drivee import exposures

    exposures.build(con)
    assert con.execute("SELECT count(*) FROM order_exposures").fetchone()[0] > 0
