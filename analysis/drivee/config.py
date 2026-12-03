"""Конфигурация анализа.

Значения по умолчанию продублированы в ``analysis/config.json`` — правьте JSON,
а не код. Приоритет: CLI-флаги > JSON-файл > DEFAULTS ниже.

Все пути в конфиге задаются относительно корня репозитория (или DRIVEE_ROOT).
"""

from __future__ import annotations

import copy
import json
import os
from pathlib import Path

# analysis/drivee/config.py -> analysis/drivee -> analysis -> <repo root>
REPO_ROOT = Path(os.environ.get("DRIVEE_ROOT", Path(__file__).resolve().parents[2]))

DEFAULTS: dict = {
    "data_dir": "data",
    "out_dir": "data/processed",
    "duckdb": {
        # На машине 3.5 ГБ RAM: лимит ниже физического, остальное — в temp_directory.
        "threads": 6,
        "memory_limit": "1200MB",
        "temp_directory": "data/processed/.duckdb_tmp",
    },
    "cleaning": {
        # Выбросы (PLAN.md, раздел 4, п.4): короче минуты, дольше нескольких часов,
        # длиннее 100 км. Такие строки не удаляем, а помечаем is_outlier.
        "min_trip_duration_s": 60,
        "max_trip_duration_s": 10800,  # 3 часа
        "min_trip_distance_m": 0,
        "max_trip_distance_m": 100000,
        "min_price": 1.0,
        # Пересоздание заказа: та же (зона, зона, цена, путь) в пределах окна
        "recreation_window_s": 900,
        "recreation_include_distance": True,
    },
    "calibration": {
        # Ограничения на сэмплы регрессии pickup_s ~ pickup_m
        "min_pickup_s": 30,
        "max_pickup_s": 3600,
        "max_pickup_m": 30000,
        "max_snapshot_age_s": 1800,
        "min_samples": 100,
        # Для калибровки берём выборку ставок, чтобы не джойнить всю ленту
        "max_bid_samples": 100000,
        # Запасные коэффициенты, если данных для калибровки не хватило:
        # 120 с на маневры + ~22.5 км/ч по прямой до подачи
        "default_intercept_s": 120.0,
        "default_slope_s_per_m": 0.16,
        # Клип при применении
        "min_apply_s": 30.0,
        "max_apply_s": 1800.0,
    },
    "baseline": {
        "slot_minutes": 15,
        # Ожидаемый простой после высадки, секунды
        "min_idle_s": 60.0,
        "max_idle_s": 2700.0,
        # "orders" | "orders_plus_cancelled" — что считать спросом в слоте
        "demand_mode": "orders",
        # Кого считать конкурентами за заказ:
        #   "feed"  — drivers_in_feed (у кого зона была в ленте);
        #   "bids"  — drivers_with_bids (кто реально ставил);
        #   "blend" — смесь с весом idle_blend_feed_weight для feed.
        "idle_driver_mode": "bids",
        "idle_blend_feed_weight": 0.5,
        # Группы фолбэка — от точной к грубой
        "min_group_days": 3,
    },
    "reference": {
        # Медианы «цена за км/мин» по (зона, слот), считаются leave-one-date-out
        "min_group_rows": 10,
    },
    "dataset": {
        # Максимум строк при загрузке dataset.parquet для лейблов/модели.
        # 0 = все строки. На 49 млн экспозиций имеет смысл 5–10 млн.
        "max_rows": 0,
    },
    "features": {
        # Если trip_duration_s нет — оценка по расстоянию и этой скорости
        "trip_fallback_speed_kmh": 25.0,
        # Минимальная длина поездки для отношения «подача / поездка»
        "min_trip_distance_m": 100.0,
        # Запасной простой, если базовой линии по зоне нет
        "default_idle_s": 900.0,
    },
    "experienced": {
        # Профиль «опытного» водителя: earnings / длительность смены
        "min_shift_hours": 2.0,
        "max_shift_hours": 16.0,
        "min_rides_per_shift": 1,
        "min_shifts": 3,
        "quantile": 0.80,
    },
    "rule": {
        # Гипотеза-правило: rate в верхних (1 - quantile) по группе
        "group": ["from_zone", "dow", "slot"],
        "quantile": 0.60,
        "min_group_rows": 30,
        # Верхняя граница для доли поездок, которые правило объявляет выгодными
        "max_positive_share": 0.60,
    },
    "model": {
        "train_frac": 0.70,
        # Доля train-дней для внутренней валидации при выборе порога
        "val_frac": 0.20,
        "min_train_rows": 200,
        # Потолок строк для обучения: 16M экспозиций в pandas не влезают в 3.5 ГБ
        "max_rows": 500000,
        "use_lightgbm": True,
        "num_leaves": 31,
        "learning_rate": 0.05,
        "n_estimators": 400,
        "min_child_samples": 30,
        "tree_max_depth": 3,
    },
    "evaluation": {
        # Оценка правил/модели на последних днях выборки (holdout by time)
        "holdout_days": 7,
    },
}


def _deep_merge(base: dict, override: dict) -> dict:
    """Рекурсивно накладывает override на копию base."""
    result = copy.deepcopy(base)
    for key, value in (override or {}).items():
        if isinstance(value, dict) and isinstance(result.get(key), dict):
            result[key] = _deep_merge(result[key], value)
        else:
            result[key] = copy.deepcopy(value)
    return result


def load_config(
    path: str | Path | None = None,
    data_dir: str | Path | None = None,
    out_dir: str | Path | None = None,
    overrides: dict | None = None,
) -> dict:
    """Загружает конфиг. Пути ``data_dir``/``out_dir`` становятся абсолютными."""
    cfg = copy.deepcopy(DEFAULTS)

    cfg_path = Path(path) if path else REPO_ROOT / "analysis" / "config.json"
    if cfg_path.exists():
        with open(cfg_path, "r", encoding="utf-8") as fh:
            cfg = _deep_merge(cfg, json.load(fh))

    if overrides:
        cfg = _deep_merge(cfg, overrides)

    if data_dir is not None:
        cfg["data_dir"] = str(data_dir)
    if out_dir is not None:
        cfg["out_dir"] = str(out_dir)

    root = REPO_ROOT
    data_path = Path(cfg["data_dir"])
    out_path = Path(cfg["out_dir"])
    cfg["_root"] = root
    cfg["_data_dir"] = data_path if data_path.is_absolute() else root / data_path
    cfg["_out_dir"] = out_path if out_path.is_absolute() else root / out_path
    cfg["_slot_minutes"] = int(cfg["baseline"]["slot_minutes"])
    if cfg["_slot_minutes"] != 15:
        raise ValueError("Пока поддерживается только 15-минутный слот (slot_minutes=15)")
    return cfg


def ensure_out_dir(cfg: dict) -> Path:
    out = Path(cfg["_out_dir"])
    out.mkdir(parents=True, exist_ok=True)
    return out


def save_json(obj, path: str | Path) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(obj, fh, ensure_ascii=False, indent=2, default=str)
