import type { NotificationEvent, Order } from "../types";

type Props = {
  notification: NotificationEvent;
  order?: Order;
  offsetMs: number;
  acceptEnabled: boolean;
  onSelect: () => void;
  onAccept: () => void;
};

export function NotificationBanner({
  notification,
  order,
  offsetMs,
  acceptEnabled,
  onSelect,
  onAccept,
}: Props) {
  const secondsLeft = Math.max(
    0,
    Math.ceil((notification.expiresAtOffsetMs - offsetMs) / 1000),
  );
  const pickupKm = (notification.pickupM / 1000).toFixed(1);

  return (
    <aside className="notif" role="alert" aria-live="assertive">
      <div className="notif__head">
        <span className="notif__badge">Смарт-уведомление</span>
        <span className="notif__timer">{secondsLeft} с</span>
      </div>

      <div className="notif__body">
        <div>
          <p className="notif__price">{notification.price} ₽</p>
          <p className="notif__meta">
            Подача {pickupKm} км
            {order ? ` · маршрут ${order.tripDistance}` : ""}
          </p>
          {order && (
            <p className="notif__route">
              {order.from} → {order.to}
            </p>
          )}
        </div>
        <div className="notif__actions">
          <button className="notif__ghost" type="button" onClick={onSelect}>
            Открыть
          </button>
          {acceptEnabled && (
            <button className="btn btn--primary notif__accept" type="button" onClick={onAccept}>
              Принять
            </button>
          )}
        </div>
      </div>
    </aside>
  );
}
