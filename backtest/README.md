# Backtest правил «выгодный заказ»

Лёгкий харнесс для этапа 5: проверяет правила на исторических 15-минутных
окнах и сравнивает их под несколькими определениями «выгодного».

> **Актуальный харнесс — `backtest_v2.py`.** Он считает `recommend`,
> order-level окна, исправленный `idle` по `drivers_with_bids`, TTL и
> новые признаки. Старый `backtest_rules.py` оставлен для сравнения (v1).

## Запуск v2

```bash
analysis/.venv/bin/python backtest/backtest_v2.py \
    --config /tmp/drivee_fast.json --shifts 5000 \
    --window-minutes 15 --delay-ms 500 --notif-ttl-s 10
```

Результаты: `data/processed/backtest_v2_results.json` и
`data/processed/backtest_v2_report.md`. Краткая сводка —
[`docs/backtest_v2_results.md`](../docs/backtest_v2_results.md).

Заодно скрипт выгружает артефакты для Go в `data/processed/engine/`:
пороги по `(from_zone, dow, slot)`, простой по `(to_zone, dow, slot)`,
`rule_config.json` и `win_lookup.csv`. Описание колонок и формул —
[`docs/engine_artifacts.md`](../docs/engine_artifacts.md).

## Запуск v1 (история)

```bash
analysis/.venv/bin/python backtest/backtest_rules.py \
    --config /tmp/drivee_fast.json --shifts 5000
```

- `--shifts` — сколько смен сэмплировать. Окна берутся целиком, чтобы
  не терять заказы внутри окна.
- Нужен `data/processed/dataset.parquet` (сначала `02_build_dataset.py`).
- Пороги rate считаются только на train-днях; holdout — последние
  `evaluation.holdout_days` дней.

Результаты:

- `data/processed/backtest_results.json` — все правила и метрики;
- `data/processed/backtest_report.md` — человекочитаемая таблица.

## Определения «выгодного»

| ключ | смысл |
|---|---|
| `label_price` | `passenger_price >= recommended_price` |
| `label_rate` | `rate >= p60` по `(from_zone, dow, slot)`, порог на train |
| `label_rate_global` | `rate >=` глобального p60 на train |
| `label_done` | заказ фактически выполнен (`status='done'`) |

Скрытая разметка жюри неизвестна, поэтому смотреть надо на все четыре
колонки. Очки `price` у правила `price_ratio_ge_1.00` максимальны по
построению — это проверка согласованности, а не доказательство.

## Метрики

- precision / recall / F1 / покрытие;
- `jury_proxy = 20 × (precision + recall)` — прокси очков «ум» (PLAN.md 2.1);
- `EV на объявление = (2.6×TP − 2.7×FP) / объявления` — ожидаемая ценность
  по PLAN.md 2.5 (верный совет +2.6, ложный −2.7);
- объявлений на окно — грубая оценка ненавязчивости.

## Чего харнесс не делает

- Не моделирует задержку STT/TTS, длину фраз и штрафы за опоздание
  (PLAN.md 2.3–2.4). Это задача полного backtest с Go-движком.
- Не дедуплицирует один заказ между разными водителями: окно = одна смена,
  как в демо с одним водителем.
- Не моделирует очередь реплик и приоритеты.

Для финального выбора порога эти ограничения нужно закрыть в этапе 5
полным прогоном того же Go-движка, что и в демо.
