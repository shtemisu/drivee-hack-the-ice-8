# Основной экран водителя

React + TypeScript + Vite. Сверстан по макету Figma: статус «Свободен»,
лента заказов, выделенный выгодный заказ и нижняя панель ИИ-ассистента.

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

## Сборка

```bash
npm run build
npm run preview
```

## Структура

- `src/App.tsx` — состояние экрана;
- `src/components/TopBar.tsx` — статус водителя;
- `src/components/OrderCard.tsx` — карточка заказа;
- `src/components/AssistantPanel.tsx` — панель ассистента с голосовой строкой;
- `src/components/BottomTabs.tsx` — нижние табы;
- `src/data/orders.ts` — пока захардкоженные заказы;
- `src/types.ts` — типы.

Следующий шаг — заменить `src/data/orders.ts` на `ShiftSimulation`
из `docs/frontend_contract.md` и подключить WebSocket.
