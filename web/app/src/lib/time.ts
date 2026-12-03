import type { ShiftSimulation } from "../types";

function formatTimestamp(value: Date) {
  const pad = (part: number) => String(part).padStart(2, "0");
  return (
    `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}` +
    `T${pad(value.getHours())}:${pad(value.getMinutes())}:${pad(value.getSeconds())}`
  );
}

export function localTimestamp() {
  return formatTimestamp(new Date());
}

// Команда водителя должна попадать в log.csv со временем смены, а не с
// реальными часами: жюри сверяет лог с разметкой заказов внутри смены.
export function shiftTimestamp(
  shift: ShiftSimulation | undefined,
  offsetMs: number,
) {
  if (!shift) {
    return localTimestamp();
  }
  const start = Date.parse(shift.shiftStart);
  if (!Number.isFinite(start)) {
    return localTimestamp();
  }
  return formatTimestamp(new Date(start + Math.max(0, offsetMs)));
}
