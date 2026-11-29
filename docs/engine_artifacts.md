# Артефакты для Go-движка

> Генерируются `backtest/backtest_v2.py` в `data/processed/engine/`.
> Каталог в `.gitignore` (`data/`), поэтому файлы нужно передать команде Go
> или пересоздать командой из раздела «Как пересоздать».

Прогон: 29.11.2025, 5 000 смен, окна по 15 минут, holdout с 2025-12-15.
Пороги в `rule_config.json` — из этого прогона.

## Файлы

| файл | строк | что внутри |
|---|---:|---|
| `rule_config.json` | — | пороги, калибровка, политика действий |
| `zone_rate_thresholds.csv` | 8 290 | `p40`/`p60` по `(from_zone, dow, slot)` |
| `zone_idle_bids.csv` | 58 020 | простой по `(zone, dow, slot, exclude_date)` — как в backtest |
| `zone_idle_bids_avg.csv` | 24 401 | медиана по датам — fallback, если даты нет |
| `win_lookup.csv` | 48 | `P(win)` по `(source, pickup_bin, ratio_bin)` |

`dow`: 1 = понедельник … 7 = воскресенье.
`slot`: 0…95, `hour * 4 + floor(minute / 15)`.

## Важно: зоны — строки, а не числа

В данных есть зона **`other`**:

- `orders.from_zone = 'other'` — 501 заказ;
- `orders.to_zone = 'other'` — 387 заказов;
- `feed_snapshots.driver_zone = 'other'` — 9 159 снимков;
- `zone_demand.zone = 'other'` — 364 строки.

Поэтому в Go поля `from_zone`, `to_zone`, `driver_zone`, `zone` должны быть
`string`, а не `int`. Иначе `other` не распарсится.

## Формула

```text
pickup_s = clamp(128.84 + 0.143495 * pickup_m, 30, 1800)
idle_s   = lookup(to_zone, dow, slot, order_date)  // LODO, как в backtest
           или медиана по датам, если даты нет
rate     = 3600 * passenger_price
           / (pickup_s + trip_duration_s + idle_s)
```

`pickup_m` — расстояние по прямой из ленты/уведомления (не из `bids.csv`).
`idle_s` уже ограничен в `[60, 2700]` при сборке, повторно клипить не нужно.

Использовать среднее по датам **нельзя** для точного совпадения с backtest:
на смене 40792 это меняло 4 решения из 498. В Go сначала берётся строка
`zone_idle_bids.csv` для даты заказа, и только потом — `zone_idle_bids_avg.csv`.

## Правило

Основной режим (`PRICE_AND_RATE_P40`):

```text
profitable =
    recommended_price > 0
    AND passenger_price / recommended_price >= 1.0
    AND rate >= thr_p40(from_zone, dow, slot)
```

Порог по группе берётся из `zone_rate_thresholds.csv`. Если группы нет
(мало данных, зона `other`) — **глобальный fallback**:

- `p40` = 612.28 ₽/ч;
- `p60` = 714.62 ₽/ч.

Безопасный режим (`PRICE_AND_RATE_GROUP_P60`) — то же, но `thr_p60` группы.

Порядок в движке:

```text
isProfitable(order)
  -> фильтры водителя (цена, подача, исключённые зоны)
  -> дедупликация и TTL
  -> recommend
```

`announce` без `recommend` для невыгодных заказов не используем: за
невыгодный `announce` тоже штраф, а очков за ум он не даёт.

## Ставка

`rule_config.json` → `bid.policy = "passenger_price"`.
`win_lookup.csv` — если нужен `P(win)` для конкретной ставки:

```text
source:      feed | smartnotif
pickup_bin:  <3м | 3-6м | 6-10м | 10-15м | 15-30м | 30м+
ratio_bin:   ≈1.0 | 1.01-1.10 | 1.11-1.25 | ...
```

Ключ — отношение ставки к цене пассажира. Максимум ожидаемой выручки —
при `ratio ≈ 1.0`, то есть ставить по цене пассажира.

## TTL

`rule_config.json` → `notification_ttl_s = 10`.
Заказ из ленты живёт до следующего снимка ленты; уведомление — до
`sent_ts + 10 с`. Рекомендация после этого считается поздней.

## Как пересоздать

```bash
analysis/.venv/bin/python backtest/backtest_v2.py \
    --config /tmp/drivee_fast.json --shifts 5000 \
    --window-minutes 15 --delay-ms 500 --notif-ttl-s 10
```

Файлы появятся в `data/processed/engine/`.

## Оговорка про цифры

Повторный прогон даёт немного другие цифры из-за reservoir-сэмплинга смен:
в этом прогоне 12 847 окон и покрытие `price AND rate_bids p40` 38.2%
(в первом прогоне — 12 889 и 39.2%). Разброс ~1 п.п. не меняет вывод.
**Для движка источник истины — `rule_config.json` и CSV из этого каталога.**
