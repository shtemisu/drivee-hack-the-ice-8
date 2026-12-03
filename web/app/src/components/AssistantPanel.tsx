import type {
  AssistantAction,
  Order,
  PhraseMessage,
  TranscriptMessage,
} from "../types";
import { AiStarsIcon, MicIcon, RouteIcon, WaveformIcon } from "./Icons";

type Props = {
  order: Order | undefined;
  phrase: PhraseMessage | undefined;
  recommendation: PhraseMessage | undefined;
  recommendationVisible: boolean;
  transcript: TranscriptMessage | undefined;
  action: AssistantAction;
  canAct: boolean;
  connection: "idle" | "connecting" | "open" | "closed";
  recording: boolean;
  micAvailable: boolean;
  micError?: string;
  serverError?: string;
  onMicStart: () => void;
  onMicStop: () => void;
  onOffer: () => void;
  onSkip: () => void;
};

function shortAddress(address: string) {
  return address
    .replace(/^улица\s+/i, "")
    .replace(/,/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

export function AssistantPanel({
  order,
  phrase,
  recommendation,
  recommendationVisible,
  transcript,
  action,
  canAct,
  connection,
  recording,
  micAvailable,
  micError,
  serverError,
  onMicStart,
  onMicStop,
  onOffer,
  onSkip,
}: Props) {
  const disabled = !canAct || action !== "idle" || !order;
  const offerLabel =
    action === "accepted"
      ? "Заказ принят"
      : action === "sent"
        ? "Ставка отправлена"
        : order
          ? recommendation?.action === "bid"
            ? `Предложить ${order.suggest} ₽`
            : `Принять за ${order.price} ₽`
          : "Принять";
  const heard = transcript?.text.trim();
  const voiceError = micError || serverError;
  const voiceText = recording
    ? "Слушаю… отпустите, чтобы отправить"
    : voiceError
      ? voiceError
      : heard
        ? `Вы: «${heard}»`
        : micAvailable
          ? "Нажмите и удерживайте, чтобы сказать"
          : "Подключаю ассистента…";

  let content;
  if (recommendation) {
    content = (
      <div
        key={`${recommendation.startedAt}-${recommendation.orderId}`}
        className={`assistant__recommendation${recommendationVisible ? "" : " is-hidden"}`}
      >
        <p>
          <strong>{recommendation.text}</strong>
        </p>
        {order && (
          <p className="assistant__order">
            Подача {order.distance} · маршрут {order.tripDistance} · {order.from} →{" "}
            {order.to}
          </p>
        )}
        {recommendation.action === "bid" && (
          <p className="assistant__suggest">Станет выгодным</p>
        )}
        {recommendation.winChance !== undefined && (
          <p className="assistant__suggest">
            Шанс выиграть ~{Math.round(recommendation.winChance * 100)}%
            {recommendation.reservation !== undefined
              ? ` · минимум водителя ${recommendation.reservation} ₽`
              : ""}
          </p>
        )}
      </div>
    );
  } else if (phrase && phrase.action !== "recommend" && phrase.action !== "bid") {
    content = (
      <p>
        <strong>{phrase.text}</strong>
      </p>
    );
  } else if (action === "accepted" && order) {
    content = (
      <>
        <p>
          <strong>Заказ принят</strong>
        </p>
        <p className="assistant__suggest">Ждём следующий</p>
      </>
    );
  } else if (action === "sent" && order) {
    content = (
      <>
        <p>
          <strong>Ставка {order.suggest} ₽ отправлена</strong>
        </p>
        <p className="assistant__suggest">Ждём ответ пассажира</p>
      </>
    );
  } else if (action === "skipped") {
    content = (
      <>
        <p>
          <strong>Заказ пропущен</strong>
        </p>
        <p className="assistant__suggest">Ждём следующий</p>
      </>
    );
  } else if (order) {
    content = (
      <>
        <p>
          <strong>{shortAddress(order.from)}</strong>, подача {order.pickupKm} км, {order.price} ₽.
        </p>
        <p className="assistant__suggest">Предложи {order.suggest}</p>
      </>
    );
  } else if (connection === "connecting" || connection === "idle") {
    content = <p>Подключаю ассистента…</p>;
  } else if (connection === "closed") {
    content = <p>Нет связи с ассистентом</p>;
  } else {
    content = <p>Ждём выгодный заказ…</p>;
  }

  return (
    <section className="assistant" aria-label="ИИ-ассистент">
      <div className="assistant__head">
        <div className="assistant__logo" aria-hidden="true">
          <AiStarsIcon />
        </div>
        <div className="assistant__text">{content}</div>
      </div>

      <button
        className="assistant__bids"
        type="button"
        aria-label="Заказы со ставками"
        title="Заказы со ставками"
      />

      <button
        className={`assistant__voice${recording ? " is-recording" : ""}`}
        type="button"
        disabled={!micAvailable && !recording}
        aria-pressed={recording}
        aria-label={recording ? "Остановить запись" : "Сказать голосом"}
        title={
          recording
            ? "Отпустите, чтобы отправить"
            : voiceError || (micAvailable ? "Нажмите и удерживайте" : "Нет соединения с сервисом")
        }
        onPointerDown={(event) => {
          event.preventDefault();
          event.currentTarget.setPointerCapture(event.pointerId);
          onMicStart();
        }}
        onPointerUp={(event) => {
          event.preventDefault();
          onMicStop();
        }}
        onPointerCancel={onMicStop}
        onKeyDown={(event) => {
          if (event.key === " " || event.key === "Enter") {
            event.preventDefault();
            onMicStart();
          }
        }}
        onKeyUp={(event) => {
          if (event.key === " " || event.key === "Enter") {
            event.preventDefault();
            onMicStop();
          }
        }}
      >
        {recording ? <WaveformIcon className="waveform" /> : <MicIcon className="waveform" />}
        <span aria-live="polite">{voiceText}</span>
      </button>

      <div className="assistant__footer">
        <button className="btn btn--primary" type="button" disabled={disabled} onClick={onOffer}>
          {offerLabel}
        </button>
        <button className="btn btn--ghost" type="button" disabled={disabled} onClick={onSkip}>
          Пропустить
        </button>
      </div>

      <button className="route-btn" type="button" aria-label="Маршрут">
        <RouteIcon />
      </button>
    </section>
  );
}
