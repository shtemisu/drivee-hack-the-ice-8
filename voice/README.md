# Voice sidecar: VAD + STT + TTS

Python-сервис для голосового ассистента. Go-сервис ходит в него по HTTP.

## Что умеет

| компонент | реализации |
|---|---|
| VAD | энергетический (`energy`), без внешних зависимостей |
| STT | `mock`, `vosk` (русская модель), `faster-whisper` (опционально) |
| TTS | `mock`, `silero` (русский, естественнее), `piper` (русский, быстрее) |

`mock` нужен, чтобы Go и тесты работали без моделей. Для демо включаем
`vosk` + `silero`.

### Грамматика команд Vosk

Маленькая Vosk-модель без ограничений теряет «не» и «от»:
«не дальше 3 км» распознаётся как «дальше 3 км». Поэтому `VoskSTT`
по умолчанию включает грамматику команд из `stt.command_grammar()`.
На тестовых командах это дало 100% попаданий при 17–41 мс.

- `VOSK_GRAMMAR=0` — отключить ограничение (свободное распознавание).
- Если на демо встретится фраза, которой нет в грамматике, добавьте её
  в `command_grammar()` и пересоберите voice-контейнер.

## Запуск без моделей

```bash
analysis/.venv/bin/python voice/app.py --stt mock --tts mock --port 8090
```

Проверка:

```bash
curl http://127.0.0.1:8090/healthz
curl -X POST http://127.0.0.1:8090/tts \
  -H 'Content-Type: application/json' \
  -d '{"text":"Бери: 2 км, 400 ₽"}' -o /tmp/answer.wav
```

## Запуск с моделями

Окружение:

```bash
uv venv voice/.venv --python 3.12
uv pip install --python voice/.venv/bin/python -r voice/requirements.txt
uv pip install --python voice/.venv/bin/python torch --torch-backend cpu
```

Модели:

```bash
mkdir -p voice/models/vosk voice/models/torch
curl -L -o /tmp/vosk-ru.zip \
  https://alphacephei.com/vosk/models/vosk-model-small-ru-0.22.zip
unzip -q /tmp/vosk-ru.zip -d voice/models/vosk
```

Silero-модель скачивается автоматически при первом запуске в
`TORCH_HOME` (около 40 МБ). Для Piper нужен отдельный голос:

```bash
mkdir -p voice/models/piper
voice/.venv/bin/python -m piper.download_voices \
  ru_RU-dmitri-medium --download-dir voice/models/piper
```

Запуск с Silero:

```bash
VOICE_STT=vosk \
VOSK_MODEL_PATH=voice/models/vosk/vosk-model-small-ru-0.22 \
VOICE_TTS=silero \
SILERO_SPEAKER=baya \
TORCH_HOME=voice/models/torch \
PIPER_VOICE_PATH=voice/models/piper/ru_RU-dmitri-medium.onnx \
voice/.venv/bin/python voice/app.py --port 8090
```

Silero-голоса: `baya`, `aidar`, `kseniya`, `xenia`, `eugene`, `random`.
Сменить — `SILERO_SPEAKER=aidar`. Если Silero не загрузилась, сервис
попробует Piper (если задан `PIPER_VOICE_PATH`), затем mock.

Piper-фолбэк:

```bash
VOICE_TTS=piper \
PIPER_VOICE_PATH=voice/models/piper/ru_RU-dmitri-medium.onnx \
voice/.venv/bin/python voice/app.py --port 8090
```

`auto` выбирает движок сам: если задан путь к Vosk — Vosk, иначе Piper/Whisper,
иначе mock. `--strict` запрещает fallback на mock.

Текст для TTS хранится отдельно от текста интерфейса: символы `₽`, `км` и
двоеточия в речь не попадают. Цифры перед синтезом заменяются русскими
словами (`num2words`), потому что Silero не проговаривает `200`, `450`,
`10000` и т.п.

## API

### `GET /healthz`

```json
{"status":"ok","uptimeS":12.3,"stt":"vosk","tts":"silero","vad":"EnergyVAD"}
```

### `POST /stt?sample_rate=16000&vad=1`

Тело — WAV или сырой PCM16 mono. Можно JSON:

```json
{"audioBase64":"...","sampleRate":16000}
```

Ответ:

```json
{"text":"беру","engine":"vosk","latencyMs":120,
 "audioMs":1800,"speechMs":900}
```

### `POST /tts`

```json
{"text":"Бери: 2 км, 400 ₽"}
```

Ответ — `audio/wav`. Заголовки `X-Engine`, `X-Latency-Ms`, `X-Duration-Ms`.

### `POST /vad?sample_rate=16000`

Возвращает `audioMs` и `speechMs` — сколько осталось после обрезки тишины.

## Тесты

```bash
analysis/.venv/bin/python -m unittest discover -s voice/tests -v
```

Тесты не требуют моделей: используют `mock` и сгенерированный тон.

## Задержка

Ориентир для потока «водитель сказал → ассистент ответил»:

| стадия | замер на этой машине |
|---|---:|
| VAD | ~1 мс на короткой фразе |
| Vosk small STT | **284 мс** |
| intent parser | ~10 мс |
| решение | < 5 мс |
| Silero TTS | **300–800 мс** после прогрева |
| Piper medium TTS | **37–89 мс** после прогрева |

Модель TTS загружается один раз при старте сервиса, а не на каждый запрос.
Итог для короткой фразы с Silero — около **600–1100 мс**, с запасом до 1.5 с.
Первый запуск Silero дополнительно скачивает модель (~40 МБ).

## Что дальше

- WebSocket-стриминг аудио (сейчас HTTP: один запрос — один ответ).
- Отдавать WAV в браузер через `controller/ws`.
- Intent parser команд водителя.

Go-адаптер уже есть: `infrastructure/voiceclient` + `TTSSpeaker`.
