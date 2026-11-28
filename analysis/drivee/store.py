"""Загрузка/сохранение промежуточных таблиц между скриптами.

Полная пересборка 1.7 млн снимков ленты занимает заметное время, поэтому
``dataset.parquet`` кешируется: скрипты 03 и 04 читают его, а не CSV заново.
"""

from __future__ import annotations

from pathlib import Path

import duckdb

from . import baseline, calibration, cleaning, db, exposures, features


def dataset_parquet_path(cfg: dict) -> Path:
    return Path(cfg["_out_dir"]) / "dataset.parquet"


def ensure_dataset(
    con: duckdb.DuckDBPyConnection, cfg: dict, force: bool = False
) -> dict:
    """Возвращает {"source": "parquet"|"csv", "calibration": dict|None}."""
    path = dataset_parquet_path(cfg)
    if path.exists() and not force:
        safe = str(path).replace("'", "''")
        con.execute(
            f"CREATE OR REPLACE TABLE dataset AS SELECT * FROM read_parquet('{safe}')"
        )
        return {"source": "parquet", "calibration": calibration.load_calibration(Path(cfg["_out_dir"]))}

    if not db.table_exists(con, "feed_snapshots"):
        info = db.register_views(con, cfg)
        db.require_data(info)

    exposures.build(con)
    cleaning.build_order_facts(con, cfg)
    baseline.build(con, cfg)
    cal = calibration.fit(con, cfg)
    features.build(con, cfg)

    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)
    baseline.save(con, out)
    calibration.save(cal, out, con)
    features.save(con, out)
    return {"source": "csv", "calibration": cal}
