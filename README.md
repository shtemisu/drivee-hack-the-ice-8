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
- HTTP API: `/healthz`, `/api/replay`, `/api/shifts`,
  `/api/shifts/{shift_id}/simulation`.
- WebSocket `/ws`: лента, уведомления, команды водителя.
- Фронтенд: `web/app` на React 19 + TypeScript + Vite; проигрывает
  реальную смену, получает рекомендации по WebSocket, пишет голос
  с микрофона и проигрывает ответы ассистента.
- Предсменный онбординг: приветствие, опции рекомендаций (кнопка
  шестерёнки) и вопрос о цели на смену.
- Ассистент: спрос по зоне/времени, совет переехать в район с заказами,
  напоминание об отдыхе, ответ «сколько заработал» и цель смены.

Примеры команд:

- «где сейчас выгодные заказы»;
- «хочу заработать 10000 за смену»;
- «сколько я заработал»;
- «только от 300», «не дальше 3 км», «время подачи 5 минут»;
- «тихо» / «говори».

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

Голосовой сервис (отдельный терминал):

```bash
VOICE_STT=vosk \
VOSK_MODEL_PATH=voice/models/vosk/vosk-model-small-ru-0.22 \
VOICE_TTS=silero \
SILERO_SPEAKER=baya \
TORCH_HOME=voice/models/torch \
PIPER_VOICE_PATH=voice/models/piper/ru_RU-dmitri-medium.onnx \
voice/.venv/bin/python voice/app.py --port 8090
```

HTTP API, WebSocket и голос:

```bash
go -C order_recommend_server run ./cmd/server \
    --http-addr :8000 \
    --voice-url http://127.0.0.1:8090
```

- `GET /healthz`, `POST /api/replay` — HTTP;
- `GET /api/shifts` — список подготовленных смен;
- `GET /api/shifts/{shift_id}/simulation` — события и заказы смены;
- `ws://127.0.0.1:8000/ws` — события смены и команды водителя
  (`session.start`, `feed`, `notification`, `driver.command`,
  `audio.command`);
- `audio.command` принимает WAV/PCM16 в base64, распознаёт через Vosk
  и отвечает текстом + WAV (`assistant.phrase.audioUrl`).

Без `--voice-url` работают только текстовые команды.
Режим (`speech`/`decision`) выбирается в `session.start`: в `speech`
ответы озвучиваются, в `decision` идут только текстом.

Проверка вручную:

```bash
wscat -c ws://127.0.0.1:8000/ws
```

```json
{"type":"session.start","shiftId":40792,"driverId":250,"mode":"decision"}
{"type":"driver.command","text":"ставь 250","ts":"2025-12-01T00:00:18"}
```

Смена для фронта готовится заранее:

```bash
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 40792
```

Скрипт пишет `web/public/simulations/40792.json` и `index.json`.
Сервер отдаёт их через `/api/shifts*` (флаг `--simulations-dir`) и
загружает смену для WebSocket прямо из этого JSON, поэтому
`session.start` занимает миллисекунды, а не сканирует 3+ ГБ CSV.

Фронтенд (React + TypeScript + Vite):

```bash
cd web/app
npm install
npm run dev
```

Открыть `http://localhost:5173`. Vite проксирует `/api` и `/ws` на
`http://127.0.0.1:8000`. Смена 40792 проигрывается автоматически;
на рекомендации проигрывание ставится на паузу, чтобы водитель успел
нажать «Предложить» или «Пропустить». Скорость можно задать в URL:
`?speed=10` (по умолчанию 4x), конкретную смену — `?shift=40792`.

Кнопка «Предложить N ₽» показывает не рекомендованную цену, а ставку,
которая доводит `rate` до порога водителя. Для уже выгодного заказа
это цена пассажира; для почти выгодного — ставка с надбавкой до 1.5×,
после которой заказ становится выгодным.

## Запуск через Docker Compose

Нужны Docker с Compose, папка `data/` (CSV и `data/processed/engine/`)
и скачанные модели в `voice/models/`. Данные и модели не входят в образы —
они монтируются с хоста. В WSL нужна интеграция Docker Desktop или
Docker, установленный внутри дистрибутива.

```bash
docker compose up --build
```

Открыть **[http://localhost:8080](http://localhost:8080)**. Порт можно изменить:

```bash
FRONTEND_PORT=8088 docker compose up --build
```

| сервис | что делает | доступ |
|---|---|---|
| `frontend` | nginx, статика, прокси `/api` и `/ws` | снаружи `:8080` |
| `backend` | Go API + WebSocket | только внутри compose-сети |
| `voice` | Vosk + Piper | только внутри compose-сети |

Порты backend и voice наружу не публикуются, чтобы не конфликтовать
с локальной разработкой. Лог backend — `order_recommend_server/output/log.csv`.

Проверка:

```bash
docker compose ps
curl http://localhost:8080/api/shifts
```

Голос по умолчанию — Silero `baya`. Переключить:

```bash
SILERO_SPEAKER=aidar docker compose up
SILERO_SPEAKER=kseniya docker compose up
```

Первый запуск Silero скачивает модель (~40 МБ) в volume `silero-cache`.
Если Silero недоступна, voice-сервис откатывается на Piper.

Остановить: `docker compose down`. Пересобрать после изменений кода:
`docker compose up --build`.

Если `data/` нет или в `data/processed/engine/` нет артефактов, backend
не стартует — это ожидаемо. Модели голоса скачиваются по инструкции
в [voice/README.md](voice/README.md).

## Другой датасет в симуляции (CSV)

Симулятор не читает сырые CSV: фронт и backend работают с JSON
`ShiftSimulation`. CSV — источник, из которого JSON выгружается.

### 1. Положить CSV

Например, в `datasets/my-case/`:

```text
datasets/my-case/
  shifts.csv
  feed_snapshots.csv
  smart_notifications.csv
  orders.csv
```

Минимальные колонки:

| файл | колонки |
|---|---|
| `shifts.csv` | `shift_id, driver_id, shift_start, shift_end` |
| `feed_snapshots.csv` | `shift_id, driver_id, ts, driver_zone, radius_m, order_ids, pickup_m` |
| `smart_notifications.csv` | `shift_id, driver_id, order_id, sent_ts, driver_zone, price, pickup_m, wave` |
| `orders.csv` | `order_id, from_zone, to_zone, trip_distance_m, trip_duration_s, passenger_price, recommended_price` |

- Время — `YYYY-MM-DD HH:MM:SS`.
- `order_ids` и `pickup_m` — списки через `;`. Если `pickup_m` короче,
  у части заказов подача будет `null`.
- Дополнительные колонки (`status`, `final_price`, `cancel_ts`, …)
  экспортёр игнорирует: в JSON попадают только безопасные поля.
- Для финального куска смены `shifts.csv` может отсутствовать: границы
  смены тогда берутся из первого и последнего события ленты/уведомлений.
  Достаточно передать `feed_snapshots.csv`, `smart_notifications.csv` и
  `orders.csv`.

Артефакты правила лежат отдельно: `data/processed/engine/`
(`rule_config.json`, `zone_rate_thresholds.csv`, `zone_idle_bids.csv`,
`zone_idle_bids_avg.csv`, `win_lookup.csv`). Если зоны нового датасета
другие, скопируйте совместимые артефакты или пересоберите их
`analysis/scripts/`. Без совпадения движок использует глобальные пороги.

### 2. Выгрузить JSON смены

```bash
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py \
    --data-dir datasets/my-case \
    --out-dir web/public/simulations \
    --shift 12345
```

Для нескольких смен:

```bash
for id in 12345 12346 12347; do
  analysis/.venv/bin/python analysis/scripts/06_export_simulation.py \
      --data-dir datasets/my-case \
      --out-dir web/public/simulations \
      --shift "$id"
done
```

`index.json` дополняется, старые смены остаются. Чтобы начать список
заново, удалите `web/public/simulations/index.json`.

### 3. Открыть

- локально: `http://localhost:5173/?shift=12345`;
- Docker: `http://localhost:8080/?shift=12345`.

Backend читает `index.json` и `{shift}.json` при запросе, поэтому
перезапуск после экспорта не нужен. Если вы поменяли
`data/processed/engine/` — перезапустите backend:

```bash
docker compose restart backend
```

В Docker новый датасет подключается через volume. Замените в
`docker-compose.yml`:

```yaml
backend:
  volumes:
    - ./datasets/my-case:/data:ro
    - ./web/public/simulations:/simulations:ro
    - ./order_recommend_server/output:/output
```

и перезапустите:

```bash
docker compose up -d --build backend
```

Важно: `--engine-dir` в compose указывает на `/data/processed/engine`.
Если в новом датасете этого каталога нет, backend не стартует.

Разбор голосовой команды без микрофона (проверка интентов):

```bash
go -C order_recommend_server run ./cmd/intent "ставь четыреста пятьдесят"
```

Диспетчер команд (`internal/usecase/dialogue.go`) применяет интент к
текущему заказу, настройкам и политике озвучки. Через WebSocket он
работает и с текстовыми, и с голосовыми командами.

Артефакты движка генерируются так:

```bash
analysis/.venv/bin/python backtest/backtest_v2.py \
    --config /tmp/drivee_fast.json --shifts 5000 \
    --window-minutes 15 --delay-ms 500 --notif-ttl-s 10
```

Они появятся в `data/processed/engine/`.
