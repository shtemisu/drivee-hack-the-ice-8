// Демо-данные и имитация Recommendation Service (используются, если бэкенд недоступен).
// Формат данных строго по frontend_contract.md: ShiftSummary, ShiftSimulation, ServerMessage.
(function () {
  const rnd = (a, b) => a + Math.floor(Math.random() * (b - a + 1));
  const pick = a => a[rnd(0, a.length - 1)];
  const shuffle = a => a.map(x => [Math.random(), x]).sort((p, q) => p[0] - q[0]).map(p => p[1]);
  const DUR = 1200; // демо-смена 20 минут, финальный кусок — последние 4 минуты
  const SHIFTS = [
    { shiftId: 40792, driverId: 250, shiftStart: "2025-12-01T00:00:00", shiftEnd: "2025-12-01T00:20:00" },
    { shiftId: 40793, driverId: 311, shiftStart: "2025-12-01T08:00:00", shiftEnd: "2025-12-01T08:20:00" },
    { shiftId: 51210, driverId: 97, shiftStart: "2025-12-02T18:00:00", shiftEnd: "2025-12-02T18:20:00" }
  ].map(s => ({ ...s, durationS: DUR, feedEvents: 0, notificationEvents: 0, ordersCount: 40, hasFinalSegment: true }));

  function generate(sm) {
    const base = Date.parse(sm.shiftStart + "Z"), iso = o => new Date(base + o).toISOString().slice(0, 19);
    const orders = {}, ids = [];
    for (let i = 0; i < 40; i++) {
      const id = 1640000 + i * 1000 + rnd(0, 999), d = rnd(1500, 15000), rec = Math.round((80 + d / 1000 * 28) / 10) * 10;
      const price = Math.round(rec * (0.8 + Math.random() * 0.7) / 10) * 10;
      orders[id] = { orderId: id, fromZone: String(rnd(1, 57)), toZone: String(rnd(1, 57)), tripDistanceM: d, tripDurationS: Math.round(d / 7),
                     passengerPrice: price, recommendedPrice: rec, priceRatio: +(price / rec).toFixed(2) };
      ids.push(id);
    }
    const events = [], ts = []; let t = 14000, zone = String(rnd(1, 57));
    while (t < DUR * 1000) { ts.push(t); t += rnd(15000, 50000); }
    ts.forEach((off, i) => {
      const offers = shuffle(ids).slice(0, rnd(0, 5)).map(id => { const m = rnd(200, 6000); return { orderId: id, pickupM: m, pickupEtaS: Math.round(m * 0.17 + 100) }; });
      events.push({ type: "feed", ts: iso(off), offsetMs: off, validUntilOffsetMs: ts[i + 1] ?? DUR * 1000, driverZone: zone, radiusM: 15000, offers });
      if (Math.random() < 0.3) zone = String(rnd(1, 57));
    });
    for (let off = rnd(30000, 60000); off < DUR * 1000 - 10000; off += rnd(70000, 130000)) {
      const id = pick(ids), m = rnd(30, 4000);
      events.push({ type: "notification", ts: iso(off), offsetMs: off, expiresAtOffsetMs: off + 10000, orderId: id, pickupM: m,
                    pickupEtaS: Math.round(m * 0.17 + 100), price: orders[id].passengerPrice, wave: rnd(1, 3), driverZone: zone });
    }
    events.sort((a, b) => a.offsetMs - b.offsetMs);
    return { shiftId: sm.shiftId, driverId: sm.driverId, shiftStart: sm.shiftStart, shiftEnd: sm.shiftEnd,
             finalSegmentStart: iso((DUR - 240) * 1000), orders, events };
  }

  // Имитация сервиса: тот же протокол, что и по WebSocket.
  function mockServer(sim, emit) {
    const settings = { minPrice: 120, desiredEarningsPerHour: 600, maxOrderDistanceM: 4000, ignoreZones: [], priorityZones: [] };
    let quiet = false, lastOff = -1e9, sid = "s-" + sim.shiftId;
    const out = (m, d = 250) => setTimeout(() => emit(m), d);
    const phrase = (o, action, text, ev) => out({ type: "assistant.phrase", sessionId: sid, orderId: o, action, text, bid: 0, ts: ev.ts, startedAt: ev.ts + ".310" });
    const good = (price, pickupM, id) => { const r = sim.orders[id]; return price >= settings.minPrice && pickupM <= settings.maxOrderDistanceM && (!r || price / r.recommendedPrice >= 1.1); };
    const say = (id, price, pickupM, ev) => {
      if (quiet || ev.offsetMs - lastOff < 15000) return;
      lastOff = ev.offsetMs; phrase(id, "recommend", `Бери: ${(pickupM / 1000).toFixed(1)} км, ${price} ₽`, ev);
    };
    return {
      send(m) {
        if (m.type === "session.start") out({ type: "session.ready", sessionId: sid, tts: false, settings }, 150);
        else if (m.type === "feed") {
          const best = m.event.offers.map(o => ({ o, price: sim.orders[o.orderId]?.passengerPrice ?? 0 })).filter(x => good(x.price, x.o.pickupM ?? 1e9, x.o.orderId)).sort((a, b) => b.price - a.price)[0];
          if (best) say(best.o.orderId, best.price, best.o.pickupM, m.event);
        } else if (m.type === "notification") {
          const e = m.event; if (good(e.price, e.pickupM, e.orderId)) say(e.orderId, e.price, e.pickupM, e);
        } else if (m.type === "driver.command") {
          const t = m.text.toLowerCase(), ev = { ts: m.ts };
          if (/тиш|молч/.test(t)) { quiet = true; phrase(null, "info", "Перехожу в тихий режим", ev); }
          else if (/громч|говори|голос/.test(t)) { quiet = false; phrase(null, "info", "Снова на связи", ev); }
          else phrase(null, "info", "Принял: " + m.text.slice(0, 40), ev);
          out({ type: "session.state", quiet, speaking: false, queue: 0 }, 300);
        }
      }
    };
  }
  window.MOCK = { SHIFTS, generate, mockServer };
})();
