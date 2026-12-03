// Типы из docs/frontend_contract.md.

export type ZoneId = string; // "1".."57", "other"

export interface ShiftSummary {
  shiftId: number;
  driverId: number;
  shiftStart: string;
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
  priceRatio: number;
}

export interface FeedOffer {
  orderId: number;
  pickupM: number | null;
  pickupEtaS: number | null;
}

export interface FeedEvent {
  type: "feed";
  ts: string;
  offsetMs: number;
  validUntilOffsetMs: number;
  driverZone: ZoneId;
  radiusM: number;
  offers: FeedOffer[];
}

export interface NotificationEvent {
  type: "notification";
  ts: string;
  offsetMs: number;
  expiresAtOffsetMs: number;
  orderId: number;
  pickupM: number;
  pickupEtaS: number;
  price: number;
  wave: number;
  driverZone: ZoneId;
}

export type TimelineEvent = FeedEvent | NotificationEvent;

export interface ShiftSimulation {
  shiftId: number;
  driverId: number;
  shiftStart: string;
  shiftEnd: string;
  finalSegmentStart: string | null;
  orders: Record<string, OrderView>;
  events: TimelineEvent[];
}

export interface DriverSettingsView {
  minPrice: number;
  desiredEarningsPerHour: number;
  maxOrderDistanceM: number;
  maxPickupM: number;
  ignoreZones: ZoneId[];
  priorityZones: ZoneId[];
  minPassengerRating: number;
  dailyEarningsGoal: number;
}

export type AssistantAction = "idle" | "sent" | "skipped";

// --- WebSocket -------------------------------------------------------

export type ClientMessage =
  | { type: "session.start"; shiftId: number; driverId: number; mode: "speech" | "decision" }
  | { type: "feed"; event: FeedEvent }
  | { type: "notification"; event: NotificationEvent }
  | { type: "driver.command"; text: string; ts: string }
  | { type: "audio.command"; audioBase64: string; sampleRate: number; ts: string }
  | { type: "settings.update"; settings: DriverSettingsView }
  | { type: "playback.pause" }
  | { type: "playback.resume" }
  | { type: "playback.speed"; speed: number };

export interface PhraseMessage {
  type: "assistant.phrase";
  sessionId: string;
  orderId: number | null;
  action: "recommend" | "bid" | "announce" | "info" | "advice";
  text: string;
  bid: number;
  ts: string;
  startedAt: string;
  audioUrl?: string;
}

export interface TranscriptMessage {
  type: "session.transcript";
  sessionId: string;
  text: string;
  final: boolean;
  ts: string;
  engine?: string;
  latencyMs?: number;
}

export interface StateMessage {
  type: "session.state";
  quiet: boolean;
  speaking: boolean;
  queue: number;
}

export interface SettingsMessage {
  type: "session.settings";
  sessionId: string;
  settings: DriverSettingsView;
}

export interface ReadyMessage {
  type: "session.ready";
  sessionId: string;
  tts: boolean;
  stt: boolean;
  settings: DriverSettingsView;
}

export interface ErrorMessage {
  type: "error";
  code: string;
  message: string;
}

export type ServerMessage =
  | PhraseMessage
  | TranscriptMessage
  | StateMessage
  | SettingsMessage
  | ReadyMessage
  | ErrorMessage;

// --- Модель карточки на экране --------------------------------------

export interface Order {
  id: string;
  name: string;
  rating: string;
  from: string;
  to: string;
  pickupKm: string;
  price: number;
  suggest: number;
  distance: string;
  best?: boolean;
}
