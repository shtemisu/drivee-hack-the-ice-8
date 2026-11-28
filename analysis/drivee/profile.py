"""Профилирование данных: объёмы, пропуски, дубли, перечисления, выбросы.

Запуск до любых выводов: если в CSV что-то не так, это должно всплыть здесь,
а не в виде странных цифр в правиле.
"""

from __future__ import annotations

import duckdb

from .schema import ENUMS, KEY_COLUMNS, TABLES


def run(con: duckdb.DuckDBPyConnection, info: dict) -> dict:
    result: dict = {"tables": {}, "warnings": [], "duplicates": {}, "enums": {}, "ranges": {}}

    for name, spec in TABLES.items():
        if name not in info["present"]:
            continue
        rows = con.execute(f'SELECT count(*) FROM "{name}"').fetchone()[0]
        counts = con.execute(
            "SELECT " + ", ".join(f'count("{column}")' for column in spec.columns)
            + f' FROM "{name}"'
        ).fetchone()

        columns = {}
        for column, non_null in zip(spec.columns, counts):
            nulls = int(rows) - int(non_null or 0)
            columns[column] = {
                "nulls": nulls,
                "null_share": round(nulls / rows, 4) if rows else None,
            }

        result["tables"][name] = {
            "rows": int(rows),
            "columns": columns,
            "path": info["present"][name]["path"],
            "absent_columns": info["present"][name]["absent_columns"],
        }

        absent = info["present"][name]["absent_columns"]
        if absent:
            result["warnings"].append(
                f"{name}: нет колонок {absent} — это нормально только для финального куска"
            )

        keys = KEY_COLUMNS.get(name)
        if keys and rows:
            key_sql = ", ".join(f'"{key}"' for key in keys)
            duplicate_rows = con.execute(
                f'SELECT count(*) FROM (SELECT {key_sql} FROM "{name}" '
                "GROUP BY ALL HAVING count(*) > 1)"
            ).fetchone()[0]
            result["duplicates"][name] = int(duplicate_rows)
            if duplicate_rows:
                result["warnings"].append(
                    f"{name}: {duplicate_rows} составных ключей {keys} встречаются больше раза"
                )

    # Перечисления
    for expression, allowed in ENUMS.items():
        table, column = expression.split(".")
        if table not in info["present"]:
            continue
        try:
            rows = con.execute(
                f'SELECT "{column}", count(*) FROM "{table}" GROUP BY 1 ORDER BY 2 DESC'
            ).fetchall()
        except Exception:  # noqa: BLE001 — например, колонки нет
            continue
        result["enums"][expression] = {str(value): int(count) for value, count in rows}
        unknown = [value for value, _ in rows if value is not None and str(value) not in allowed]
        if unknown:
            result["warnings"].append(f"{expression}: неожиданные значения {unknown}")

    # Диапазоны времени и цен
    if "orders" in info["present"]:
        row = con.execute(
            "SELECT min(created_ts), max(created_ts), min(passenger_price), "
            "max(passenger_price), min(trip_distance_m), max(trip_distance_m), "
            "min(trip_duration_s), max(trip_duration_s) FROM orders"
        ).fetchone()
        result["ranges"]["orders"] = {
            "created_ts": [str(row[0]), str(row[1])],
            "passenger_price": [row[2], row[3]],
            "trip_distance_m": [row[4], row[5]],
            "trip_duration_s": [row[6], row[7]],
        }

    # Длина параллельных списков в ленте
    if "feed_snapshots" in info["present"]:
        mismatch = con.execute(
            """
SELECT count(*) FROM feed_snapshots
WHERE order_ids IS NOT NULL
  AND len(string_split(order_ids, ';')) <> len(string_split(coalesce(pickup_m, ''), ';'))
"""
        ).fetchone()[0]
        result["feed_list_mismatches"] = int(mismatch)
        if mismatch:
            result["warnings"].append(
                f"feed_snapshots: {mismatch} строк с разной длиной order_ids и pickup_m"
            )

        empty = con.execute(
            "SELECT count(*) FROM feed_snapshots WHERE order_ids IS NULL OR order_ids = ''"
        ).fetchone()[0]
        result["feed_empty_snapshots"] = int(empty)

    # Базовые проверки, которые ломают расчёт rate
    if "orders" in info["present"]:
        row = con.execute(
            """
SELECT
  count(*) FILTER (WHERE status = 'done'),
  count(*) FILTER (WHERE status = 'cancel'),
  count(*) FILTER (WHERE status IS NULL),
  count(*) FILTER (WHERE trip_duration_s < 60),
  count(*) FILTER (WHERE trip_duration_s > 10800),
  count(*) FILTER (WHERE trip_distance_m > 100000)
FROM orders
"""
        ).fetchone()
        result["orders_checks"] = {
            "done": int(row[0] or 0),
            "cancel": int(row[1] or 0),
            "status_null": int(row[2] or 0),
            "shorter_than_1min": int(row[3] or 0),
            "longer_than_3h": int(row[4] or 0),
            "longer_than_100km": int(row[5] or 0),
        }
        if row[2]:
            result["warnings"].append(
                f"orders: {row[2]} строк без status — похоже на финальный кусок, "
                "для обучения он не годится"
            )

    return result


def save(profile: dict, path) -> None:
    import json
    from pathlib import Path

    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(profile, ensure_ascii=False, indent=2, default=str), encoding="utf-8")
