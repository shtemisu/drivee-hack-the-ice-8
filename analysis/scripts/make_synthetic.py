#!/usr/bin/env python3
"""Генератор синтетического датасета в формате кейса.

Нужен, чтобы проверить пайплайн до появления настоящих CSV. Данные
правдоподобные по структуре, но НЕ по закономерностям: выводы на них
ничего не говорят о реальном правиле «выгодный».

    python analysis/scripts/make_synthetic.py --out data/synthetic

Пишет 7 файлов: shifts, feed_snapshots, smart_notifications, orders, bids,
zone_demand, zone_distances.
"""

from __future__ import annotations

import argparse
import bisect
import datetime as dt
import math
from pathlib import Path

import numpy as np
import pandas as pd

TS = "%Y-%m-%d %H:%M:%S"


def _build_zone_distances(rng, zones) -> dict[tuple[str, str], float]:
    base = {}
    for i, a in enumerate(zones):
        for b in zones[i + 1:]:
            if a == "other" or b == "other":
                km = float(rng.uniform(12, 25))
            else:
                km = float(rng.uniform(1.5, 12))
            base[(a, b)] = km
            base[(b, a)] = km
    for zone in zones:
        base[(zone, zone)] = 0.5
    return base


def generate(out_dir: Path, seed: int = 7, days: int = 10, drivers: int = 24,
             orders_per_day: int = 120) -> None:
    rng = np.random.default_rng(seed)
    zones = [f"Z{i}" for i in range(1, 9)] + ["other"]
    zone_weights = np.array([3, 2.5, 3, 2, 2.5, 2, 1.5, 1.5, 0.7])
    zone_weights = zone_weights / zone_weights.sum()

    start = dt.date(2025, 11, 3)  # понедельник
    date_list = [start + dt.timedelta(days=i) for i in range(days)]
    distances = _build_zone_distances(rng, zones)

    driver_ids = [f"D{i:03d}" for i in range(1, drivers + 1)]
    skill = {driver: float(np.exp(rng.normal(0, 0.22))) for driver in driver_ids}

    # ---------- смены: сначала только время, заработок посчитаем по ставкам ----------
    shifts = []
    shift_by_day: dict[dt.date, list[dict]] = {day: [] for day in date_list}
    for day in date_list:
        for driver in driver_ids:
            if rng.random() < 0.25:
                continue
            start_ts = dt.datetime.combine(day, dt.time(7, 0)) + dt.timedelta(
                minutes=int(rng.integers(0, 180))
            )
            hours = float(rng.uniform(6, 10))
            end_ts = start_ts + dt.timedelta(hours=hours)
            row = {
                "shift_id": f"S{len(shifts):05d}",
                "driver_id": driver,
                "shift_start": start_ts,
                "shift_end": end_ts,
                "rides": 0,
                "earnings": 0.0,
                "zone": str(rng.choice(zones[:-1], p=zone_weights[:-1] / zone_weights[:-1].sum())),
            }
            shifts.append(row)
            shift_by_day[day].append(row)

    # ---------- зоны и заказы ----------
    zone_demand_rows = []
    for day in date_list:
        for zone, weight in zip(zones, zone_weights):
            for slot in range(96):
                hour = slot / 4.0
                profile = 0.4 + 0.9 * math.exp(-((hour - 9) ** 2) / 6) + 1.1 * math.exp(
                    -((hour - 19) ** 2) / 6
                )
                lam = max(0.05, 5.5 * weight * profile)
                orders_n = int(rng.poisson(lam))
                rides_n = int(rng.binomial(orders_n, 0.72))
                cancelled_n = int(rng.binomial(max(orders_n - rides_n, 0), 0.35))
                drivers_n = int(max(1, rng.poisson(6 * weight * profile)))
                zone_demand_rows.append(
                    {
                        "zone": zone,
                        "slot_start": dt.datetime.combine(day, dt.time())
                        + dt.timedelta(minutes=15 * slot),
                        "orders": orders_n,
                        "rides": rides_n,
                        "cancelled_no_driver": cancelled_n,
                        "avg_passenger_price": round(float(320 + 40 * weight + rng.normal(0, 25)), 1),
                        "drivers_in_feed": drivers_n,
                        "drivers_with_bids": int(rng.binomial(drivers_n, 0.55)),
                    }
                )

    orders: list[dict] = []
    for day in date_list:
        n = int(orders_per_day * float(rng.uniform(0.85, 1.15)))
        created = sorted(
            dt.datetime.combine(day, dt.time(7, 0))
            + dt.timedelta(minutes=float(rng.uniform(0, 15 * 60)))
            for _ in range(n)
        )
        for ts in created:
            from_zone = str(rng.choice(zones, p=zone_weights))
            to_zone = str(rng.choice(zones, p=zone_weights))
            km = distances[(from_zone, to_zone)] * float(rng.uniform(0.85, 1.2))
            km = max(km, 0.8)
            distance_m = int(km * 1000)
            speed_kmh = float(rng.uniform(18, 38))
            duration_s = int(km / speed_kmh * 3600)
            passenger_price = float(max(100, round((90 + km * 38) * rng.uniform(0.8, 1.3) / 10) * 10))
            recommended_price = float(
                max(100, round(passenger_price * rng.uniform(0.88, 1.08) / 10) * 10)
            )
            done = rng.random() < 0.72
            orders.append(
                {
                    "order_id": f"O{len(orders):06d}",
                    "created_ts": ts,
                    "from_zone": from_zone,
                    "to_zone": to_zone,
                    "trip_distance_m": distance_m,
                    "trip_duration_s": duration_s,
                    "passenger_price": passenger_price,
                    "recommended_price": recommended_price,
                    "status": "done" if done else "cancel",
                    "final_price": passenger_price if done else np.nan,
                    "cancel_ts": (ts + dt.timedelta(seconds=int(rng.uniform(60, 600))))
                    if not done
                    else None,
                }
            )

    # выбросы, которые обязан отсечь cleaning
    for index, (duration, distance) in zip(
        rng.choice(len(orders), size=6, replace=False),
        [(30, 400), (25, 300), (5 * 3600, 40000), (4 * 3600, 60000), (40, 150000), (3600, 120000)],
    ):
        orders[int(index)]["trip_duration_s"] = duration
        orders[int(index)]["trip_distance_m"] = distance

    # пересоздания: копия отмененного заказа через 20-90 секунд
    cancellations = [order for order in orders if order["status"] == "cancel"]
    for order in list(rng.choice(len(cancellations), size=8, replace=False)):
        source = cancellations[int(order)]
        clone = dict(source)
        clone["order_id"] = f"O{len(orders):06d}"
        clone["created_ts"] = source["cancel_ts"] + dt.timedelta(
            seconds=int(rng.uniform(20, 90))
        )
        clone["cancel_ts"] = clone["created_ts"] + dt.timedelta(seconds=300)
        orders.append(clone)

    orders.sort(key=lambda row: row["created_ts"])
    orders_by_day: dict[dt.date, list[dict]] = {day: [] for day in date_list}
    for order in orders:
        orders_by_day[order["created_ts"].date()].append(order)
    for day in orders_by_day:
        orders_by_day[day].sort(key=lambda row: row["created_ts"])

    # ---------- лента и уведомления ----------
    feed_rows = []
    exposure_rows: list[dict] = []  # (shift, driver, order, ts, pickup_m, source)

    for shift in shifts:
        day = shift["shift_start"].date()
        day_orders = orders_by_day.get(day, [])
        created_index = [order["created_ts"] for order in day_orders]
        driver_zone = shift["zone"]
        previous_signature = None
        ts = shift["shift_start"]
        while ts < shift["shift_end"]:
            lo = bisect.bisect_left(created_index, ts - dt.timedelta(minutes=30))
            hi = bisect.bisect_right(created_index, ts)
            candidates = []
            for order in day_orders[lo:hi]:
                if order["from_zone"] != driver_zone and rng.random() > 0.15:
                    continue
                if order["cancel_ts"] is not None and order["cancel_ts"] <= ts:
                    continue
                age_s = max(1.0, (ts - order["created_ts"]).total_seconds())
                pickup = int(
                    max(150.0, 4500.0 * math.exp(-age_s / 900.0) * float(rng.uniform(0.75, 1.3)))
                )
                candidates.append((pickup, order["order_id"]))
            candidates.sort()
            candidates = candidates[:5]
            signature = tuple(
                (order_id, pickup // 100) for pickup, order_id in candidates
            )
            if candidates and signature != previous_signature:
                feed_rows.append(
                    {
                        "shift_id": shift["shift_id"],
                        "driver_id": shift["driver_id"],
                        "ts": ts,
                        "driver_zone": driver_zone,
                        "radius_m": 5000,
                        "order_ids": ";".join(order_id for _, order_id in candidates),
                        "pickup_m": ";".join(str(pickup) for pickup, _ in candidates),
                    }
                )
                previous_signature = signature
                for pickup, order_id in candidates:
                    exposure_rows.append(
                        {
                            "shift_id": shift["shift_id"],
                            "driver_id": shift["driver_id"],
                            "order_id": order_id,
                            "ts": ts,
                            "pickup_m": pickup,
                            "source": "feed",
                        }
                    )
            ts += dt.timedelta(minutes=5)

    # уведомления
    notification_rows = []
    shifts_by_day = {
        day: [shift for shift in shift_list] for day, shift_list in shift_by_day.items()
    }
    for order in orders:
        if rng.random() > 0.18:
            continue
        day = order["created_ts"].date()
        pool = [shift for shift in shifts_by_day.get(day, []) if shift["zone"] == order["from_zone"]]
        if not pool:
            continue
        shift = pool[int(rng.integers(0, len(pool)))]
        sent_ts = order["created_ts"] + dt.timedelta(seconds=int(rng.uniform(1, 20)))
        if not (shift["shift_start"] <= sent_ts <= shift["shift_end"]):
            continue
        status = str(rng.choice(["accept", "decline", "forward", "acceptFailed"], p=[0.4, 0.4, 0.1, 0.1]))
        pickup = int(max(150.0, rng.uniform(400, 4500)))
        notification_rows.append(
            {
                "shift_id": shift["shift_id"],
                "driver_id": shift["driver_id"],
                "order_id": order["order_id"],
                "sent_ts": sent_ts,
                "reaction_ts": None
                if status == "forward"
                else sent_ts + dt.timedelta(seconds=int(rng.uniform(2, 40))),
                "status": status,
                "driver_zone": shift["zone"],
                "price": order["passenger_price"],
                "pickup_m": pickup,
                "wave": str(rng.choice(["w1", "w2", "w3"])),
            }
        )
        exposure_rows.append(
            {
                "shift_id": shift["shift_id"],
                "driver_id": shift["driver_id"],
                "order_id": order["order_id"],
                "ts": sent_ts,
                "pickup_m": pickup,
                "source": "smartnotif",
            }
        )

    # ---------- ставки ----------
    order_index = {order["order_id"]: order for order in orders}
    shift_index = {shift["shift_id"]: shift for shift in shifts}
    exposures_by_order: dict[str, list[dict]] = {}
    for row in exposure_rows:
        exposures_by_order.setdefault(row["order_id"], []).append(row)

    bid_rows = []
    for order_id, exposure_list in exposures_by_order.items():
        order = order_index[order_id]
        # берем по одному (смена, водитель) — самое раннее появление
        seen: dict[tuple[str, str], dict] = {}
        for row in sorted(exposure_list, key=lambda item: item["ts"]):
            seen.setdefault((row["shift_id"], row["driver_id"]), row)
        candidates = list(seen.values())
        if not candidates:
            continue

        if order["status"] == "done":
            if rng.random() < 0.55:
                # опытные чаще выигрывают дорогие заказы
                candidates_sorted = sorted(
                    candidates,
                    key=lambda row: skill[row["driver_id"]]
                    * (1.0 + order["passenger_price"] / 1000.0),
                    reverse=True,
                )
                winner_row = candidates_sorted[0]
            else:
                winner_row = candidates[int(rng.integers(0, len(candidates)))]
            bid_ts = winner_row["ts"] + dt.timedelta(seconds=int(rng.uniform(5, 60)))
            pickup_direct = winner_row["pickup_m"]
            bid_rows.append(
                {
                    "order_id": order_id,
                    "driver_id": winner_row["driver_id"],
                    "shift_id": winner_row["shift_id"],
                    "bid_ts": bid_ts,
                    "source": winner_row["source"],
                    "bid_price": order["passenger_price"],
                    "pickup_m": int(pickup_direct * 1.3),
                    "pickup_s": int(120 + 0.16 * pickup_direct * 1.3 + rng.normal(0, 40)),
                    "outcome": "done",
                    "accept_ts": bid_ts + dt.timedelta(seconds=4),
                    "done_ts": bid_ts
                    + dt.timedelta(seconds=4 + int(order["trip_duration_s"] or 600)),
                }
            )
            others = [row for row in candidates if row is not winner_row]
            for other in others[:2]:
                bid_rows.append(
                    {
                        "order_id": order_id,
                        "driver_id": other["driver_id"],
                        "shift_id": other["shift_id"],
                        "bid_ts": other["ts"] + dt.timedelta(seconds=int(rng.uniform(5, 60))),
                        "source": other["source"],
                        "bid_price": order["passenger_price"] * float(rng.uniform(0.9, 1.1)),
                        "pickup_m": int(other["pickup_m"] * 1.3),
                        "pickup_s": int(120 + 0.16 * other["pickup_m"] * 1.3 + rng.normal(0, 40)),
                        "outcome": str(rng.choice(["outbid", "decline"], p=[0.7, 0.3])),
                        "accept_ts": None,
                        "done_ts": None,
                    }
                )
        else:
            for row in candidates[: int(rng.integers(1, 3))]:
                bid_rows.append(
                    {
                        "order_id": order_id,
                        "driver_id": row["driver_id"],
                        "shift_id": row["shift_id"],
                        "bid_ts": row["ts"] + dt.timedelta(seconds=int(rng.uniform(5, 60))),
                        "source": row["source"],
                        "bid_price": order["passenger_price"],
                        "pickup_m": int(row["pickup_m"] * 1.3),
                        "pickup_s": int(120 + 0.16 * row["pickup_m"] * 1.3 + rng.normal(0, 40)),
                        "outcome": str(rng.choice(["withdrawn", "cancel", "decline"])),
                        "accept_ts": None,
                        "done_ts": None,
                    }
                )

    # ---------- заработок смен по выигранным ставкам ----------
    for row in bid_rows:
        if row["outcome"] != "done":
            continue
        shift = shift_index[row["shift_id"]]
        shift["rides"] += 1
        shift["earnings"] += float(row["bid_price"])

    out_dir.mkdir(parents=True, exist_ok=True)

    def dump(rows: list[dict], name: str, columns: list[str]) -> None:
        frame = pd.DataFrame(rows, columns=columns)
        frame.to_csv(out_dir / f"{name}.csv", index=False, date_format=TS)

    dump(
        shifts,
        "shifts",
        ["shift_id", "driver_id", "shift_start", "shift_end", "rides", "earnings"],
    )
    dump(
        feed_rows,
        "feed_snapshots",
        ["shift_id", "driver_id", "ts", "driver_zone", "radius_m", "order_ids", "pickup_m"],
    )
    dump(
        notification_rows,
        "smart_notifications",
        [
            "shift_id", "driver_id", "order_id", "sent_ts", "reaction_ts", "status",
            "driver_zone", "price", "pickup_m", "wave",
        ],
    )
    dump(
        orders,
        "orders",
        [
            "order_id", "created_ts", "from_zone", "to_zone", "trip_distance_m",
            "trip_duration_s", "passenger_price", "recommended_price", "status",
            "final_price", "cancel_ts",
        ],
    )
    dump(
        bid_rows,
        "bids",
        [
            "order_id", "driver_id", "shift_id", "bid_ts", "source", "bid_price",
            "pickup_m", "pickup_s", "outcome", "accept_ts", "done_ts",
        ],
    )
    dump(
        zone_demand_rows,
        "zone_demand",
        [
            "zone", "slot_start", "orders", "rides", "cancelled_no_driver",
            "avg_passenger_price", "drivers_in_feed", "drivers_with_bids",
        ],
    )
    distance_rows = [
        {"zone_a": a, "zone_b": b, "distance_km": round(km, 2)}
        for (a, b), km in distances.items()
    ]
    dump(distance_rows, "zone_distances", ["zone_a", "zone_b", "distance_km"])

    print(f"Синтетика записана в {out_dir}")
    print(
        f"  смен={len(shifts)}, заказов={len(orders)}, снимков ленты={len(feed_rows)}, "
        f"уведомлений={len(notification_rows)}, ставок={len(bid_rows)}"
    )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", default="data/synthetic", help="куда писать CSV")
    parser.add_argument("--seed", type=int, default=7)
    parser.add_argument("--days", type=int, default=10)
    parser.add_argument("--drivers", type=int, default=24)
    parser.add_argument("--orders-per-day", type=int, default=120)
    args = parser.parse_args()

    root = Path(__file__).resolve().parents[2]
    out = Path(args.out)
    if not out.is_absolute():
        out = root / out
    generate(
        out,
        seed=args.seed,
        days=args.days,
        drivers=args.drivers,
        orders_per_day=args.orders_per_day,
    )


if __name__ == "__main__":
    main()
