"""Извлечение «экспозиций» заказа: водитель видел заказ в момент t.

Лента хранит снимки, а не события (PLAN.md 4.1): новая строка только при
изменении состава. Поэтому одна и та же пара (shift_id, order_id) встречается
во многих снимках. Нам нужна первая встреча — момент, когда движок мог
принять решение.

Ключевой приём — diff ленты (PLAN.md, этап 3): вместо разворачивания всех
снимков (15.8 млн × ~14 заказов = ~220 млн строк) сравниваем снимок с
предыдущим и разворачиваем только **новые** order_id. Это сокращает объём в
~20 раз и делает сборку датасета в разы быстрее.

Единица наблюдения (exposure):
    (shift_id, driver_id, order_id) -> first_seen_ts, pickup_m_direct, source

Строятся таблицы:
    feed_states     — снимки с распарсенными списками и предыдущим снимком
    feed_new        — только новые заказы каждого снимка (diff)
    feed_first      — первая встреча по каждому (shift, order)
    notif_first     — первая встреча из смарт-уведомлений
    order_exposures — объединение источников по (shift, driver, order)
"""

from __future__ import annotations

import duckdb


# 1. Парсим списки один раз и подтягиваем предыдущий снимок той же смены.
#    Пустые снимки отбрасываем: пока строки нет, лента не менялась.
FEED_STATES_SQL = """
CREATE OR REPLACE TABLE feed_states AS
SELECT
    shift_id,
    driver_id,
    ts,
    string_split(order_ids, ';') AS ids,
    string_split(coalesce(pickup_m, ''), ';') AS pks,
    lag(string_split(order_ids, ';')) OVER (
        PARTITION BY shift_id ORDER BY ts
    ) AS prev_ids
FROM feed_snapshots
WHERE ts IS NOT NULL
  AND order_ids IS NOT NULL
  AND order_ids <> ''
"""


# 2. Diff: оставляем только order_id, которых не было в предыдущем снимке.
#    pickup_m — параллельный список, поэтому фильтруем пары (id, pickup)
#    вместе: struct_pack + list_filter.
FEED_NEW_SQL = """
CREATE OR REPLACE TABLE feed_new AS
SELECT
    shift_id,
    driver_id,
    ts,
    trim(p.id) AS order_id,
    TRY_CAST(trim(p.pk) AS INTEGER) AS pickup_m_direct
FROM (
    SELECT
        shift_id,
        driver_id,
        ts,
        list_filter(
            list_transform(
                range(1, len(ids) + 1),
                lambda i: struct_pack(
                    id := ids[i],
                    pk := CASE WHEN i <= len(pks) THEN pks[i] ELSE NULL END
                )
            ),
            lambda s: s.id <> ''
                  AND NOT coalesce(list_contains(prev_ids, s.id), false)
        ) AS new_pairs
    FROM feed_states
), unnest(new_pairs) AS t(p)
WHERE trim(p.id) <> ''
"""


FEED_FIRST_SQL = """
CREATE OR REPLACE TABLE feed_first AS
SELECT
    shift_id,
    driver_id,
    order_id,
    min(ts) AS seen_ts,
    arg_min(pickup_m_direct, ts) AS pickup_m_direct
FROM feed_new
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
    arg_min(pickup_m, sent_ts) AS pickup_m_direct,
    -- wave — номер волны уведомления; в CSV хранится числом, читаем как VARCHAR
    arg_min(TRY_CAST(wave AS INTEGER), sent_ts) AS wave_num
FROM smart_notifications
WHERE order_id IS NOT NULL AND order_id <> '' AND sent_ts IS NOT NULL
GROUP BY ALL
"""


# Слияние источников: если заказ пришел и в ленту, и в уведомление —
# берем более раннее появление (в проде то же делает дедупликация в Redis).
EXPOSURES_SQL = """
CREATE OR REPLACE TABLE order_exposures AS
WITH unified AS (
    SELECT shift_id, driver_id, order_id, seen_ts, pickup_m_direct,
           CAST(NULL AS INTEGER) AS wave_num, 'feed' AS source
    FROM feed_first
    UNION ALL
    SELECT shift_id, driver_id, order_id, seen_ts, pickup_m_direct,
           wave_num, 'smartnotif' AS source
    FROM notif_first
)
SELECT
    shift_id,
    driver_id,
    order_id,
    min(seen_ts) AS first_seen_ts,
    arg_min(pickup_m_direct, seen_ts) AS pickup_m_direct,
    arg_min(wave_num, seen_ts) AS wave_num,
    arg_min(source, seen_ts) AS source
FROM unified
GROUP BY ALL
"""


def build(con: duckdb.DuckDBPyConnection) -> None:
    """Создает feed_states, feed_new, feed_first, notif_first, order_exposures."""
    for statement in (
        FEED_STATES_SQL,
        FEED_NEW_SQL,
        FEED_FIRST_SQL,
        NOTIF_FIRST_SQL,
        EXPOSURES_SQL,
    ):
        con.execute(statement)
