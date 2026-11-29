# Офлайн-анализ: «выгодный» заказ (этап 1)

Пакет восстанавливает скрытое правило «выгодный заказ» по CSV кейса:
EDA → калибровка подачи → базовая линия спроса → `rate` → лейблы → правила/модель.

Всё считается на DuckDB напрямую из CSV. Данные в память целиком не грузятся.

## Установка

```bash
python3 -m venv analysis/.venv
analysis/.venv/bin/pip install -r analysis/requirements.txt
```

`lightgbm` необязателен: без него используется HistGradientBoosting из sklearn.

## Быстрый старт без данных кейса

Сгенерировать синтетический датасет в формате кейса и прогнать весь конвейер:

```bash
analysis/.venv/bin/python analysis/scripts/make_synthetic.py --out data/synthetic
analysis/.venv/bin/python analysis/scripts/run_all.py --data-dir data/synthetic --out-dir data/processed
```

Синтетика проверяет только структуру и работу кода. **Выводы на ней ничего не
говорят о реальном правиле жюри.**

## Запуск на реальных данных

Положить 7 CSV из кейса в `data/` (или `data/raw/`) и выполнить:

```bash
analysis/.venv/bin/python analysis/scripts/run_all.py
```

На реальном объёме (15.8 млн снимков ленты, 49.5 млн экспозиций) полная
сборка занимает ~30 минут на 16 ядрах и требует ~5 ГБ на `dataset.parquet`.
Для итераций есть ограничители выборки (все — в `config.json`):

| параметр | смысл | значение на прогоне |
|---|---|---|
| `dataset.max_rows` | строк `dataset.parquet` для лейблов/модели (0 = все) | 6 млн / 3 млн |
| `model.max_rows` | строк в pandas для LightGBM | 500 тыс. |
| `calibration.max_bid_samples` | ставок для калибровки подачи | 100 тыс. |
| `model.val_frac` | доля train-дней для выбора порога | 0.2 |

Выборки сохраняют доли классов; для precision/recall этого достаточно.
Полный `dataset.parquet` при этом строится один раз и переиспользуется.

Экспозиции строятся через **diff ленты**: разворачиваются только новые
`order_id` относительно предыдущего снимка смены, а не все 220 млн позиций.
На контрольной смене результат совпал с наивным разворачиванием
(19 601 из 19 601 заказа).

Отдельные шаги (можно перезапускать по одному):

| команда | что делает |
|---|---|
| `scripts/01_profile.py` | объёмы, пропуски, дубли, перечисления, выбросы |
| `scripts/02_build_dataset.py` | exposures → очистка → базовая линия → калибровка → `dataset.parquet` |
| `scripts/03_labels_and_rules.py` | лейблы + сравнение правил на holdout |
| `scripts/04_train_model.py` | LightGBM, важность признаков, shallow-дерево |
| `scripts/05_win_model.py` | `P(win)` по ставкам, lookup-таблица для Go |
| `scripts/run_all.py` | всё вместе в одном процессе |

Шаги 03 и 04 читают `data/processed/dataset.parquet`, если он есть;
`--rebuild` заставляет пересобрать из CSV.

Общие флаги: `--data-dir`, `--out-dir`, `--config`. Параметры — в
[`analysis/config.json`](config.json).

## Что пишется в `data/processed/`

| файл | содержимое |
|---|---|
| `dataset.parquet` | одна строка = (смена, водитель, заказ), фичи + метрики |
| `dataset_labeled` (в памяти) | то же + `label_experienced`, `label_rule`, `rate_threshold` |
| `calibration.json` | коэффициенты `pickup_s ~ pickup_m_direct`, бины, road/direct |
| `zone_baseline*.parquet` | спрос по (зона, dow, слот), leave-one-date-out |
| `price_ref.parquet` | медианы цены/км/мин по (зона, dow, слот) |
| `profile.json` | профиль данных и предупреждения |
| `labels.json`, `rules.json`, `model.json` | результаты этапов |
| `eda_report.md` | сводный человекочитаемый отчёт |

## Структура пакета

```
analysis/
├── config.json           все пороги и параметры
├── requirements.txt
├── drivee/
│   ├── config.py         загрузка конфига
│   ├── schema.py         схема 7 CSV и допустимых значений
│   ├── db.py             DuckDB, VIEW над CSV, терпимость к финальному куску
│   ├── exposures.py      снимки ленты -> первая встреча (shift, order)
│   ├── cleaning.py       выбросы, пересоздания заказов
│   ├── calibration.py    pickup_s ~ pickup_m (Huber), SQL-макрос
│   ├── baseline.py       спрос и простой по зонам (LODO)
│   ├── features.py       таблица dataset + rate (7.1, 7.2)
│   ├── labels.py         опытные водители, лейблы, порог правила (7.3)
│   ├── rules.py          кандидаты правил и их оценка
│   ├── model.py          LightGBM / HistGB + извлечение простого дерева
│   ├── metrics.py        precision/recall/F1, подбор порога
│   ├── profile.py        профилирование данных
│   ├── report.py         markdown-отчёт
│   ├── store.py          кеш dataset.parquet
│   └── pipeline.py       порядок шагов сборки
├── scripts/              точки входа, см. таблицу выше
└── tests/                pytest на синтетике
```

## Тесты

```bash
analysis/.venv/bin/python -m pytest analysis/tests -q
```

Покрыто: сквозной прогон на синтетике, калибровка, флаги выбросов и
пересозданий, метрики, допуск финального куска без `status`/`final_price`.

## Результаты прогона (1–21 декабря 2025)

Подробности — в [`../docs/profit_definition.md`](../docs/profit_definition.md)
и [`../docs/backtest_v2_results.md`](../docs/backtest_v2_results.md).

- Лейбл «что берут опытные водители» оказался шумным: лучший rule precision
  2.9% при базовой доле 2.5%, AUC модели на новых днях 0.59.
- Сильный наблюдаемый сигнал — `passenger_price >= recommended_price`:
  доля выполненных заказов 84.5% против 67.4% ниже порога.
- **Исправлен `idle_s`:** конкуренты — `drivers_with_bids`
  (`baseline.idle_driver_mode = "bids"`), а не `drivers_in_feed`.
  С исправленным idle `rate_bids` предсказывает «выполнен и высокий
  фактический ₽/час» лучше цены: очки profit 27.1 против 21.4.
- Операционное правило v2: `price_ratio >= 1.0 AND rate_bids >= p40`
  по (зона, день недели, слот). Безопасный вариант:
  `price AND rate_bids >= group_p60` — 100% precision по цене и rate.
- `P(win)` по ставкам: AUC 0.807; оптимально ставить по цене пассажира
  (`scripts/05_win_model.py`).
- Backtest v2: [`../backtest/backtest_v2.py`](../backtest/backtest_v2.py).

## Чего здесь нет

- Ставка `P(win | bid_price / passenger_price, ...)` — PLAN.md 7.4. Понадобится
  в этапе 3; данные для неё (`bids`) уже читаются.
- Совет «смени зону» — PLAN.md 7.5. Базовая линия для него уже есть.
- Backtest-харнесс и подбор порога по скору жюри — этап 5. Именно он должен
  проверить альтернативные определения «выгодного» и выбрать порог.

## Важно: без утечки будущего

- Все агрегаты зон считаются **leave-one-date-out**: для дня `d` берутся
  остальные дни того же слота. Последний день окна не попадает в признаки.
- Пороги лейбла/правила считаются только по train-дням, holdout — последние
  `evaluation.holdout_days` дней.
- В признаки не попадают `status`, `final_price`, `cancel_ts`, `outcome`,
  `reaction_ts`, `is_recreation`, `recreation_index`.
