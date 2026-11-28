# Определение «выгодного» заказа

> **Статус: ожидает реальных CSV.** Формула и методика зафиксированы, числа
> (пороги, метрики) заполняются после первого прогона `analysis/scripts/run_all.py`
> на данных кейса. Сырые цифры — в `data/processed/eda_report.md`.

## 1. Метрика

```
rate = price / (время_подачи + время_поездки + ожидаемый_простой_после_высадки)
```

В ₽/час:

```
rate_expected_per_hour = 3600 * passenger_price
                       / (pickup_s_cal + trip_duration_s_eff + idle_s)
```

| слагаемое | как считается | источник |
|---|---|---|
| `pickup_s_cal` | `intercept + slope * pickup_m_direct`, клип `[30, 1800]` с | регрессия `pickup_s ~ pickup_m_direct` по `bids` ⨝ снимки ленты |
| `trip_duration_s_eff` | `trip_duration_s`, иначе `trip_distance_m / 25 км/ч` | `orders` |
| `idle_s` | `900 * drivers_in_feed / max(orders, 1)`, клип `[60, 2700]` | `zone_demand(to_zone, dow, slot)`, leave-one-date-out |

Для обучения порога используется `passenger_price` (предложение пассажира),
а не `final_price`: движок в момент решения цену поездки не знает.
`rate_realized_per_hour` (с `final_price`) остаётся в датасете только для
диагностики.

## 2. Лейблы

Основной — **«подражание опытным»** (PLAN.md 7.3.2):

1. Опытный водитель = верхние 20% по медианному `earnings / часы смены`
   (≥ 3 смены, 2–16 ч, ≥ 1 поездка).
2. `label_experienced = 1` ⇔ заказ есть в `bids` с `outcome = 'done'` у
   опытного водителя.

Вспомогательный — **правило-гипотеза** (7.3.1): `rate_expected_per_hour`
в верхних 40% по группе `(from_zone, dow, slot)`, порог — только по train-дням
и только по выполненным заказам.

## 3. Выбранное правило

> Заполнить после прогона: имя правила, SQL-выражение, порог.

```sql
-- кандидат: rate_expected_per_hour >= rate_threshold
-- (порог по (from_zone, dow, slot) из train)
```

## 4. Качество на исторической выборке

> Заполнить после прогона.

| правило | precision | recall | F1 | объявлено | покрытие |
|---|---|---|---|---|---|
| | | | | | |

Порог вероятности для демо (PLAN.md 2.5): **0.5–0.6**, уточняется backtest-харнессом
(этап 5).

## 5. Перенос в Go

Правило должно быть вычислимо из полей, доступных в момент `t`:

- `passenger_price`, `recommended_price`, `trip_distance_m`, `trip_duration_s`,
  `from_zone`, `to_zone`, `pickup_m`, `wave` — из события ленты/уведомления;
- `pickup_s_cal` — по коэффициентам из `calibration.json`;
- `idle_s`, `orders_per_driver`, медианы цен — из `zone_baseline*.parquet` /
  `price_ref.parquet`, загружаемых в Postgres на старте (этап 2).

Никаких обращений к `status`, `final_price`, `cancel_ts`, `outcome`,
`reaction_ts`, `is_recreation`.

## 6. Как обновить документ

```bash
analysis/.venv/bin/python analysis/scripts/run_all.py
```

Затем:
1. Из `data/processed/rules.json` взять `best` (выбран по F1 на train).
2. Из `data/processed/model.json` — `top_features` и `simple_tree_rules`.
3. Перенести сюда формулу, пороги и метрики; сверить с `eda_report.md`.
