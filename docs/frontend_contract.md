# Контракт симуляции смены

> Для фронтенд-разработчика и дизайнера. Описывает, какие данные нужны
> экрану симуляции, в каком виде их отдаёт бэкенд и как фронт общается с
> Recommendation Service.

## 1. Кто что делает

| сторона | ответственность |
|---|---|
| **Frontend** | загружает смену, проигрывает события по времени, рисует ленту и уведомления, отправляет события в Recommendation Service, показывает реплики ассистента |
| **Recommendation Service** | принимает события по WebSocket, решает «выгодный / невыгодный», возвращает `recommend` или молчит |
| **Voice sidecar** | TTS/STT; на первом этапе можно без него, текст показываем в UI |

Фронт **не принимает решение** «выгодный». Он только показывает заказ и
реплику, которую вернул сервис.

## 2. Как получить смену

Рекомендуемый способ — JSON, а не сырой CSV.

```http
GET /api/shifts
GET /api/shifts/{shift_id}/simulation
```

`GET /api/shifts` — список для экрана выбора смены.
`GET /api/shifts/{shift_id}/simulation` — всё, что нужно для проигрывания.
`GET /api/log?limit=500` — хвост `log.csv` для панели логов:
`{ "entries": [{ "ts", "speaker", "orderId", "action", "bid", "text", "realTs" }] }`.
Панель только читает лог; запись по-прежнему идёт в `log.csv`.

Почему не CSV напрямую:

- в CSV есть `status`, `final_price`, `cancel_ts`, `reaction_ts` — их нельзя
  показывать, это исходы;
- фронту всё равно нужно считать `offsetMs`, `validUntil` и ETA подачи;
- JSON сразу типизирован и не требует парсера CSV на клиенте.

Если продукт требует именно CSV — см. раздел 9.

## 3. Типы данных

```ts
export type ZoneId = string; // "1".."57", "other"

export interface ShiftSummary {
  shiftId: number;
  driverId: number;
  shiftStart: string;       // "2025-12-01T00:00:00", локальное время
  shiftEnd: string;
  durationS: number;
  feedEvents: number;
  notificationEvents: number;
  ordersCount: number;
  hasFinalSegment: boolean;
}

export interface OrderView {
  orderId: number;
  fromZone: ZoneId;
  toZone: ZoneId;
  tripDistanceM: number;
  tripDurationS: number;
  passengerPrice: number;
  recommendedPrice: number;
  priceRatio: number;       // passengerPrice / recommendedPrice
}

export interface FeedOffer {
  orderId: number;
  pickupM: number | null;   // расстояние по прямой, может отсутствовать
  pickupEtaS: number | null; // оценка времени подачи, считает бэкенд
}

export interface FeedEvent {
  type: "feed";
  ts: string;                 // "2025-12-01T00:01:16"
  offsetMs: number;           // от shiftStart
  validUntilOffsetMs: number; // до следующего снимка ленты
  driverZone: ZoneId;
  radiusM: number;
  offers: FeedOffer[];        // это ВЕСЬ текущий список, а не дельта
}

export interface NotificationEvent {
  type: "notification";
  ts: string;
  offsetMs: number;
  expiresAtOffsetMs: number;  // sent_ts + 10 секунд
  orderId: number;
  pickupM: number;
  pickupEtaS: number;
  price: number;              // цена из уведомления
  wave: number;               // номер волны рассылки
  driverZone: ZoneId;
}

export type TimelineEvent = FeedEvent | NotificationEvent;

export interface ShiftSimulation {
  shiftId: number;
  driverId: number;
  shiftStart: string;
  shiftEnd: string;
  finalSegmentStart: string | null;
  orders: Record<string, OrderView>; // ключ — orderId строкой
  events: TimelineEvent[];           // отсортированы по offsetMs
}
```

### Важно про `FeedEvent`

Лента хранится снимками. `FeedEvent.offers` — это **полное текущее
состояние** ленты, а не «добавились заказы». Фронт должен **заменить**
список карточек, а не дописать в конец.

Пустой `offers` означает, что лента очистилась — карточки надо убрать.

## 4. Пример JSON

```json
{
  "shiftId": 40792,
  "driverId": 250,
  "shiftStart": "2025-12-01T00:00:00",
  "shiftEnd": "2025-12-01T08:00:00",
  "finalSegmentStart": "2025-12-01T07:45:00",
  "orders": {
    "1644959": {
      "orderId": 1644959,
      "fromZone": "44",
      "toZone": "53",
      "tripDistanceM": 3200,
      "tripDurationS": 540,
      "passengerPrice": 200,
      "recommendedPrice": 150,
      "priceRatio": 1.33
    }
  },
  "events": [
    {
      "type": "feed",
      "ts": "2025-12-01T00:00:14",
      "offsetMs": 14000,
      "validUntilOffsetMs": 65000,
      "driverZone": "44",
      "radiusM": 15000,
      "offers": [
        { "orderId": 1644959, "pickupM": 1000, "pickupEtaS": 272 }
      ]
    },
    {
      "type": "notification",
      "ts": "2025-12-01T00:00:17",
      "offsetMs": 17000,
      "expiresAtOffsetMs": 27000,
      "orderId": 1695479,
      "pickupM": 28,
      "pickupEtaS": 133,
      "price": 210,
      "wave": 1,
      "driverZone": "37"
    }
  ]
}
```

## 5. Проигрывание

1. Ставим таймер от `shiftStart`.
2. На каждом шаге показываем события с `offsetMs <= currentOffsetMs`.
3. Последний `FeedEvent` задаёт текущую ленту; его `validUntilOffsetMs`
   говорит, когда лента устареет.
4. `NotificationEvent` показываем как баннер до `expiresAtOffsetMs`.
5. `orders` — справочник. Заказ показываем только если он есть в текущем
   `FeedEvent` или в активном уведомлении.

Скорость: `1x`, `2x`, `4x`. Пауза останавливает таймер, но не сбрасывает
состояние.

### Чего нельзя показывать

- `status`, `final_price`, `cancel_ts`, `reaction_ts`, `outcome`,
  `accept_ts`, `done_ts`;
- `rides` и `earnings` из `shifts.csv` до конца смены;
- заказы из будущего, пока их `offsetMs` не наступил.

Финальный кусок смены специально приходит без исходов. Если в JSON
появилось поле `status` — это ошибка бэкенда.

## 6. WebSocket: события для Recommendation Service

Подключение: `ws://<host>/ws`. Серверная реализация —
`internal/controller/ws`, запускается вместе с HTTP (`--http-addr`).

Фронт проигрывает смену и на каждом событии отправляет его в сервис.
Сервис отвечает репликой или молчит.

`session.ready` говорит, что доступно:

- `stt: true` — сервис умеет распознавать `audio.command`;
- `tts: true` — в `assistant.phrase` будет `audioUrl` с WAV.

В `decision`-режиме `tts = false`: команды распознаются, но ответы идут
только текстом.

### Клиент → сервер

```ts
type ClientMessage =
  | {
      type: "session.start";
      shiftId: number;
      driverId: number;
      mode: "speech" | "decision";
    }
  | { type: "feed"; event: FeedEvent }
  | { type: "notification"; event: NotificationEvent }
  | { type: "driver.command"; text: string; ts: string }
  | {
      type: "audio.command";
      audioBase64: string; // WAV или PCM16 mono, лучше 16 кГц
      sampleRate: number;  // 16000, если не уверен
      ts: string;
    }
  | { type: "settings.update"; settings: DriverSettingsView }
  | { type: "playback.pause" }
  | { type: "playback.resume" }
  | { type: "playback.speed"; speed: number };
```

### Сервер → клиент

```ts
interface DriverSettingsView {
  minPrice: number;
  desiredEarningsPerHour: number;
  maxOrderDistanceM: number; // ограничение на длину поездки
  maxPickupM: number;        // ограничение на подачу («не дальше 3 км»)
  ignoreZones: ZoneId[];
  priorityZones: ZoneId[];
  minPassengerRating: number; // 0..5
  dailyEarningsGoal: number;  // 0 = без цели
  voiceEnabled: boolean;      // false = без TTS, только текст + подсветка
  disablePersonalSettings: boolean; // true = только глобальная формула
}

type ServerMessage =
  | {
      type: "session.ready";
      sessionId: string;
      tts: boolean; // true — в assistant.phrase будет audioUrl
      stt: boolean; // true — можно отправлять audio.command
      settings: DriverSettingsView;
    }
  | {
      type: "assistant.phrase";
      sessionId: string;
      orderId: number | null;
      action: "recommend" | "bid" | "announce" | "info" | "advice";
      text: string;
      bid: number;       // ставка водителя (обычно цена пассажира)
      source?: "feed" | "notification"; // откуда пришёл заказ
      reservation?: number; // минимальная цена, устраивающая водителя
      winChance?: number;   // 0..1, исторический шанс выиграть
      ts: string;        // время события
      startedAt: string; // реальное время начала речи
      audioUrl?: string; // data:audio/wav;base64,... если tts = true
    }
  | {
      // Что услышал Vosk. Пустой text — ассистент ответит «Не расслышал».
      type: "session.transcript";
      sessionId: string;
      text: string;
      final: boolean;
      ts: string;
      engine?: string;   // "vosk"
      latencyMs?: number; // 230 и т.п.
    }
  | {
      type: "session.state";
      quiet: boolean;    // тихий режим
      speaking: boolean; // сейчас говорит
      queue: number;     // сколько фраз в очереди
    }
  | {
      // Счётчики смены для панели логов. Приходят после feed/notification
      // и при старте, только когда изменились.
      type: "session.stats";
      sessionId: string;
      stats: {
        ordersTotal: number;   // заказов в смене
        ordersSeen: number;    // уникальных уже оценено
        profitable: number;    // выгодных среди оценённых
        recommended: number;
        almost: number;
        recommendedFeed: number;         // «бери» из ленты
        recommendedNotification: number; // «бери» из уведомлений
      };
    }
  | {
      // Пришло после команды «только от 300», «не дальше 3 км»,
      // «в область не беру»: фронт обновляет панель настроек.
      type: "session.settings";
      sessionId: string;
      settings: DriverSettingsView;
    }
  | { type: "error"; code: string; message: string };
```

Пример:

```json
{
  "type": "assistant.phrase",
  "sessionId": "s-40792",
  "orderId": 1644959,
  "action": "recommend",
  "text": "Бери: 1.0 км, 200 ₽",
  "bid": 0,
  "ts": "2025-12-01T00:00:14",
  "startedAt": "2025-12-01T00:00:14.310"
}
```

`action`:

- `recommend` — ассистент советует взять; `bid` содержит цену,
  по которой стоит поставить (обычно равна цене пассажира);
- `bid` — заказ почти выгодный; `bid` содержит ставку, которая
  поднимает `rate` до порога водителя;
- `announce` — нейтрально озвучил, без совета (в текущей версии не
  используется для невыгодных);
- `info` — ответ на команду или подсказка;
- `advice` — проактивный совет: спрос по зоне/времени, напоминание
  об отдыхе. Не требует действия водителя.

Ответ на `driver.command` приходит как `assistant.phrase` с `action: "info"`
и `orderId` того заказа, к которому относилась команда (`null`, если
активного заказа нет). `bid` заполняется для команды «ставь». Команды
«тихо»/«говори» дополнительно меняют `session.state.quiet`, а команды
настроек — присылают `session.settings`.

### Аудио

`audio.command`:

- принимает WAV или сырой PCM16 mono;
- лучше 16 кГц;
- `audioBase64` — обычный base64 без `data:`-префикса;
- максимум 1 МиБ аудио (примерно 30 секунд);
- `finishedAtMs` (необязательно) — реальное время окончания записи,
  unix ms. По нему в `log.csv` считается задержка ответа помощника;
- `auto` (необязательно) — микрофон включился сам после рекомендации.
  В этом режиме сервис принимает только «бери», «пропусти» и «ставь N»,
  чтобы случайный шум не менял настройки.

Порядок ответа:

```text
session.transcript  — что услышали
assistant.phrase    — что ответил ассистент (с audioUrl, если tts)
session.state       — состояние озвучки
session.settings    — если команда меняла настройки
```

`assistant.phrase.audioUrl` — это data URL:

```text
data:audio/wav;base64,UklGR...
```

Браузер может сразу передать его в `new Audio(audioUrl)`.

## 7. Экраны и данные для дизайнера

### Экран выбора смены

Карточка смены:

- `shiftId`, `driverId`;
- дата и время `shiftStart`–`shiftEnd`;
- длительность;
- число заказов `ordersCount`;
- есть ли финальный кусок (`hasFinalSegment`).

### Экран симуляции

| элемент | данные |
|---|---|
| Шапка | `shiftId`, `driverId`, текущее время, скорость, пауза, статус соединения |
| Лента | `FeedEvent.offers` + `orders[orderId]` |
| Карточка заказа | цена, рекомендованная цена, `priceRatio`, подача `pickupM` / `pickupEtaS`, поездка `tripDistanceM` / `tripDurationS`, зоны `fromZone` → `toZone` |
| Баннер уведомления | `price`, `pickupM`, `pickupEtaS`, обратный отсчёт до `expiresAtOffsetMs` |
| Панель ассистента | `action`, `text`, `orderId`, `bid`, состояние `speaking` |
| Микрофон | состояние: idle / listening / thinking / speaking / quiet |
| Счётчик «пропущено» | считает фронт: сколько заказов ушло из ленты без действия водителя |
| Финальный кусок | бейдж «Финальный кусок — без исходов» по `finalSegmentStart` |

Состояния:

- загрузка смены;
- пустая лента;
- нет соединения с Recommendation Service;
- тихий режим;
- ассистент говорит / слушает / думает;
- ошибка TTS (если `tts=true`, а аудио не пришло).

Тексты ассистента короткие: 3–8 слов. Дизайн должен вмещать
`"Бери: 1.0 км, 200 ₽"` без переноса в две строки на типичной карточке.

## 8. Если фронт всё-таки грузит CSV

Только **санитизированные** файлы. Сырые CSV кейса не отдавать.

| файл | колонки |
|---|---|
| `shifts.csv` | `shift_id, driver_id, shift_start, shift_end` |
| `feed_snapshots.csv` | `shift_id, driver_id, ts, driver_zone, radius_m, order_ids, pickup_m` |
| `smart_notifications.csv` | `shift_id, driver_id, order_id, sent_ts, driver_zone, price, pickup_m, wave` |
| `orders.csv` | `order_id, created_ts, from_zone, to_zone, trip_distance_m, trip_duration_s, passenger_price, recommended_price` |

Не отдавать `bids.csv` и колонки `status`, `final_price`, `cancel_ts`,
`reaction_ts`, `outcome`, `accept_ts`, `done_ts`, `rides`, `earnings`.

Фронту придётся самому:

- считать `offsetMs` от `shiftStart`;
- считать `validUntilOffsetMs` как `ts` следующего снимка;
- считать `expiresAtOffsetMs = sent_ts + 10s`;
- оценивать `pickupEtaS` (или показывать только километры);
- объединять ленту и уведомления в один таймлайн.

Поэтому JSON-эндпоинт предпочтительнее.

## 9. Открытые вопросы

1. **TTS:** сервер отдаёт `audioUrl` или фронт озвучивает текст браузерным
   TTS? Для задержки лучше серверный TTS, но тогда нужен аудиоканал.
2. **Список смен:** отдаём все 35 705 смен или только подготовленные для
   демо? Для демо — короткий список.
3. **Авторизация:** для хакатона не нужна, для продукта — нужна.
4. **Финальный кусок:** показывать ли таймер «до конца куска» или просто
   бейдж?
