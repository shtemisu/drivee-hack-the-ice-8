"""Сборка данных: один вызов вместо ручной последовательности шагов.

Порядок важен:
    views -> exposures -> order_facts -> baseline -> calibration -> features

baseline читает order_facts (медианы цен), calibration ставит SQL-макрос
pickup_time_s, которым пользуется features.
"""

from __future__ import annotations

import duckdb

from . import baseline, calibration, cleaning, db, exposures, features


def open_data(cfg: dict) -> tuple[duckdb.DuckDBPyConnection, dict]:
    con = db.connect(cfg)
    info = db.register_views(con, cfg)
    db.require_data(info)
    return con, info


def build_core(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    exposures.build(con)
    cleaning.build_order_facts(con, cfg)
    baseline.build(con, cfg)
    cal = calibration.fit(con, cfg)
    features.build(con, cfg)
    return {
        "calibration": cal,
        "dataset": features.summary(con),
    }


def save_core(con: duckdb.DuckDBPyConnection, out_dir, cal: dict) -> None:
    from pathlib import Path

    out = Path(out_dir)
    baseline.save(con, out)
    calibration.save(cal, out, con)
    features.save(con, out)
