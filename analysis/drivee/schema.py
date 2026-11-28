"""Схема CSV-файлов кейса (PLAN.md, раздел 4).

Каждая таблица описана словарём ``column -> duckdb_type``. Порядок колонок
фиксирован: он же используется при чтении и в ``SELECT *``.

Часть колонок в финальном куске смены отсутствует (PLAN.md 4.6):
    orders.status, orders.final_price, orders.cancel_ts,
    smart_notifications.reaction_ts, smart_notifications.status.
Поэтому ``db.register_views`` подставляет NULL для отсутствующих колонок,
а не падает.
"""

from __future__ import annotations

from dataclasses import dataclass, field


@dataclass(frozen=True)
class TableSpec:
    name: str
    columns: dict[str, str]
    required: bool = True
    # Колонки, которых может не быть в финальном куске
    optional: frozenset[str] = field(default_factory=frozenset)


TABLES: dict[str, TableSpec] = {
    "shifts": TableSpec(
        name="shifts",
        columns={
            "shift_id": "VARCHAR",
            "driver_id": "VARCHAR",
            "shift_start": "TIMESTAMP",
            "shift_end": "TIMESTAMP",
            "rides": "INTEGER",
            "earnings": "DOUBLE",
        },
    ),
    "feed_snapshots": TableSpec(
        name="feed_snapshots",
        columns={
            "shift_id": "VARCHAR",
            "driver_id": "VARCHAR",
            "ts": "TIMESTAMP",
            "driver_zone": "VARCHAR",
            "radius_m": "INTEGER",
            "order_ids": "VARCHAR",  # список через ';'
            "pickup_m": "VARCHAR",  # список через ';', по прямой
        },
    ),
    "smart_notifications": TableSpec(
        name="smart_notifications",
        columns={
            "shift_id": "VARCHAR",
            "driver_id": "VARCHAR",
            "order_id": "VARCHAR",
            "sent_ts": "TIMESTAMP",
            "reaction_ts": "TIMESTAMP",
            "status": "VARCHAR",
            "driver_zone": "VARCHAR",
            "price": "DOUBLE",
            "pickup_m": "INTEGER",  # по прямой
            "wave": "VARCHAR",  # тип не документирован -> читаем строкой
        },
        optional=frozenset({"reaction_ts", "status"}),
    ),
    "orders": TableSpec(
        name="orders",
        columns={
            "order_id": "VARCHAR",
            "created_ts": "TIMESTAMP",
            "from_zone": "VARCHAR",
            "to_zone": "VARCHAR",
            "trip_distance_m": "INTEGER",
            "trip_duration_s": "INTEGER",
            "passenger_price": "DOUBLE",
            "recommended_price": "DOUBLE",
            "status": "VARCHAR",
            "final_price": "DOUBLE",
            "cancel_ts": "TIMESTAMP",
        },
        optional=frozenset({"status", "final_price", "cancel_ts"}),
    ),
    "bids": TableSpec(
        name="bids",
        columns={
            "order_id": "VARCHAR",
            "driver_id": "VARCHAR",
            "shift_id": "VARCHAR",
            "bid_ts": "TIMESTAMP",
            "source": "VARCHAR",
            "bid_price": "DOUBLE",
            "pickup_m": "INTEGER",  # по дорогам
            "pickup_s": "INTEGER",  # фактическое время до подачи
            "outcome": "VARCHAR",
            "accept_ts": "TIMESTAMP",
            "done_ts": "TIMESTAMP",
        },
    ),
    "zone_demand": TableSpec(
        name="zone_demand",
        columns={
            "zone": "VARCHAR",
            "slot_start": "TIMESTAMP",
            "orders": "INTEGER",
            "rides": "INTEGER",
            "cancelled_no_driver": "INTEGER",
            "avg_passenger_price": "DOUBLE",
            "drivers_in_feed": "INTEGER",
            "drivers_with_bids": "INTEGER",
        },
    ),
    "zone_distances": TableSpec(
        name="zone_distances",
        columns={
            "zone_a": "VARCHAR",
            "zone_b": "VARCHAR",
            "distance_km": "DOUBLE",
        },
        required=False,
    ),
}

# Минимальный набор, без которого нельзя посчитать «выгодность»
PROFIT_REQUIRED = ("orders", "feed_snapshots", "zone_demand")

# Значения перечислений из раздела 4 — для валидации в профилировании
ENUMS = {
    "smart_notifications.status": {"accept", "decline", "forward", "acceptFailed"},
    "bids.source": {"feed", "smartnotif"},
    "bids.outcome": {"done", "decline", "outbid", "withdrawn", "cancel"},
    "orders.status": {"done", "cancel"},
}

KEY_COLUMNS = {
    "orders": ("order_id",),
    "bids": ("order_id", "driver_id", "shift_id", "bid_ts"),
    "feed_snapshots": ("shift_id", "ts"),
    "smart_notifications": ("shift_id", "order_id", "sent_ts"),
    "shifts": ("shift_id",),
    "zone_demand": ("zone", "slot_start"),
}
