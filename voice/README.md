# Voice sidecar: VAD + STT + TTS

Python-сервис для голосового ассистента. Go-сервис ходит в него по HTTP.

## Что умеет

| компонент | реализации |
|---|---|
| VAD | энергетический (`energy`), без внешних зависимостей |
| STT | `mock`, `vosk` (русская модель), `faster-whisper` (опционально) |
| TTS | `mock`, `piper` (русский голос) |

`mock` нужен, чтобы Go и тесты работали без моделей. Для демо включаем
`vosk` + `piper`.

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
```

Модели:

```bash
mkdir -p voice/models/piper voice/models/vosk
voice/.venv/bin/python -m piper.download_voices \
  ru_RU-irina-medium --download-dir voice/models/piper

curl -L -o /tmp/vosk-ru.zip \
  https://alphacephei.com/vosk/models/vosk-model-small-ru-0.22.zip
unzip -q /tmp/vosk-ru.zip -d voice/models/vosk
```

Запуск:

```bash
VOICE_STT=vosk \
VOSK_MODEL_PATH=voice/models/vosk/vosk-model-small-ru-0.22 \
VOICE_TTS=piper \
PIPER_VOICE_PATH=voice/models/piper/ru_RU-irina-medium.onnx \
voice/.venv/bin/python voice/app.py --port 8090
```

`auto` выбирает движок сам: если задан путь к Vosk — Vosk, иначе Piper/Whisper,
иначе mock. `--strict` запрещает fallback на mock.

## API

### `GET /healthz`

```json
{"status":"ok","uptimeS":12.3,"stt":"vosk","tts":"piper","vad":"EnergyVAD"}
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
| Piper medium TTS | **37–89 мс** после прогрева |

Модель Piper загружается один раз при старте сервиса (~2 с), а не на каждый
запрос. Итог для короткой фразы — около **350–450 мс**, с запасом до 800 мс.

## Что дальше

- WebSocket-стриминг аудио (сейчас HTTP: один запрос — один ответ).
- Отдавать WAV в браузер через `controller/ws`.
- Intent parser команд водителя.

Go-адаптер уже есть: `infrastructure/voiceclient` + `TTSSpeaker`.
