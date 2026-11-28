#!/usr/bin/env python3
"""Шаг 3: лейблы и сравнение правил.

    python analysis/scripts/03_labels_and_rules.py --data-dir data/synthetic

Нужен полный набор полей: status/final_price в orders и outcome в bids.
Финальный кусок смены для этого не подходит.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from drivee import db, labels, report, rules, store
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
    source = store.ensure_dataset(con, cfg, force=args.rebuild)
    db.require_columns(con, "dataset", ("status", "final_price"))

    labels_result = labels.build(con, cfg)
    rules_result = rules.run(con, cfg)

    (out / "labels.json").write_text(
        json.dumps(labels_result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    (out / "rules.json").write_text(
        json.dumps(rules_result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    path = report.refresh(out)

    print(json.dumps(
        {"dataset_source": source["source"], "labels": labels_result["stats"],
         "rule_best": (rules_result.get("best") or {}).get("name")},
        ensure_ascii=False, indent=2, default=str,
    ))
    print(f"\nЛейблы: {out / 'labels.json'}")
    print(f"Правила: {out / 'rules.json'}")
    print(f"Отчёт:   {path}")


if __name__ == "__main__":
    main()
