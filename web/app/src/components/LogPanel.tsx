import { useEffect, useMemo, useRef } from "react";
import type { LogEntry, RecommendStats } from "../types";

type Props = {
  entries: LogEntry[];
  durations: Record<string, number>;
  sources: Record<string, string>;
  stats?: RecommendStats;
  onClose: () => void;
};

const ACTION_LABELS: Record<string, string> = {
  recommend: "Рекомендация",
  announce: "Озвучил",
  info: "Ответ",
  command: "Команда",
};

const SOURCE_LABELS: Record<string, string> = {
  feed: "Лента",
  notification: "Уведомление",
};

export function entryDuration(
  entry: LogEntry,
  durations: Record<string, number>,
): number | undefined {
  if (entry.speaker === "assistant") {
    return durations[`assistant|${entry.ts}|${entry.orderId}`];
  }
  return durations[`driver|${entry.ts}|${entry.text}`];
}

export function entrySource(
  entry: LogEntry,
  sources: Record<string, string>,
): string | undefined {
  if (entry.speaker !== "assistant") {
    return undefined;
  }
  return sources[`assistant|${entry.ts}|${entry.orderId}`];
}

function formatSeconds(ms: number) {
  return `${(ms / 1000).toFixed(1)} с`;
}

export function LogPanel({ entries, durations, sources, stats, onClose }: Props) {
  const listRef = useRef<HTMLDivElement>(null);

  const speech = useMemo(() => {
    let assistantMs = 0;
    let driverMs = 0;
    let assistantCount = 0;
    let driverCount = 0;
    let timedAssistant = 0;

    for (const entry of entries) {
      const duration = entryDuration(entry, durations);
      if (entry.speaker === "assistant") {
        assistantCount += 1;
        if (duration !== undefined) {
          timedAssistant += 1;
          assistantMs += duration;
        }
      } else if (entry.speaker === "driver") {
        driverCount += 1;
        if (duration !== undefined) {
          driverMs += duration;
        }
      }
    }

    return {
      assistantMs,
      driverMs,
      assistantCount,
      driverCount,
      timedAssistant,
    };
  }, [durations, entries]);

  useEffect(() => {
    const list = listRef.current;
    if (list) {
      list.scrollTop = list.scrollHeight;
    }
  }, [entries.length]);

  const value = (raw: number | undefined) => (raw === undefined ? "—" : String(raw));

  return (
    <aside className="logs" aria-label="Логи смены">
      <header className="logs__head">
        <div>
          <h2>Логи смены</h2>
          <p>Тот же log.csv, который уходит на оценку</p>
        </div>
        <button className="logs__close" type="button" aria-label="Закрыть логи" onClick={onClose}>
          ×
        </button>
      </header>

      <div className="logs__summary">
        <div className="logs__summary-row">
          <span>Всего заказов</span>
          <b>{value(stats?.ordersTotal)}</b>
          <span>Просмотрено</span>
          <b>{value(stats?.ordersSeen)}</b>
          <span>Выгодных по формуле</span>
          <b>{value(stats?.profitable)}</b>
        </div>
        <div className="logs__summary-row">
          <span>из них почти</span>
          <b>{value(stats?.profitableAlmost)}</b>
          <span>отсеяно настройками</span>
          <b>{value(stats?.profitableFiltered)}</b>
        </div>
        <div className="logs__summary-row">
          <span>Рекомендации</span>
          <b>из ленты — {value(stats?.recommendedFeed)}</b>
          <b>из уведомлений — {value(stats?.recommendedNotification)}</b>
        </div>
        <div className="logs__summary-row">
          <span>Говорил помощник</span>
          <b>{formatSeconds(speech.assistantMs)}</b>
          <span>Говорил водитель</span>
          <b>{formatSeconds(speech.driverMs)}</b>
        </div>
        <p className="logs__note">
          «Выгодные по формуле» — все заказы, прошедшие глобальное правило.
          В рекомендации попадают озвученные; остальные выгодные стали «почти»
          или отсеяны личными настройками.
        </p>
        {speech.timedAssistant < speech.assistantCount && (
          <p className="logs__note">Часть фраз помощника была без озвучки — длительность не учитывается.</p>
        )}
      </div>

      <div className="logs__table-wrap" ref={listRef}>
        <table className="logs-table">
          <thead>
            <tr>
              <th>Время</th>
              <th>Кто</th>
              <th>Событие</th>
              <th>Текст</th>
            </tr>
          </thead>
          <tbody>
            {entries.length === 0 && (
              <tr>
                <td className="logs-table__empty" colSpan={4}>
                  Пока нет записей. Начните смену.
                </td>
              </tr>
            )}
            {entries.map((entry, index) => {
              const duration = entryDuration(entry, durations);
              const source = entrySource(entry, sources);
              return (
                <tr key={`${entry.realTs}-${entry.orderId}-${index}`}>
                  <td className="logs-table__time">{entry.ts.slice(11, 19)}</td>
                  <td>
                    <span className={`logs-who logs-who--${entry.speaker}`}>
                      {entry.speaker === "assistant" ? "Помощник" : "Водитель"}
                    </span>
                  </td>
                  <td>
                    <span className="logs-action">
                      {ACTION_LABELS[entry.action] ?? entry.action}
                    </span>
                    {source && (
                      <span className={`logs-source logs-source--${source}`}>
                        {SOURCE_LABELS[source] ?? source}
                      </span>
                    )}
                  </td>
                  <td>
                    <p className="logs-text">{entry.text || "—"}</p>
                    <p className="logs-meta">
                      {entry.orderId > 0 && <span>Заказ {entry.orderId}</span>}
                      {entry.bid > 0 && <span>Ставка {entry.bid} ₽</span>}
                      <span>
                        {duration !== undefined ? formatSeconds(duration) : "Речь без аудио"}
                      </span>
                    </p>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </aside>
  );
}
