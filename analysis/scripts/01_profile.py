#!/usr/bin/env python3
"""Шаг 1: профиль данных. Ничего не строит, только смотрит.

    python analysis/scripts/01_profile.py --data-dir data/synthetic
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from drivee import db, profile, report
from drivee.cli import add_common_arguments, config_from_args


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    args = parser.parse_args()

    cfg = config_from_args(args)
    con = db.connect(cfg)
    info = db.register_views(con, cfg)
    db.require_data(info)

    result = profile.run(con, info)
    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)
    profile.save(result, out / "profile.json")
    path = report.refresh(out)

    print(json.dumps(
        {
            "missing_files": info["missing"],
            "extra_columns": info["extra_columns"],
            "tables": {
                name: {"rows": data["rows"], "absent_columns": data["absent_columns"]}
                for name, data in result["tables"].items()
            },
            "warnings": result["warnings"],
        },
        ensure_ascii=False,
        indent=2,
    ))
    print(f"\nПрофиль: {out / 'profile.json'}")
    print(f"Отчёт:   {path}")


if __name__ == "__main__":
    main()
