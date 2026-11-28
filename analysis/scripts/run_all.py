#!/usr/bin/env python3
"""Весь этап 1 одной командой: профиль -> датасет -> лейблы -> правила -> модель.

    python analysis/scripts/run_all.py --data-dir data --out-dir data/processed

Строит всё в одном процессе (CSV читаются один раз на таблицу).
"""

from __future__ import annotations

import argparse
import json
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from drivee import db, labels, model, pipeline, profile, report, rules, store
from drivee.cli import add_common_arguments, config_from_args


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_arguments(parser)
    parser.add_argument("--rebuild", action="store_true", help="пересобрать dataset из CSV")
    parser.add_argument("--skip-model", action="store_true", help="без LightGBM (быстрее)")
    args = parser.parse_args()

    cfg = config_from_args(args)
    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)
    started = time.time()

    con, info = pipeline.open_data(cfg)

    print("[1/4] профиль...")
    profile_result = profile.run(con, info)
    profile.save(profile_result, out / "profile.json")

    print("[2/4] сборка датасета...")
    source = store.ensure_dataset(con, cfg, force=args.rebuild)
    build_summary = {
        "dataset_source": source["source"],
        "calibration": source["calibration"],
        "dataset": db.query_df(con, "SELECT count(*) AS rows FROM dataset").to_dict("records"),
    }
    (out / "build_summary.json").write_text(
        json.dumps(build_summary, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    db.require_columns(con, "dataset", ("status", "final_price"))

    print("[3/4] лейблы и правила...")
    labels_result = labels.build(con, cfg)
    (out / "labels.json").write_text(
        json.dumps(labels_result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )
    rules_result = rules.run(con, cfg)
    (out / "rules.json").write_text(
        json.dumps(rules_result, ensure_ascii=False, indent=2, default=str), encoding="utf-8"
    )

    model_result = None
    if not args.skip_model:
        print("[4/4] модель...")
        model_result = model.cleanup(model.train(con, cfg))
        (out / "model.json").write_text(
            json.dumps(model_result, ensure_ascii=False, indent=2, default=str),
            encoding="utf-8",
        )
    else:
        print("[4/4] модель пропущена")

    path = report.refresh(out)

    print("\n=== Итог ===")
    print(json.dumps(
        {
            "rows": build_summary["dataset"][0]["rows"],
            "calibration": {
                key: (source["calibration"] or {}).get(key)
                for key in ("fallback", "intercept_s", "slope_s_per_m", "r2", "samples")
            },
            "labels": labels_result["stats"],
            "best_rule": (rules_result.get("best") or {}).get("name"),
            "best_rule_test": (rules_result.get("best") or {}).get("test"),
            "model": None if model_result is None else {
                key: model_result.get(key)
                for key in ("skipped", "backend", "auc_test", "chosen_threshold")
            },
            "seconds": round(time.time() - started, 1),
        },
        ensure_ascii=False,
        indent=2,
        default=str,
    ))
    print(f"\nОтчёт: {path}")


if __name__ == "__main__":
    main()
