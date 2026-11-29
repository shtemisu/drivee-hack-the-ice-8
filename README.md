# Drivee: голосовой ИИ-помощник водителя

## Документы

- [Архитектура: два сервиса и общая БД](docs/architecture.md)
- [Политика озвучки](docs/speech_policy.md)
- [Голосовой пайплайн: от события до звука](docs/voice_pipeline.md)
- [Контракт симуляции для фронта и дизайна](docs/frontend_contract.md)
- [Статические данные симулятора](web/README.md)
- [Определение «выгодного» заказа](docs/profit_definition.md)
- [Артефакты для Go-движка](docs/engine_artifacts.md)
- [Backtest v2: результаты](docs/backtest_v2_results.md)
- [Модель `P(win)` для ставок](docs/win_model.md)
- [Вопросы организаторам](docs/questions_for_organizers.md)
- [План реализации](PLAN.md)

## Что уже работает

- Офлайн-анализ данных: `analysis/`.
- Backtest правил: `backtest/backtest_v2.py`.
- Go-сервис рекомендаций: Clean Architecture, правило, очередь озвучки.
- Вертикальный срез: проигрывает смену и пишет `log.csv`.
- HTTP API: `/healthz` и `/api/replay`.

## Запуск

Режим решения (пишет все рекомендации в лог):

```bash
go -C order_recommend_server run ./cmd/server \
    --shift 40792 --out output/log_test.csv
```

Режим озвучки (очередь, кулдаун, тихий режим). Без `--voice-url` работает
`LogSpeaker`, с ним — реальный Piper через voice sidecar:

```bash
go -C order_recommend_server run ./cmd/server \
    --shift 40792 --mode speech --limit 30 \
    --voice-url http://127.0.0.1:8090 \
    --out output/log_speech.csv
```

HTTP API:

```bash
go -C order_recommend_server run ./cmd/server --http-addr :8080
```

Разбор голосовой команды без микрофона (проверка интентов):

```bash
go -C order_recommend_server run ./cmd/intent "ставь четыреста пятьдесят"
```

Диспетчер команд (`internal/usecase/dialogue.go`) применяет интент к
текущему заказу, настройкам и политике озвучки. Наружу он выйдет через
WebSocket; пока покрыт юнит-тестами.

Артефакты движка генерируются так:

```bash
analysis/.venv/bin/python backtest/backtest_v2.py \
    --config /tmp/drivee_fast.json --shifts 5000 \
    --window-minutes 15 --delay-ms 500 --notif-ttl-s 10
```

Они появятся в `data/processed/engine/`.
