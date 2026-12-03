# Этап 1: итоги анализа и что делать дальше

> Для команды. Технические детали и обоснование — в
> [`profit_definition.md`](profit_definition.md), допущения — в
> [`assumptions.md`](assumptions.md). Сырые артефакты — в `data/processed/`.

## Коротко

1. Данные кейса (21 день, 1.53 млн заказов, 15.8 млн снимков ленты) разобраны,
   датасет для обучения построен: **49.5 млн экспозиций** «водитель × заказ».
2. Лейбл «что берут опытные водители» на этих данных **не работает**:
   precision лучшего правила 2.9% при базовой доле 2.5%, AUC модели на новых
   днях 0.590. Это шумный прокси, а не проблема порога.
3. Сильный наблюдаемый сигнал — **цена пассажира относительно рекомендованной**:
   заказы с `passenger_price >= recommended_price` выполняются в **84.5%**
   случаев против **67.4%** у остальных.
4. **Решение v2 для движка:** `price_ratio ≥ 1.0` **И**
   `rate_bids ≥ p40` (в бэктесте глобальный p40 = 611.7 ₽/ч; в проде —
   по зоне/дню/слоту). `rate_bids` — это
   ₽/час с исправленным простоем: конкуренты — `drivers_with_bids`, а не
   `drivers_in_feed`. Это многопараметровое правило: цена, подача,
   длительность поездки, ожидаемый простой и реальная конкуренция.
5. **Ум считается по `recommend`, а не `announce`.** В логгере и политике
   основное действие — `recommend`; `announce` без совета очков за ум не даёт.
6. **Исправленный `idle` усилил rate:** `rate_bids` предсказывает «выполнен
   и высокий фактический ₽/час» лучше цены (очки profit 27.1 против 21.4).
   Безопасный вариант — `price AND rate_bids ≥ group_p60`: precision 100%
   и по цене, и по rate. Подробности — [`backtest_v2_results.md`](backtest_v2_results.md).
7. **`P(win)` готова:** AUC 0.807. Оптимально ставить **по цене пассажира** —
   повышение ставки режет шанс выигрыша сильнее, чем добавляет выручки.
   См. [`win_model.md`](win_model.md).
8. Новые признаки `radius_m`, `driver_zone`, `drivers_with_bids` (как фильтр),
   `completion_rate` протестированы — прироста не дают. Жюри просит больше
   параметров, но правильные параметры — внутри `rate_bids`, а не эти.

## Что сделано

- Профилирование 7 CSV, проверка перечислений, дублей, выбросов.
- Экспозиции через **diff ленты**: разворачиваются только новые `order_id`
  относительно предыдущего снимка смены. Проверено на контрольной смене:
  19 601 из 19 601 заказа совпали с наивным разворачиванием.
- Калибровка подачи: `pickup_s = 128.8 + 0.1435 × pickup_m` (R²=0.50,
  MAE≈68 с, дорога/прямая ≈1.60).
- Базовая линия спроса по (зона, день недели, 15-мин слот), leave-one-date-out.
- Метрика `rate` (PLAN.md 7.1) и два лейбла: «опытные» и правило-гипотеза.
- Сравнение 14 правил-кандидатов на holdout, LightGBM, простое дерево.
- Диагностика лейбла: top-20% vs top-50% водителей, фактическое выполнение,
  разбивки по цене/рейту/подаче/длине.

## Ключевые цифры (v2, holdout с 2025-12-15)

| проверка | результат |
|---|---|
| `price_ratio >= 1`, доля выполнения | 84.5% против 67.4% ниже порога |
| `price_ratio >= 1` против `done` (заказы) | precision 84.8%, recall 64.9%, F1 0.736 |
| `price_ratio >= 1` против «опытных» топ-20% | precision 2.83%, recall 67.98%, lift 1.13 |
| LightGBM на «опытных» | AUC train 0.894 / val 0.595 / test 0.590 |
| `rate_bids` (idle по bidders) vs старый `rate_feed` | очки profit_high 27.1 против 20.2 |
| `price AND rate_bids >= p40` | P(price) 100%, R(price) 64.8%, profit 24.6, EV +2.6 |
| `price AND rate_bids >= group_p60` | P(price) 100%, P(rate) 100%, profit 24.1, EV +2.6 |
| `price OR rate_bids >= p60` | покрытие 70.2%, profit 25.9, EV +1.86 |
| `P(win)` по ставкам | AUC 0.807; оптимально ставить по цене пассажира |

Метрики против «опытных» низкие из-за шумного лейбла: базовые доли 2.5–5.5%,
и правила почти не поднимают precision. Это не значит, что правило
`price_ratio >= 1` плохое — оно лучше всего объясняет фактическое выполнение.

**Важно:** `rate` пересчитан с `idle` по `drivers_with_bids` (реальная
конкуренция), а не по `drivers_in_feed`. Это меняет вывод: rate стал сильным
признаком. Новые признаки `radius_m`, `driver_zone`, `drivers_with_bids`
(как отдельный фильтр), `completion_rate` протестированы — прироста нет.
Подробности — [`backtest_v2_results.md`](backtest_v2_results.md).

## Решение для движка (этап 3)

```go
func isProfitable(order Order, ctx Context) bool {
    if order.RecommendedPrice <= 0 {
        return false
    }
    if order.PassengerPrice/order.RecommendedPrice < ctx.PriceRatioThreshold { // 1.0
        return false
    }
    pickupS := ctx.PickupSeconds(order.PickupM)
    idle := ctx.IdleSeconds(order.ToZone, ctx.Dow, ctx.Slot) // drivers_with_bids
    rate := 3600 * order.PassengerPrice / (pickupS + order.TripDurationS + idle)
    return rate >= ctx.RateThresholdP40(order.FromZone, ctx.Dow, ctx.Slot)
}
```

- Основное правило v2: `price_ratio >= 1.0 AND rate_bids >= p40`
  (глобальный p40 = 611.7 ₽/ч; в проде — по зоне/дню/слоту).
- Безопасный вариант: `price_ratio >= 1.0 AND rate_bids >= group_p60`.
- Пороги — в конфиг и в таблицу `(zone, dow, slot)`.
- **Действие в логе — `recommend`, а не `announce`.** Жюри считает ум по
  `recommend`; `announce` без рекомендации очков за ум не даёт.
- Порядок: `isProfitable` → фильтры водителя → дедупликация → политика
  частоты → `recommend` (и при необходимости `announce`).
- Поля только из момента `t`: `passenger_price`, `recommended_price`,
  `trip_distance_m`, `trip_duration_s`, `pickup_m`, зоны, время.
- Ставка: по умолчанию **по цене пассажира**; `P(win)` — lookup по
  `(source, pickup, bid_ratio)` из [`win_model.md`](win_model.md).

## Задачи по направлениям

### Backtest (этап 5) — rule-level готов, полный прогон впереди
- Backtest v2 готов: 5 000 смен, **12 889 окон** по 15 минут,
  `recommend`-семантика, исправленный `idle` по `drivers_with_bids`,
  TTL, новые признаки. Результаты —
  [`backtest_v2_results.md`](backtest_v2_results.md).
- **Главное:** `rate_bids` (idle по реальным конкурентам) предсказывает
  «выполнен и высокий ₽/час» лучше цены — очки profit 27.1 против 21.4
  (старый `rate_feed` — 20.2).
- **Основное правило v2:** `price AND rate_bids >= p40` (глобальный
  p40 = 611.7 ₽/ч; в проде — по зоне/дню/слоту) — 100% precision
  по цене, 39.2% покрытия, 64.8% recall, EV +2.6.
- **Безопасное:** `price AND rate_bids >= group_p60` — 100% precision
  и по цене, и по rate; покрытие 27.5%.
- Новые признаки `radius_m`, `driver_zone`, `drivers_with_bids` (фильтр),
  `completion_rate` не дали прироста.
- TTL: 0% поздних рекомендаций при решении в момент появления; длина
  фразы по шаблону ~6 слов.
- **Осталось:** полный прогон Go-движка с задержками STT/TTS и очередью;
  пересобрать `dataset.parquet` с `idle_driver_mode="bids"`; уточнить у
  организаторов 1.7 млн vs 15.8 млн снимков и семантику
  `announce`/`recommend`.
- Выбор: v2 основное — `price AND rate_bids p40`; если нужен нулевой риск
  ложных — `price AND rate_bids group_p60`; price-only — если жюри
  подтвердит чисто ценовую разметку.

### Данные / Postgres (этап 2)
- Загрузить 7 CSV, индексы, материализованное `zone_baseline`.
- Подготовить поля для движка: `passenger_price`, `recommended_price`,
  `pickup_m` (по прямой), зоны, слоты.
- Проверить, что `zone_demand.drivers_in_feed` — это конкуренты в зоне,
  а не все онлайн-водители: от этого зависит `idle_s`.

### Go-ядро (этап 3)
- Реализовать `isProfitable` по формуле выше.
- Diff ленты и дедупликация озвучки (`SET NX EX`), TTL текущего предложения.
- Политика озвучки: только если правило истинно, не чаще заданной частоты,
  не накладывать реплики.
- Логгер `log.csv` с таймингами.

### Симулятор (этап 4)
- Открывать любую смену и финальный кусок без `status`/`final_price`/
  `cancel_ts`/`reaction_ts`.
- Карточки ленты, таймер уведомления, счётчик «пропущено».
- Отправлять события в Go в правильном порядке `ts`.

### Голос и диалог (этапы 6–7)
- VAD/STT/TTS локально, бюджет задержки ≤800 мс.
- Парсер интентов без переспрашиваний, числа словами.
- Ответы 1–6 слов.

## Риски

- **Скрытое правило может отличаться** от `price_ratio >= 1`. Тогда backtest
  с несколькими определениями покажет расхождение; правило и порог —
  конфигурируемые.
- **Прокси-лейбл шумный**, поэтому нельзя «улучшать» правило по нему —
  легко переобучиться. Ориентир — фактическое выполнение и backtest.
- **Простой в `rate` посчитан грубо**; если команда захочет вернуть `rate`,
  сначала нужно пересчитать `idle_s` и проверить его на данных.
- **Данные синтетические**: выводы верны для этого генератора, не для
  реального Drivee.

## Как запустить

```bash
# профиль
analysis/.venv/bin/python analysis/scripts/01_profile.py --config /tmp/drivee_config.json
# датасет (~30 мин на 16 ядрах, 5 ГБ parquet)
analysis/.venv/bin/python analysis/scripts/02_build_dataset.py --config /tmp/drivee_config.json
# лейблы и правила (выборка 6 млн)
analysis/.venv/bin/python analysis/scripts/03_labels_and_rules.py --config /tmp/drivee_fast.json
# модель (выборка 3 млн, порог на валидации)
analysis/.venv/bin/python analysis/scripts/04_train_model.py --config /tmp/drivee_model.json
# тесты
analysis/.venv/bin/python -m pytest analysis/tests -q
```

Конфиги `/tmp/*.json` — локальные оверрайды для этой машины (18 ГБ RAM,
16 ядер). В репозитории значения по умолчанию в `analysis/config.json`.
