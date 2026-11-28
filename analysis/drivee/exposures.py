"""Извлечение «экспозиций» заказа: водитель видел заказ в момент t.

Лента хранит снимки, а не события (PLAN.md 4.1): новая строка только при
изменении состава. Поэтому одна и та же пара (shift_id, order_id) встречается
во многих снимках. Нам нужна первая встреча — момент, когда движок мог
принять решение.

Единица наблюдения (exposure):
    (shift_id, driver_id, order_id) -> first_seen_ts, pickup_m_direct, source

Строятся две таблицы-источника:
    feed_presence   — все появления заказа в ленте (нужно для ASOF JOIN в калибровке)
    order_exposures — первая встреча по каждому (shift, order)
"""

from __future__ import annotations

import duckdb


# order_ids и pickup_m — параллельные списки через ';' (PLAN.md, раздел 4).
# Разворачиваем по индексу; guard r.i <= len(pickup_m) защищает от битых строк,
# где списки разной длины.
FEED_PRESENCE_SQL = """
CREATE OR REPLACE TABLE feed_presence AS
SELECT
    fs.shift_id,
    fs.driver_id,
    fs.ts,
    trim(string_split(fs.order_ids, ';')[r.i]) AS order_id,
    TRY_CAST(trim(string_split(fs.pickup_m, ';')[r.i]) AS INTEGER) AS pickup_m_direct
FROM feed_snapshots AS fs,
     range(1, len(string_split(fs.order_ids, ';')) + 1) AS r(i)
WHERE fs.order_ids IS NOT NULL
  AND fs.order_ids <> ''
  AND fs.ts IS NOT NULL
  AND r.i <= len(string_split(fs.pickup_m, ';'))
"""

FEED_FIRST_SQL = """
CREATE OR REPLACE TABLE feed_first AS
SELECT
    shift_id,
    driver_id,
    order_id,
    min(ts) AS seen_ts,
    arg_min(pickup_m_direct, ts) AS pickup_m_direct
FROM feed_presence
WHERE order_id IS NOT NULL AND order_id <> ''
GROUP BY ALL
"""

NOTIF_FIRST_SQL = """
CREATE OR REPLACE TABLE notif_first AS
SELECT
    shift_id,
    driver_id,
    order_id,
    min(sent_ts) AS seen_ts,
    arg_min(pickup_m, sent_ts) AS pickup_m_direct
FROM smart_notifications
WHERE order_id IS NOT NULL AND order_id <> '' AND sent_ts IS NOT NULL
GROUP BY ALL
"""

# Слияние источников: если заказ пришел и в ленту, и в уведомление —
# берем более раннее появление (в проде то же делает дедупликация в Redis).
EXPOSURES_SQL = """
CREATE OR REPLACE TABLE order_exposures AS
WITH unified AS (
    SELECT shift_id, driver_id, order_id, seen_ts, pickup_m_direct, 'feed' AS source
    FROM feed_first
    UNION ALL
    SELECT shift_id, driver_id, order_id, seen_ts, pickup_m_direct, 'smartnotif' AS source
    FROM notif_first
)
SELECT
    shift_id,
    driver_id,
    order_id,
    min(seen_ts) AS first_seen_ts,
    arg_min(pickup_m_direct, seen_ts) AS pickup_m_direct,
    arg_min(source, seen_ts) AS source
FROM unified
GROUP BY ALL
"""


def build(con: duckdb.DuckDBPyConnection) -> None:
    """Создает feed_presence, feed_first, notif_first, order_exposures."""
    for statement in (FEED_PRESENCE_SQL, FEED_FIRST_SQL, NOTIF_FIRST_SQL, EXPOSURES_SQL):
        con.execute(statement)
