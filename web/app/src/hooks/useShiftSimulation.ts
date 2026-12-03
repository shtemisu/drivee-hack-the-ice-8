import { useCallback, useEffect, useRef, useState } from "react";
import type {
  FeedEvent,
  NotificationEvent,
  ShiftSimulation,
  ShiftSummary,
  TimelineEvent,
} from "../types";

export type PlaybackStatus = "loading" | "playing" | "paused" | "finished" | "error";

type Options = {
  speed?: number;
  autoPlay?: boolean;
  onEvent?: (event: TimelineEvent) => void;
};

const TICK_MS = 100;

export function useShiftSimulation({ speed = 20, autoPlay = true, onEvent }: Options = {}) {
  const [simulation, setSimulation] = useState<ShiftSimulation>();
  const [status, setStatus] = useState<PlaybackStatus>("loading");
  const [error, setError] = useState<string>();
  const [offsetMs, setOffsetMs] = useState(0);
  const [feed, setFeed] = useState<FeedEvent>();
  const [notification, setNotification] = useState<NotificationEvent>();

  const simulationRef = useRef<ShiftSimulation | undefined>(undefined);
  const indexRef = useRef(0);
  const startedAtRef = useRef(0);
  const offsetRef = useRef(0);
  const speedRef = useRef(speed);
  const statusRef = useRef<PlaybackStatus>("loading");
  const feedRef = useRef<FeedEvent | undefined>(undefined);
  const notificationRef = useRef<NotificationEvent | undefined>(undefined);
  const onEventRef = useRef(onEvent);

  statusRef.current = status;
  onEventRef.current = onEvent;

  useEffect(() => {
    let cancelled = false;

    async function load() {
      try {
        const indexResponse = await fetch("/api/shifts");
        if (!indexResponse.ok) {
          throw new Error(`GET /api/shifts: ${indexResponse.status}`);
        }
        const summaries = (await indexResponse.json()) as ShiftSummary[];
        if (!Array.isArray(summaries) || summaries.length === 0) {
          throw new Error("Список смен пуст. Запусти экспорт симуляций.");
        }

        const requested = Number(new URLSearchParams(window.location.search).get("shift"));
        const summary =
          summaries.find((item) => item.shiftId === requested) ?? summaries[0];

        const simulationResponse = await fetch(
          `/api/shifts/${summary.shiftId}/simulation`,
        );
        if (!simulationResponse.ok) {
          throw new Error(`GET /api/shifts/${summary.shiftId}/simulation: ${simulationResponse.status}`);
        }
        const data = (await simulationResponse.json()) as ShiftSimulation;

        if (cancelled) {
          return;
        }

        simulationRef.current = data;
        indexRef.current = 0;
        offsetRef.current = 0;
        feedRef.current = undefined;
        notificationRef.current = undefined;
        startedAtRef.current = autoPlay ? performance.now() : 0;

        setSimulation(data);
        setOffsetMs(0);
        setFeed(undefined);
        setNotification(undefined);
        setStatus(autoPlay ? "playing" : "paused");
      } catch (reason) {
        if (cancelled) {
          return;
        }
        setError(reason instanceof Error ? reason.message : String(reason));
        setStatus("error");
      }
    }

    void load();

    return () => {
      cancelled = true;
    };
  }, [autoPlay]);

  useEffect(() => {
    speedRef.current = speed;
    if (statusRef.current === "playing") {
      startedAtRef.current = performance.now() - offsetRef.current / speed;
    }
  }, [speed]);

  useEffect(() => {
    if (status !== "playing") {
      return;
    }

    const sim = simulationRef.current;
    if (!sim) {
      return;
    }

    if (startedAtRef.current === 0) {
      startedAtRef.current = performance.now() - offsetRef.current / speedRef.current;
    }

    const totalMs = Math.max(0, Date.parse(sim.shiftEnd) - Date.parse(sim.shiftStart));
    const events = sim.events;

    function tick() {
      const target = Math.min(
        totalMs,
        (performance.now() - startedAtRef.current) * speedRef.current,
      );

      let nextFeed = feedRef.current;
      let nextNotification = notificationRef.current;

      while (
        indexRef.current < events.length &&
        events[indexRef.current].offsetMs <= target
      ) {
        const event = events[indexRef.current];
        indexRef.current += 1;

        if (event.type === "feed") {
          nextFeed = event;
        } else {
          nextNotification = event;
        }
        onEventRef.current?.(event);
      }

      if (nextNotification && target > nextNotification.expiresAtOffsetMs) {
        nextNotification = undefined;
      }

      if (nextFeed !== feedRef.current) {
        feedRef.current = nextFeed;
        setFeed(nextFeed);
      }
      if (nextNotification !== notificationRef.current) {
        notificationRef.current = nextNotification;
        setNotification(nextNotification);
      }

      offsetRef.current = target;
      setOffsetMs(target);

      if (target >= totalMs) {
        setStatus("finished");
      }
    }

    tick();
    const timer = window.setInterval(tick, TICK_MS);
    return () => window.clearInterval(timer);
  }, [status]);

  const pause = useCallback(() => {
    if (statusRef.current === "playing") {
      startedAtRef.current = 0;
      setStatus("paused");
    }
  }, []);

  const resume = useCallback(() => {
    if (statusRef.current === "paused") {
      setStatus("playing");
    }
  }, []);

  const toggle = useCallback(() => {
    if (statusRef.current === "playing") {
      pause();
    } else if (statusRef.current === "paused") {
      resume();
    }
  }, [pause, resume]);

  const restart = useCallback(() => {
    const sim = simulationRef.current;
    if (!sim) {
      return;
    }
    indexRef.current = 0;
    offsetRef.current = 0;
    startedAtRef.current = performance.now();
    feedRef.current = undefined;
    notificationRef.current = undefined;
    setOffsetMs(0);
    setFeed(undefined);
    setNotification(undefined);
    setStatus("playing");
  }, []);

  return {
    simulation,
    status,
    error,
    offsetMs,
    feed,
    notification,
    pause,
    resume,
    toggle,
    restart,
  };
}
