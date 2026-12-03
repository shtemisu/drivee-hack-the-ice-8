import type { KeyboardEvent } from "react";
import type { Order } from "../types";
import { PersonIcon, SpeakerIcon, StarIcon } from "./Icons";

type Props = {
  order: Order;
  selected: boolean;
  onSelect: () => void;
};

export function OrderCard({ order, selected, onSelect }: Props) {
  const almost = order.bidSuggested && order.suggest > order.price;
  const className = [
    "order",
    order.best ? (almost ? "order--almost" : "order--best") : "",
    selected ? "is-selected" : "",
  ]
    .filter(Boolean)
    .join(" ");

  function handleKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      onSelect();
    }
  }

  return (
    <article
      className={className}
      data-order-id={order.id}
      role="button"
      tabIndex={0}
      onClick={onSelect}
      onKeyDown={handleKeyDown}
    >
      {order.best && (
        <div className={`order__best-badge${almost ? " order__best-badge--almost" : ""}`}>
          <SpeakerIcon />
          {almost ? `Почти · ставь ${order.suggest} ₽` : "Выгодный заказ"}
        </div>
      )}

      <div className="order__person">
        <div className="order__avatar" aria-hidden="true">
          <PersonIcon />
        </div>
        <span className="order__name">{order.name}</span>
        <span className="order__rating">
          <StarIcon />
          {order.rating}
        </span>
      </div>

      <div className="order__body">
        <p className="order__from">
          {order.from} <span className="order__city">(Якутск)</span>
        </p>
        <p className="order__to">
          {order.to} <span className="order__city">(Якутск)</span>
        </p>

        <div className="order__price">
          <span className="order__amount">{order.price} ₽</span>
          <span className="order__distance">{order.distance}</span>
        </div>
      </div>
    </article>
  );
}
