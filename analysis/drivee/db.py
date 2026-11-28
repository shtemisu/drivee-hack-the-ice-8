"""Подключение DuckDB и регистрация CSV кейса как представлений.

Данные читаются напрямую из CSV (PLAN.md, этап 1). Каждый файл превращается в
VIEW с фиксированными типами. Если файла нет — поднимаем понятную ошибку со
списком отсутствующих файлов.
"""

from __future__ import annotations

import csv
import json
from pathlib import Path

import duckdb

from .schema import TABLES, TableSpec

# Где искать CSV внутри data_dir
_SUBDIRS = ("", "raw", "csv", "case")


def connect(cfg: dict) -> duckdb.DuckDBPyConnection:
    con = duckdb.connect()
    threads = int(cfg["duckdb"]["threads"])
    if threads > 0:
        con.execute(f"SET threads = {threads}")
    memory = cfg["duckdb"].get("memory_limit")
    if memory:
        con.execute(f"SET memory_limit = '{memory}'")
    temp_directory = cfg["duckdb"].get("temp_directory")
    if temp_directory:
        temp_path = Path(temp_directory)
        if not temp_path.is_absolute():
            temp_path = Path(cfg["_root"]) / temp_path
        temp_path.mkdir(parents=True, exist_ok=True)
        con.execute(f"SET temp_directory = '{str(temp_path).replace(chr(39), chr(39) * 2)}'")
    con.execute("SET preserve_insertion_order = false")
    return con


def read_header(path: Path) -> list[str]:
    """Читает только заголовок CSV (дешево даже для 1.7 млн строк)."""
    with open(path, "r", encoding="utf-8-sig", newline="") as fh:
        return next(csv.reader(fh), [])


def table_path(cfg: dict, name: str) -> Path | None:
    base = Path(cfg["_data_dir"])
    for sub in _SUBDIRS:
        candidate = base / sub / f"{name}.csv" if sub else base / f"{name}.csv"
        if candidate.exists():
            return candidate
    return None


def _csv_reader_sql(path: Path) -> str:
    """read_csv с явными параметрами диалекта: без автоугадывания типов."""
    sql_path = str(path).replace("'", "''")
    return (
        f"read_csv('{sql_path}', header=true, all_varchar=true, "
        f"delim=',', quote='\"', escape='\"', nullstr=[''])"
    )


def register_views(con: duckdb.DuckDBPyConnection, cfg: dict) -> dict:
    """Создает VIEW на каждый найденный CSV. Возвращает описание данных."""
    info: dict[str, dict] = {"present": {}, "missing": [], "extra_columns": {}}

    for name, spec in TABLES.items():
        path = table_path(cfg, name)
        if path is None:
            if spec.required:
                info["missing"].append(name)
            continue

        header = read_header(path)
        header_norm = {column.strip().lstrip("﻿"): column for column in header}

        select_parts: list[str] = []
        present_columns: list[str] = []
        for column, duck_type in spec.columns.items():
            source = header_norm.get(column)
            if source is not None:
                # trim: в CSV бывают пробелы вокруг значений
                select_parts.append(f'CAST(trim("{source}") AS {duck_type}) AS "{column}"')
                present_columns.append(column)
            else:
                select_parts.append(f'CAST(NULL AS {duck_type}) AS "{column}"')

        extra = [column for column in header if column.strip().lstrip("﻿") not in spec.columns]
        if extra:
            info["extra_columns"][name] = extra

        con.execute(
            f'CREATE OR REPLACE VIEW "{name}" AS '
            f'SELECT {", ".join(select_parts)} FROM {_csv_reader_sql(path)}'
        )
        info["present"][name] = {
            "path": str(path),
            "columns": present_columns,
            # NULL-заглушки = колонки, которых нет в файле (финальный кусок)
            "absent_columns": [c for c in spec.columns if c not in present_columns],
        }

    return info


def require_data(info: dict, names: tuple[str, ...] | None = None) -> None:
    """Падает с понятным сообщением, если нет нужных CSV."""
    missing = list(info["missing"])
    if names is not None:
        missing = [name for name in missing if name in names] or []
    if missing:
        files = ", ".join(f"{name}.csv" for name in missing)
        raise FileNotFoundError(
            "Не найдены CSV кейса: "
            f"{files}. Положите их в data/ (или data/raw/) либо укажите --data-dir. "
            "Для проверки кода без данных: python analysis/scripts/make_synthetic.py"
        )


def require_columns(con: duckdb.DuckDBPyConnection, table: str, columns: tuple[str, ...]) -> None:
    """Проверяет, что после регистрации в таблице реально есть значения (не все NULL)."""
    present = [row[0] for row in con.execute(f'DESCRIBE "{table}"').fetchall()]
    absent = [column for column in columns if column not in present]
    if absent:
        raise ValueError(f"В таблице {table} нет колонок: {absent}")
    for column in columns:
        non_null = con.execute(
            f'SELECT count(*) FROM "{table}" WHERE "{column}" IS NOT NULL'
        ).fetchone()[0]
        if non_null == 0:
            raise ValueError(
                f"Колонка {table}.{column} пуста. "
                "Похоже, подан финальный кусок смены без исходов — "
                "для обучения нужен полный набор."
            )


def create_table(con: duckdb.DuckDBPyConnection, name: str, sql: str) -> None:
    con.execute(f'CREATE OR REPLACE TABLE "{name}" AS {sql}')


def table_exists(con: duckdb.DuckDBPyConnection, name: str) -> bool:
    result = con.execute(
        "SELECT count(*) FROM information_schema.tables WHERE table_name = ?", [name]
    ).fetchone()[0]
    return result > 0


def query_df(con: duckdb.DuckDBPyConnection, sql: str):
    return con.execute(sql).df()


def write_parquet(con: duckdb.DuckDBPyConnection, table: str, path: Path) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    safe = str(path).replace("'", "''")
    con.execute(f'COPY "{table}" TO \'{safe}\' (FORMAT PARQUET, COMPRESSION ZSTD)')


def write_csv(con: duckdb.DuckDBPyConnection, table: str, path: Path) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    safe = str(path).replace("'", "''")
    con.execute(f'COPY "{table}" TO \'{safe}\' (FORMAT CSV, HEADER true)')


def save_info(info: dict, path: Path) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(info, fh, ensure_ascii=False, indent=2, default=str)
