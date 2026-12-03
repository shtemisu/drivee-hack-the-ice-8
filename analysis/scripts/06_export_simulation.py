#!/usr/bin/env python3
"""Выгружает ShiftSimulation JSON для фронтенда симулятора.

Контракт: docs/frontend_contract.md.

Пример:
    analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 40792

Пишет:
    web/public/simulations/{shift_id}.json
    web/public/simulations/index.json
"""
from __future__ import annotations

import argparse
import json
from datetime import datetime, timedelta
from pathlib import Path

import duckdb

ROOT = Path(__file__).resolve().parents[2]
DATA = ROOT / "data"
DEFAULT_OUT = ROOT / "web" / "public" / "simulations"

TIME_FMT = "%Y-%m-%d %H:%M:%S"
ISO_FMT = "%Y-%m-%dT%H:%M:%S"

DEFAULT_CALIBRATION = {
    "intercept_s": 128.84,
    "slope_s_per_m": 0.143495,
    "min_s": 30.0,
    "max_s": 1800.0,
}


def parse_ts(value) -> datetime:
    if isinstance(value, datetime):
        return value
    return datetime.strptime(str(value).strip(), TIME_FMT)


def iso(value: datetime) -> str:
    return value.strftime(ISO_FMT)


def offset_ms(start: datetime, value: datetime) -> int:
    return int((value - start).total_seconds() * 1000)


def opt_int(value, default: int = 0) -> int:
    if value is None:
        return default
    if isinstance(value, int):
        return value
    value = str(value).strip()
    return int(value) if value else default


def split_list(value: str | None) -> list[str]:
    if value is None or value.strip() == "":
        return []
    return value.split(";")


def load_calibration(data_dir: Path) -> dict:
    path = data_dir / "processed" / "calibration.json"
    if not path.exists():
        return dict(DEFAULT_CALIBRATION)
    raw = json.loads(path.read_text(encoding="utf-8"))
    return {
        "intercept_s": float(raw.get("intercept_s", DEFAULT_CALIBRATION["intercept_s"])),
        "slope_s_per_m": float(raw.get("slope_s_per_m", DEFAULT_CALIBRATION["slope_s_per_m"])),
        "min_s": float(raw.get("apply_min_s", DEFAULT_CALIBRATION["min_s"])),
        "max_s": float(raw.get("apply_max_s", DEFAULT_CALIBRATION["max_s"])),
    }


def pickup_eta_s(pickup_m: int | None, calibration: dict) -> int | None:
    if pickup_m is None:
        return None
    value = calibration["intercept_s"] + calibration["slope_s_per_m"] * pickup_m
    value = max(calibration["min_s"], min(calibration["max_s"], value))
    return round(value)


def fetch_shift(con: duckdb.DuckDBPyConnection, shift_id: int, data_dir: Path):
    path = str(data_dir / "shifts.csv").replace("'", "''")
    return con.execute(
        f"""
SELECT shift_id, driver_id, shift_start, shift_end
FROM read_csv_auto('{path}')
WHERE CAST(shift_id AS BIGINT) = {shift_id}
"""
    ).fetchone()


def fetch_feed(con: duckdb.DuckDBPyConnection, shift_id: int, data_dir: Path):
    path = str(data_dir / "feed_snapshots.csv").replace("'", "''")
    return con.execute(
        f"""
SELECT ts, driver_zone, radius_m, order_ids, pickup_m, driver_id
FROM read_csv_auto('{path}', types={{'driver_zone': 'VARCHAR'}})
WHERE CAST(shift_id AS BIGINT) = {shift_id}
ORDER BY ts
"""
    ).fetchall()


def fetch_notifications(con: duckdb.DuckDBPyConnection, shift_id: int, data_dir: Path):
    path = str(data_dir / "smart_notifications.csv").replace("'", "''")
    return con.execute(
        f"""
SELECT sent_ts, order_id, price, pickup_m, wave, driver_zone, driver_id
FROM read_csv_auto('{path}', types={{'driver_zone': 'VARCHAR'}})
WHERE CAST(shift_id AS BIGINT) = {shift_id}
ORDER BY sent_ts
"""
    ).fetchall()


def fetch_orders(con: duckdb.DuckDBPyConnection, order_ids: set[int], data_dir: Path) -> dict:
    if not order_ids:
        return {}

    con.execute("CREATE TEMP TABLE IF NOT EXISTS wanted (id BIGINT)")
    con.execute("DELETE FROM wanted")
    con.executemany("INSERT INTO wanted VALUES (?)", [(i,) for i in sorted(order_ids)])

    path = str(data_dir / "orders.csv").replace("'", "''")
    rows = con.execute(
        f"""
SELECT
    CAST(o.order_id AS BIGINT) AS order_id,
    o.from_zone,
    o.to_zone,
    CAST(o.trip_distance_m AS BIGINT) AS trip_distance_m,
    CAST(o.trip_duration_s AS BIGINT) AS trip_duration_s,
    CAST(o.passenger_price AS BIGINT) AS passenger_price,
    CAST(o.recommended_price AS BIGINT) AS recommended_price
FROM read_csv_auto('{path}', types={{'from_zone': 'VARCHAR', 'to_zone': 'VARCHAR'}}) AS o
JOIN wanted AS w ON CAST(o.order_id AS BIGINT) = w.id
"""
    ).fetchall()

    result = {}
    for (
        order_id,
        from_zone,
        to_zone,
        trip_distance_m,
        trip_duration_s,
        passenger_price,
        recommended_price,
    ) in rows:
        ratio = round(passenger_price / recommended_price, 4) if recommended_price > 0 else 0
        result[str(order_id)] = {
            "orderId": int(order_id),
            "fromZone": from_zone or "other",
            "toZone": to_zone or "other",
            "tripDistanceM": int(trip_distance_m or 0),
            "tripDurationS": int(trip_duration_s or 0),
            "passengerPrice": int(passenger_price or 0),
            "recommendedPrice": int(recommended_price or 0),
            "priceRatio": ratio,
        }
    return result


def build(shift_id: int, final_minutes: int, data_dir: Path) -> tuple[dict, dict]:
    con = duckdb.connect()

    feed_rows = fetch_feed(con, shift_id, data_dir)
    notif_rows = fetch_notifications(con, shift_id, data_dir)

    # На финале выдают только фрагмент (feed/notifications/orders) без
    # shifts.csv. Тогда границы смены выводим из самих событий.
    shifts_path = data_dir / "shifts.csv"
    shift = fetch_shift(con, shift_id, data_dir) if shifts_path.exists() else None

    if shift is not None:
        _, driver_id, shift_start_raw, shift_end_raw = shift
        shift_start = parse_ts(shift_start_raw)
        shift_end = parse_ts(shift_end_raw)
    else:
        event_times = [parse_ts(row[0]) for row in feed_rows]
        event_times += [parse_ts(row[0]) for row in notif_rows]
        if not event_times:
            raise SystemExit(
                f"shift {shift_id} not found: no shifts.csv, feed or notifications in {data_dir}"
            )
        # В финальном фрагменте driver_id есть в feed/notifications,
        # даже если shifts.csv не выдали.
        driver_id = 0
        if feed_rows and feed_rows[0][5] is not None:
            driver_id = int(feed_rows[0][5])
        elif notif_rows and notif_rows[0][6] is not None:
            driver_id = int(notif_rows[0][6])
        shift_start = min(event_times)
        # Даём последнему событию побыть на экране несколько секунд.
        shift_end = max(event_times) + timedelta(seconds=10)

    calibration = load_calibration(data_dir)

    wanted: set[int] = set()
    feed_events: list[dict] = []

    for index, row in enumerate(feed_rows):
        ts_raw, driver_zone, radius_m, order_ids_raw, pickup_raw, _driver_id = row
        ts = parse_ts(ts_raw)
        ids = split_list(order_ids_raw)
        pickups = split_list(pickup_raw)

        offers = []
        seen: set[int] = set()
        for i, raw_id in enumerate(ids):
            raw_id = raw_id.strip()
            if raw_id == "":
                continue
            order_id = int(raw_id)
            if order_id in seen:
                continue
            seen.add(order_id)
            wanted.add(order_id)

            pickup_m = None
            if i < len(pickups) and pickups[i].strip() != "":
                pickup_m = int(pickups[i].strip())

            offers.append(
                {
                    "orderId": order_id,
                    "pickupM": pickup_m,
                    "pickupEtaS": pickup_eta_s(pickup_m, calibration),
                }
            )

        if index + 1 < len(feed_rows):
            valid_until = offset_ms(shift_start, parse_ts(feed_rows[index + 1][0]))
        else:
            valid_until = offset_ms(shift_start, shift_end)

        feed_events.append(
            {
                "type": "feed",
                "ts": iso(ts),
                "offsetMs": offset_ms(shift_start, ts),
                "validUntilOffsetMs": valid_until,
                "driverZone": driver_zone or "other",
                "radiusM": opt_int(radius_m),
                "offers": offers,
            }
        )

    notification_events: list[dict] = []
    for row in notif_rows:
        ts_raw, order_id, price, pickup_m, wave, driver_zone, _driver_id = row
        ts = parse_ts(ts_raw)
        order_id = int(order_id)
        wanted.add(order_id)
        pickup = opt_int(pickup_m)
        notification_events.append(
            {
                "type": "notification",
                "ts": iso(ts),
                "offsetMs": offset_ms(shift_start, ts),
                "expiresAtOffsetMs": offset_ms(shift_start, ts) + 10_000,
                "orderId": order_id,
                "pickupM": pickup,
                "pickupEtaS": pickup_eta_s(pickup, calibration),
                "price": opt_int(price),
                "wave": opt_int(wave),
                "driverZone": driver_zone or "other",
            }
        )

    orders = fetch_orders(con, wanted, data_dir)

    events = feed_events + notification_events
    events.sort(key=lambda event: (event["offsetMs"], 0 if event["type"] == "feed" else 1))

    final_segment_start = None
    if final_minutes > 0 and shift_end - shift_start > timedelta(minutes=final_minutes):
        final_segment_start = iso(shift_end - timedelta(minutes=final_minutes))

    simulation = {
        "shiftId": shift_id,
        "driverId": int(driver_id),
        "shiftStart": iso(shift_start),
        "shiftEnd": iso(shift_end),
        "finalSegmentStart": final_segment_start,
        "orders": orders,
        "events": events,
    }

    summary = {
        "shiftId": shift_id,
        "driverId": int(driver_id),
        "shiftStart": iso(shift_start),
        "shiftEnd": iso(shift_end),
        "durationS": int((shift_end - shift_start).total_seconds()),
        "feedEvents": len(feed_events),
        "notificationEvents": len(notification_events),
        "ordersCount": len(orders),
        "hasFinalSegment": final_segment_start is not None,
    }
    return simulation, summary


def write_outputs(simulation: dict, summary: dict, out_dir: Path) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)

    path = out_dir / f"{summary['shiftId']}.json"
    path.write_text(
        json.dumps(simulation, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )

    index_path = out_dir / "index.json"
    existing = []
    if index_path.exists():
        existing = json.loads(index_path.read_text(encoding="utf-8"))
    existing = [item for item in existing if item.get("shiftId") != summary["shiftId"]]
    existing.append(summary)
    existing.sort(key=lambda item: item["shiftId"])
    index_path.write_text(
        json.dumps(existing, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )

    print(f"written: {path} ({path.stat().st_size / 1024:.1f} KiB)")
    print(f"written: {index_path}")
    print(
        f"shift={summary['shiftId']} events={len(simulation['events'])} "
        f"orders={summary['ordersCount']} final_segment={summary['hasFinalSegment']}"
    )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--shift", type=int, default=40792, help="shift_id")
    parser.add_argument("--final-minutes", type=int, default=15,
                        help="mark the last N minutes as the final segment; 0 = off")
    parser.add_argument("--data-dir", type=Path, default=DATA,
                        help="directory with shifts.csv, feed_snapshots.csv, "
                             "smart_notifications.csv, orders.csv")
    parser.add_argument("--out-dir", type=Path, default=DEFAULT_OUT)
    args = parser.parse_args()

    data_dir = args.data_dir.resolve()
    simulation, summary = build(args.shift, args.final_minutes, data_dir)
    write_outputs(simulation, summary, args.out_dir)


if __name__ == "__main__":
    main()
