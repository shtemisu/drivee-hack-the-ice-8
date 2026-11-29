// Фронтенд симуляции смены по frontend_contract.md.
// Фронт не решает, «выгодный» ли заказ: он показывает ленту и реплики сервиса.
const CFG = { api: "", ws: "ws://localhost:8000/ws" }; // поменяйте под свой бэкенд
const $ = id => document.getElementById(id);
const comma = n => String(n).replace(".", ",");
const km = m => comma((m / 1000).toFixed(1));
const mins = s => Math.max(1, Math.round(s / 60));
let sim, tr, cur, speed, paused, idx, feed, notifs, taken, missed, prevVis, quiet, mode, loop, phraseTimer;

function toast(m) { const e = $("toast"); e.textContent = m; e.classList.add("show"); clearTimeout(toast.h); toast.h = setTimeout(() => e.classList.remove("show"), 2200); }
function setConn(c) { const e = $("conn"); e.className = "chip " + (c === "live" ? "live" : c === "off" ? "off" : ""); e.textContent = c === "live" ? "Сервис online" : c === "demo" ? "Демо-режим" : "Нет соединения"; }
function clock(off) { return new Date(Date.parse(sim.shiftStart + "Z") + off).toISOString().slice(11, 19); }
function isoAt(off) { return new Date(Date.parse(sim.shiftStart + "Z") + off).toISOString().slice(0, 19); }

// ---------- экран выбора смены ----------
async function loadShifts() {
  // порядок: готовые файлы simulations/ (можно без бэкенда) → API → демо-данные
  let list, src;
  for (const [name, url] of [["static", "simulations/index.json"], ["api", CFG.api + "/api/shifts"]]) {
    try { const r = await fetch(url); if (!r.ok) throw 0; list = await r.json(); src = name; break; } catch (e) {}
  }
  if (!list) { list = MOCK.SHIFTS; src = "demo"; }
  $("srcchip").textContent = { static: "Файлы simulations/", api: "API", demo: "Демо-данные" }[src];
  $("shifts").innerHTML = list.map(s => `<button class="scard" data-id="${s.shiftId}"><b>Смена ${s.shiftId}</b>${s.hasFinalSegment ? '<span class="tag">финальный кусок</span>' : ""}
    <div class="m">Водитель ${s.driverId} · ${s.shiftStart.replace("T", " ").slice(0, 16)}–${s.shiftEnd.slice(11, 16)} · ${Math.round(s.durationS / 60)} мин</div>
    <div class="m">Заказов: ${s.ordersCount}</div></button>`).join("");
  window._list = list; window._src = src;
  $("loading").hidden = true;
}

async function openShift(id) {
  $("loading").hidden = false;
  const sm = window._list.find(s => s.shiftId == id);
  try {
    if (window._src === "demo") sim = MOCK.generate(sm);
    else { const url = window._src === "static" ? `simulations/${id}.json` : `${CFG.api}/api/shifts/${id}/simulation`; const r = await fetch(url); if (!r.ok) throw 0; sim = await r.json(); }
  } catch (e) { toast("Не удалось загрузить смену"); $("loading").hidden = true; return; }
  cur = 0; speed = 1; paused = false; idx = 0; feed = []; notifs = []; taken = new Set(); missed = new Set(); prevVis = new Set(); quiet = false;
  $("select").hidden = true; $("sim").hidden = false;
  $("ttl").innerHTML = `Смена ${sim.shiftId}<small>Водитель ${sim.driverId}</small>`;
  $("final").hidden = true; $("atext").textContent = "—"; $("feed").dataset.sig = "";
  await connect();
  clearInterval(loop); loop = setInterval(step, 100);
  setSpeedUI(); render();
  $("loading").hidden = true;
}

// ---------- связь с Recommendation Service ----------
function connect() {
  return new Promise(res => {
    const startMsg = { type: "session.start", shiftId: sim.shiftId, driverId: sim.driverId, mode: "decision" };
    let done = false;
    const demo = () => { if (done) return; done = true; const m = MOCK.mockServer(sim, onServer); tr = m; setConn("demo"); m.send(startMsg); res(); };
    try {
      const ws = new WebSocket(CFG.ws), to = setTimeout(() => { try { ws.close(); } catch (e) {} demo(); }, 1500);
      ws.onopen = () => { clearTimeout(to); if (done) return; done = true; tr = { send: m => ws.readyState === 1 && ws.send(JSON.stringify(m)) }; setConn("live"); tr.send(startMsg); res(); };
      ws.onmessage = e => onServer(JSON.parse(e.data));
      ws.onerror = () => { clearTimeout(to); demo(); };
      ws.onclose = () => { if (done && tr && tr.send !== undefined && $("conn").textContent === "Сервис online") setConn("off"); };
    } catch (e) { demo(); }
  });
}
const send = m => tr && tr.send(m);

function onServer(m) {
  if (m.type === "session.ready") { if (!m.tts) $("astate").textContent = "Ассистент слушает"; }
  else if (m.type === "session.state") { quiet = m.quiet; micState(); }
  else if (m.type === "error") toast("Ошибка сервиса: " + m.message);
  else if (m.type === "assistant.phrase") {
    $("atext").textContent = m.text;
    $("astate").textContent = { recommend: "Совет", announce: "Заказ", info: "Ассистент" }[m.action] + (m.orderId ? " · заказ " + m.orderId : "") + (m.bid ? " · ставка " + m.bid + " ₽" : "");
    mode = "speaking"; micState(); $("feed").dataset.hl = m.orderId || ""; $("feed").dataset.sig = "";
    clearTimeout(phraseTimer); phraseTimer = setTimeout(() => { mode = ""; micState(); $("feed").dataset.hl = ""; $("feed").dataset.sig = ""; render(); }, 3000);
    render();
  }
}
function micState() {
  const s = quiet ? "quiet" : mode || "idle"; $("mic").className = "mic " + s;
  if (s === "quiet") $("astate").textContent = "Тихий режим";
}

// ---------- проигрывание ----------
function step() {
  if (paused) return;
  cur += 100 * speed;
  while (idx < sim.events.length && sim.events[idx].offsetMs <= cur) {
    const e = sim.events[idx++];
    if (e.type === "feed") { feed = e.offers; send({ type: "feed", event: e }); }
    else { notifs.push(e); send({ type: "notification", event: e }); }
  }
  notifs = notifs.filter(n => n.expiresAtOffsetMs > cur);
  const last = sim.events.filter(e => e.type === "feed" && e.offsetMs <= cur).pop();
  if (last && last.validUntilOffsetMs <= cur) feed = [];
  if (cur >= Date.parse(sim.shiftEnd + "Z") - Date.parse(sim.shiftStart + "Z")) { paused = true; cur = Date.parse(sim.shiftEnd + "Z") - Date.parse(sim.shiftStart + "Z"); $("pp").textContent = "▶"; toast("Смена окончена. Пропущено: " + missed.size); }
  render();
}

function render() {
  $("clock").textContent = clock(cur);
  const total = Date.parse(sim.shiftEnd + "Z") - Date.parse(sim.shiftStart + "Z");
  $("tbar").style.width = (cur / total * 100) + "%";
  $("final").hidden = !(sim.finalSegmentStart && isoAt(cur) >= sim.finalSegmentStart);

  // пропущенные: заказ исчез из ленты и уведомлений без действия водителя
  const vis = new Set([...feed.map(o => o.orderId), ...notifs.map(n => n.orderId)]);
  prevVis.forEach(id => { if (!vis.has(id) && !taken.has(id)) missed.add(id); });
  prevVis = vis; $("missed").textContent = missed.size;

  const nsig = notifs.map(n => n.orderId + ":" + taken.has(n.orderId)).join();
  if ($("notif").dataset.sig !== nsig) {
    $("notif").dataset.sig = nsig;
    $("notif").innerHTML = notifs.filter(n => !taken.has(n.orderId)).map(n =>
      `<div class="notice"><div class="t"><b>Уведомление · волна ${n.wave}</b><br>${n.price} ₽ · подача ${n.pickupM} м, ~${mins(n.pickupEtaS)} мин</div><div class="cd" data-cd="${n.expiresAtOffsetMs}"></div><button data-take="${n.orderId}">Взять</button></div>`).join("");
  }
  document.querySelectorAll("[data-cd]").forEach(e => e.textContent = Math.max(0, Math.ceil((e.dataset.cd - cur) / 1000)));

  const shown = feed.filter(o => !taken.has(o.orderId));
  const hl = $("feed").dataset.hl, sig = shown.map(o => o.orderId).join() + "|" + hl;
  if ($("feed").dataset.sig !== sig) {
    $("feed").dataset.sig = sig;
    $("feed").innerHTML = shown.length ? shown.map(o => card(o, hl)).join("") : `<div class="empty">Лента пуста. Ждём новые заказы…</div>`;
  }
}

function card(o, hl) {
  const d = sim.orders[o.orderId]; if (!d) return "";
  const cls = d.priceRatio >= 1.15 ? "good" : d.priceRatio <= 0.95 ? "bad" : "";
  return `<div class="card ${hl == o.orderId ? "hl" : ""}" data-id="${o.orderId}">
    <div class="who"><div class="ratio ${cls}">×${comma(d.priceRatio)}</div>зона ${d.fromZone} → ${d.toZone}</div>
    <div class="info"><div><span class="price">${d.passengerPrice} ₽</span><span class="rec">рек. ${d.recommendedPrice} ₽</span></div>
      <div class="ln"><span>Подача</span> ${o.pickupM == null ? "—" : km(o.pickupM) + " км"}${o.pickupEtaS == null ? "" : " · ~" + mins(o.pickupEtaS) + " мин"}</div>
      <div class="ln"><span>Поездка</span> ${km(d.tripDistanceM)} км · ${mins(d.tripDurationS)} мин</div></div></div>`;
}

// ---------- управление ----------
function setSpeedUI() { document.querySelectorAll("#spd button").forEach(b => b.classList.toggle("on", +b.dataset.s === speed)); }
$("shifts").onclick = e => { const b = e.target.closest(".scard"); if (b) openShift(b.dataset.id); };
$("feed").onclick = e => { const c = e.target.closest(".card"); if (c) { taken.add(+c.dataset.id); $("feed").dataset.sig = ""; render(); toast("Заказ принят"); } };
$("notif").onclick = e => { const b = e.target.closest("[data-take]"); if (b) { taken.add(+b.dataset.take); render(); toast("Заказ принят"); } };
$("spd").onclick = e => { const b = e.target.closest("button"); if (!b) return; speed = +b.dataset.s; setSpeedUI(); send({ type: "playback.speed", speed }); };
$("pp").onclick = () => { paused = !paused; $("pp").textContent = paused ? "▶" : "⏸"; send({ type: paused ? "playback.pause" : "playback.resume" }); };
$("back").onclick = () => { clearInterval(loop); $("sim").hidden = true; $("select").hidden = false; };
$("mic").onclick = () => { mode = mode === "listening" ? "" : "listening"; micState(); if (mode) $("cmd").focus(); };
function sendCmd() {
  const t = $("cmd").value.trim(); if (!t) return;
  $("cmd").value = ""; mode = "thinking"; micState();
  send({ type: "driver.command", text: t, ts: isoAt(cur) });
  setTimeout(() => { if (mode === "thinking") { mode = ""; micState(); } }, 800);
}
$("send").onclick = sendCmd;
$("cmd").onkeydown = e => { if (e.key === "Enter") sendCmd(); };

loadShifts();
