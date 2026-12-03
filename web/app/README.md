# Основной экран водителя

React + TypeScript + Vite. Экран проигрывает реальную смену из
`/api/shifts/{id}/simulation`, отправляет события в Recommendation
Service по WebSocket и показывает рекомендации ассистента.

## Запуск

```bash
cd web/app
npm install
npm run dev
```

Открыть `http://localhost:5173`.

Vite проксирует `/api` и `/ws` на Go-сервис `http://127.0.0.1:8000`,
поэтому backend можно запускать рядом:

```bash
go -C ../../order_recommend_server run ./cmd/server \
    --http-addr :8000 \
    --voice-url http://127.0.0.1:8090
```

Смену для API готовит Python-скрипт:

```bash
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 40792
```

## Сборка

```bash
npm run build
npm run preview
```

## Структура

- `src/App.tsx` — состояние экрана и связка данных;
- `src/hooks/useShiftSimulation.ts` — загрузка и проигрывание смены;
- `src/hooks/useAssistantSocket.ts` — WebSocket, команды и реплики;
- `src/data/orders.ts` — перевод `OrderView` в карточку интерфейса;
- `src/components/TopBar.tsx` — статус водителя;
- `src/components/OrderCard.tsx` — карточка заказа;
- `src/components/AssistantPanel.tsx` — панель ассистента с голосовой строкой;
- `src/components/BottomTabs.tsx` — нижние табы;
- `src/types.ts` — типы контракта и WebSocket.

## Параметры URL

- `?shift=40792` — какую смену открыть;
- `?speed=10` — скорость проигрывания (по умолчанию 4x);
- `?mode=decision` — только текст, без синтеза речи (по умолчанию `speech`).

## Голос

Строка с микрофоном в панели ассистента — кнопка push-to-talk:
нажмите и удерживайте, говорите, отпустите. Браузер кодирует
WAV PCM16 mono и отправляет `audio.command`; сервер возвращает
`session.transcript` и `assistant.phrase.audioUrl`, который сразу
проигрывается. Запись автоматически останавливается через 8 секунд.

Для голоса должен быть запущен Python voice-сервис (порт 8090) и
Go-сервис с `--voice-url`. Без него текстовые команды и кнопки работают,
а голосовые ответы приходят только текстом.

## Следующий шаг

Подключить PostgreSQL-хранилище настроек вместо `settings.NewMemory`.
