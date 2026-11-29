# Drivee: голосовой ИИ-помощник водителя

## Документы

- [Архитектура: два сервиса и общая БД](docs/architecture.md)
- [Определение «выгодного» заказа](docs/profit_definition.md)
- [Артефакты для Go-движка](docs/engine_artifacts.md)
- [Backtest v2: результаты](docs/backtest_v2_results.md)
- [Модель `P(win)` для ставок](docs/win_model.md)
- [Вопросы организаторам](docs/questions_for_organizers.md)
- [План реализации](PLAN.md)

## Что уже работает

- Офлайн-анализ данных: `analysis/`.
- Backtest правил: `backtest/backtest_v2.py`.
- Go-движок: `order_recommend_server/internal/engine/`.
- Вертикальный срез: `order_recommend_server/cmd/server` проигрывает одну смену и пишет `log.csv`.

## Запуск вертикального среза

```bash
go -C order_recommend_server run ./cmd/server \
    --shift 40792 --out output/log_test.csv
```

Артефакты движка генерируются так:

```bash
analysis/.venv/bin/python backtest/backtest_v2.py \
    --config /tmp/drivee_fast.json --shifts 5000 \
    --window-minutes 15 --delay-ms 500 --notif-ttl-s 10
```

Они появятся в `data/processed/engine/`.
