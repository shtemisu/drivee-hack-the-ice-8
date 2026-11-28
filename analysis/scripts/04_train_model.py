#!/usr/bin/env python3
"""Шаг 4: LightGBM на лейбле «подражание опытным» + извлечение простого правила.

    python analysis/scripts/04_train_model.py --data-dir data/synthetic
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from drivee import db, labels, model, report, store
from drivee.cli import add_common_arguments, config_from_args


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    parser.add_argument("--rebuild", action="store_true", help="пересобрать dataset из CSV")
    args = parser.parse_args()

    cfg = config_from_args(args)
    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)

    con = db.connect(cfg)
    info = db.register_views(con, cfg)
    db.require_data(info)
    store.ensure_dataset(con, cfg, force=args.rebuild)
    db.require_columns(con, "dataset", ("status", "final_price"))
    labels.build(con, cfg)

    result = model.cleanup(model.train(con, cfg))
    (out / "model.json").write_text(
        json.dumps(result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    path = report.refresh(out)

    print(json.dumps(
        {key: value for key, value in result.items() if key != "simple_tree_rules"},
        ensure_ascii=False, indent=2, default=str,
    ))
    if result.get("simple_tree_rules"):
        print("\nПростые правила:\n" + result["simple_tree_rules"])
    print(f"\nМодель: {out / 'model.json'}")
    print(f"Отчёт:  {path}")


if __name__ == "__main__":
    main()
