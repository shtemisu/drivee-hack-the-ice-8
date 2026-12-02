import type { AssistantAction, Order } from "../types";
import { AiStarsIcon, RouteIcon, WaveformIcon } from "./Icons";

type Props = {
  order: Order | undefined;
  action: AssistantAction;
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

export function AssistantPanel({ order, action, onOffer, onSkip }: Props) {
  const disabled = action !== "idle" || !order;
  const offerLabel =
    action === "sent" ? "Ставка отправлена" : order ? `Предложить ${order.suggest} ₽` : "Предложить";

  let content;
  if (action === "sent" && order) {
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

      <div className="assistant__voice">
        <WaveformIcon className="waveform" />
        <span>Вы: «Ставь {order?.suggest ?? 350}»</span>
      </div>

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
