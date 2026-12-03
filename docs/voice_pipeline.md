# Голосовой пайплайн: от события до звука

> Статус: **решение и лог готовы, голоса и диалога нет.**
> Этот документ отвечает на вопрос «где полный процесс ИИ-ассистента».
> Пока это не один сервис, а конвейер из нескольких компонентов.

## 1. Два разных потока

У ассистента два входа, и их нельзя смешивать:

| поток | кто начинает | что происходит |
| --- | --- | --- |
| **A. Ассистент предлагает заказ** | лента / уведомление | событие → правило → фраза → TTS → звук + `log.csv` |
| **B. Водитель говорит команду** | микрофон | PCM → VAD → STT → интент → действие → ответ → TTS → звук + `log.csv` |

Реализованы оба «мозга» — решение и политика озвучки — Python sidecar
с Vosk/Silero, Go-клиент к нему, диспетчер команд и WebSocket-контроллер.
Backend уже принимает аудио (`audio.command`), распознаёт его через Vosk,
отвечает текстом и WAV (`audioUrl`) через Silero (fallback Piper). Осталось подключить
микрофон и проигрывание на стороне браузера.

## 2. Поток A: ассистент сам предлагает заказ

```text
CSV replay / WebSocket
        │
        ▼
Event adapter (Go)
        │  FeedSnapshot / Notification
        ▼
Decision engine (Go domain + usecase)
        │  price_ratio >= 1.0
        │  rate_bids >= p40
        │  + настройки водителя
        ▼
Speech policy (Go usecase)
        │  очередь 2, кулдаун 1.5с,
        │  тихий режим, прерывание
        ▼
Phrase (Go domain)
        │  "Бери: 1.0 км, 200 ₽"
        ├──────────────► TTS (Python sidecar)
        │                       │
        │                       ▼
        │                  PCM / audio в веб
        ▼
Recorder (Go infrastructure)
        │
        ▼
log.csv  (recommend в момент начала звука)
```

Где это лежит:

| шаг | файл | статус |
| --- | --- | --- |
| Event adapter из CSV | `internal/infrastructure/csvsource` | ✅ |
| Event adapter из WebSocket | `internal/controller/ws` | ✅ |
| Правило «выгодный» | `internal/domain/pricing.go` | ✅ |
| Настройки водителя | `internal/usecase/recommend.go` + `infrastructure/settings` | ⚠️ статические |
| Политика озвучки | `internal/usecase/policy.go` | ✅ |
| Фраза | `internal/usecase/recommend.go` | ✅ шаблон |
| VAD + STT (sidecar) | `voice/` | ✅ Vosk + energy VAD |
| TTS (sidecar) | `voice/` | ✅ Silero (fallback Piper) |
| Go-адаптер к voice | `infrastructure/voiceclient` | ✅ HTTP-клиент + TTSSpeaker |
| Лог | `internal/infrastructure/recorder` | ✅ |
| JSON смены для фронта | `analysis/scripts/06_export_simulation.py` | ✅ |

## 3. Поток B: водитель говорит команду

```text
Браузер: микрофон → WAV/PCM16 16 кГц
        │  audio.command (base64)
        ▼
Go WebSocket controller
        │  POST /stt
        ▼
Python voice (VAD + Vosk)
        │  текст
        ▼
Go: session.transcript + Intent parser
        │  {"intent":"bid","amount":400}
        ▼
Dispatcher (Go usecase)
        │  ставка / пропуск / тихо / настройки / заработок
        ├──► POST /tts → Silero → WAV
        │
        ├──► assistant.phrase + audioUrl → браузер играет
        └──► log.csv (command для водителя, info для ответа)
```

Примеры интентов:

```json
{"intent":"accept","order_id":123}
{"intent":"bid","order_id":123,"amount":400}
{"intent":"skip","order_id":123}
{"intent":"quiet"}
{"intent":"speak"}
{"intent":"prefs.min_price","value":300}
{"intent":"prefs.max_pickup_m","value":3000}
{"intent":"prefs.ignore_zone","zone":"other"}
{"intent":"earnings"}
```

Требования:

- числа словами: «четыреста» → 400;
- без переспрашиваний: 10 команд = 20 баллов;
- ответ 1–6 слов;
- `real_ts` — момент, когда водитель закончил говорить.

Что делает диспетчер (`internal/usecase/dialogue.go`):

| команда | действие | ответ |
| --- | --- | --- |
| «бери» | принимает последний рекомендованный заказ, запоминает заработок | «Принял: 300 ₽» |
| «пропусти» | сбрасывает текущий заказ | «Пропустил» |
| «ставь 400» | ставка 400; без числа — рекомендованная цена | «Ставлю 400 ₽» |
| «только от 300» | `min_price` в настройках | «Минимум 300 ₽» |
| «не дальше 3 км» | `max_pickup_m` (подача, не длина поездки) | «Подача до 3 км» |
| «в область не беру» | зона `other` в `ignore_zones` | «Без области» |
| «сколько заработал» | сумма принятых заказов | «Заработал 300 ₽» |
| «тихо» / «говори» | `Policy.SetQuiet` | «Молчу» / «Говорю» |

Настройки меняются в памяти (`infrastructure/settings.Memory`) и сразу
применяются к активной сессии. После перезапуска они сбрасываются —
это заменит PostgreSQL. Каждая команда пишет две строки в `log.csv`:
`speaker=driver, action=command` и `speaker=assistant, action=info`.

VAD, STT, парсер интентов и диспетчер команд готовы. Диспетчер умеет
применять команды к текущему заказу, настройкам и политике озвучки;
не хватает только WebSocket, который соединит это с браузером.

## 4. Где здесь ИИ

«ИИ» в решении — это не один LLM. Это три разных слоя:

| слой | что делает | где |
| --- | --- | --- |
| **Офлайн-анализ** | калибровка подачи, пороги p40/p60, `P(win)` | `analysis/`, `data/processed/engine/` |
| **Runtime-правило** | цена + ₽/час + настройки + дедупликация | `internal/domain`, `internal/usecase` |
| **Голос** | VAD, STT, TTS | `voice/` (Python) |

LLM в горячем пути **нет и не должно быть**: задержка и предсказуемость.
LLM можно использовать офлайн для генерации фраз или разбора сложных команд,
но не для решения «выгодный/невыгодный» и не для TTS.

## 5. Бюджет задержки

Для потока B цель — медиана до 1 секунды от конца речи водителя до первого
звука ответа. Ориентир по стадиям:

| стадия | бюджет |
| --- | ---: |
| VAD фиксирует конец речи | 50 мс |
| STT | 200–300 мс |
| intent parser | 10 мс |
| решение/действие | < 5 мс |
| TTS первый чанк | 300–800 мс (Silero) |
| **итого** | **≤ 800 мс** |

Для потока A STT нет: решение + TTS ≈ 300 мс.

## 6. Что готово и чего нет

| компонент | готово |
| --- | --- |
| Правило «выгодный» | ✅ |
| Загрузка смены из CSV | ✅ |
| Дедупликация лента/уведомление | ✅ |
| Лог `log.csv` | ✅ |
| HTTP `/healthz`, `/api/replay` | ✅ |
| JSON смены для фронта | ✅ |
| Политика озвучки (очередь, кулдаун, тихий режим, прерывание) | ✅ |
| `LogSpeaker` (речь без звука) | ✅ |
| TTS (sidecar) | ✅ Silero (fallback Piper) |
| VAD / STT (sidecar) | ✅ Vosk + energy VAD |
| Go-адаптер к voice | ✅ `voiceclient` + `TTSSpeaker` |
| Intent parser (текст → интент) | ✅ |
| Диспетчер команд (интент → действие + ответ + лог) | ✅ |
| Применение команд к настройкам/ставке | ✅ в памяти, PostgreSQL позже |
| WebSocket для симулятора | ✅ `/ws` |
| TTS-аудио в WebSocket | ✅ `assistant.phrase.audioUrl` |
| Аудио с микрофона в WebSocket | ✅ `audio.command` → `session.transcript` |
| Микрофон и проигрывание в браузере | ✅ WAV из `AudioContext`, `audioUrl` в `Audio()` |
| Настройки из PostgreSQL | ❌ |
| Совет по ставке `P(win)` | ❌ модель есть, не подключена |

## 7. Порядок сборки

1. ✅ `usecase.Policy` + `LogSpeaker` — очередь и запись `recommend`
   в момент «начала речи».
2. ✅ `voice/` — Python sidecar: VAD + STT (Vosk) + TTS (Silero/Piper).
3. ✅ Intent parser — 10 команд без переспрашиваний.
4. ✅ `usecase.Dispatcher` — команда меняет текущий заказ, настройки,
   тихий режим и пишет `command`/`info` в `log.csv`.
5. ✅ `controller/ws` — `session.start`, `feed`, `notification`,
   `driver.command`; ответы `assistant.phrase`, `session.state`,
   `session.settings`.
6. ✅ `audio.command` — base64 WAV → Vosk → диспетчер →
   `session.transcript` + `assistant.phrase`.
7. ✅ TTS-аудио в WebSocket — `assistant.phrase.audioUrl` (data URL).
8. ✅ Браузер: микрофон → WAV → `audio.command` и проигрывание
   `assistant.phrase.audioUrl`.
9. `infrastructure/settings/postgres` — настройки водителя.
10. E2E-замер задержки на реальной смене.

## 8. Связанные документы

- [Архитектура сервисов](architecture.md)
- [Политика озвучки](speech_policy.md)
- [Контракт фронта и WebSocket](frontend_contract.md)
- [Правило «выгодный заказ»](profit_definition.md)
