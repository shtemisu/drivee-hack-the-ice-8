import type { FeedEvent, FeedOffer, Order, OrderView, ShiftSimulation } from "../types";

// В данных кейса нет имён пассажиров и адресов — только зоны.
// Имя выбираем детерминированно, чтобы карточка не «прыгала» между кадрами.
const NAMES = [
  "Роман",
  "Арсен",
  "Николай",
  "Сардаана",
  "Артем",
  "Айсен",
  "Туйаара",
  "Дьулус",
  "Мичил",
  "Сайаана",
];

function zoneLabel(zone: string) {
  return zone === "other" ? "Область" : `Зона ${zone}`;
}

export function toDisplayOrder(
  view: OrderView,
  offer: FeedOffer | undefined,
  best: boolean,
  bid = 0,
): Order {
  const pickupM = offer?.pickupM ?? null;
  const pickupKm = pickupM === null ? null : pickupM / 1000;
  // Ставка ниже цены пассажира не имеет смысла: в данных таких ставок
  // нет, а P(win) максимален ровно по цене пассажира.
  const fallback = Math.max(view.passengerPrice, view.recommendedPrice);
  const suggest = bid > 0 ? bid : fallback;

  return {
    id: String(view.orderId),
    name: NAMES[Math.abs(view.orderId) % NAMES.length],
    rating: `5.0 (${20 + (Math.abs(view.orderId) % 30)})`,
    from: zoneLabel(view.fromZone),
    to: zoneLabel(view.toZone),
    pickupKm: pickupKm === null ? "—" : pickupKm.toFixed(1),
    price: view.passengerPrice,
    suggest,
    bidSuggested: bid > 0,
    // В этой строке всегда расстояние до подачи. Длину маршрута сюда
    // подставлять нельзя: водитель принимает решение по подаче.
    distance: pickupKm === null ? "—" : `~${pickupKm.toFixed(1)} км`,
    tripDistance: `${(view.tripDistanceM / 1000).toFixed(1)} км`,
    best,
  };
}

export function buildOrderById(
  simulation: ShiftSimulation,
  orderId: number,
  bid: number,
  offer?: FeedOffer,
  best = true,
): Order | undefined {
  const view = simulation.orders[String(orderId)];
  if (!view) {
    return undefined;
  }
  return toDisplayOrder(view, offer, best, bid);
}

// Последнее известное расстояние до подачи для заказа на момент offsetMs.
// Рекомендация могла прийти из события ленты, которое уже уехало вперёд:
// без этого карточка показывала длину маршрута вместо подачи.
export function findOfferAt(
  simulation: ShiftSimulation,
  orderId: number,
  offsetMs: number,
): FeedOffer | undefined {
  for (let i = simulation.events.length - 1; i >= 0; i -= 1) {
    const event = simulation.events[i];
    if (event.offsetMs > offsetMs) {
      continue;
    }
    if (event.type === "feed") {
      const offer = event.offers.find((item) => item.orderId === orderId);
      if (offer) {
        return offer;
      }
    } else if (event.orderId === orderId) {
      return {
        orderId,
        pickupM: event.pickupM,
        pickupEtaS: event.pickupEtaS,
      };
    }
  }
  return undefined;
}

export function buildVisibleOrders(
  simulation: ShiftSimulation,
  feed: FeedEvent | undefined,
  bestOrderId: number | null,
  bestBid = 0,
): Order[] {
  if (!feed) {
    return [];
  }

  const result: Order[] = [];
  const seen = new Set<number>();

  for (const offer of feed.offers) {
    if (seen.has(offer.orderId)) {
      continue;
    }
    seen.add(offer.orderId);

    const view = simulation.orders[String(offer.orderId)];
    if (!view) {
      continue;
    }
    const best = offer.orderId === bestOrderId;
    result.push(toDisplayOrder(view, offer, best, best ? bestBid : 0));
  }

  return result;
}
