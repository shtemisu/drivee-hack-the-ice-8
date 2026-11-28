#!/usr/bin/env python3
"""Шаг 2: собрать таблицу обучения.

    python analysis/scripts/02_build_dataset.py --data-dir data/synthetic

Делает: exposures -> очистка -> базовая линия -> калибровка подачи -> dataset.
Пишет data/processed/{dataset.parquet, calibration.json, zone_baseline*.parquet}.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from drivee import db, pipeline, report
from drivee.cli import add_common_arguments, config_from_args


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    args = parser.parse_args()

    cfg = config_from_args(args)
    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)

    con, _info = pipeline.open_data(cfg)
    result = pipeline.build_core(con, cfg)
    pipeline.save_core(con, out, result["calibration"])

    summary = {
        "calibration": result["calibration"],
        "dataset": result["dataset"],
    }
    (out / "build_summary.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    path = report.refresh(out)

    print(json.dumps(summary, ensure_ascii=False, indent=2, default=str))
    print(f"\nДатасет: {out / 'dataset.parquet'}")
    print(f"Отчёт:   {path}")


if __name__ == "__main__":
    main()
