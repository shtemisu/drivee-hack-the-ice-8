"""Общие CLI-аргументы скриптов анализа."""

from __future__ import annotations

import argparse

from .config import load_config


def add_common_arguments(parser: argparse.ArgumentParser) -> None:
    parser.add_argument(
        "--data-dir",
        default=None,
        help="папка с CSV кейса (по умолчанию data/)",
    )
    parser.add_argument(
        "--out-dir",
        default=None,
        help="папка для артефактов (по умолчанию data/processed/)",
    )
    parser.add_argument(
        "--config",
        default=None,
        help="путь к JSON-конфигу (по умолчанию analysis/config.json)",
    )


def config_from_args(args: argparse.Namespace) -> dict:
    return load_config(path=args.config, data_dir=args.data_dir, out_dir=args.out_dir)
