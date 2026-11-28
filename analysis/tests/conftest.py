"""Общие фикстуры тестов: пути импорта и синтетический датасет."""

from __future__ import annotations

import sys
from pathlib import Path

import pytest

ANALYSIS_DIR = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ANALYSIS_DIR))
sys.path.insert(0, str(ANALYSIS_DIR / "scripts"))

from drivee import pipeline  # noqa: E402
from drivee.config import load_config  # noqa: E402

import make_synthetic  # noqa: E402


@pytest.fixture(scope="module")
def synth(tmp_path_factory) -> Path:
    data = tmp_path_factory.mktemp("synthetic") / "data"
    make_synthetic.generate(data, seed=3, days=6, drivers=12, orders_per_day=70)
    return data


@pytest.fixture(scope="module")
def built(synth: Path, tmp_path_factory):
    cfg = load_config(data_dir=synth, out_dir=tmp_path_factory.mktemp("out"))
    con, info = pipeline.open_data(cfg)
    result = pipeline.build_core(con, cfg)
    return con, cfg, info, result
