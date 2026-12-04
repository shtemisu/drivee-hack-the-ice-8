import { useCallback, useEffect, useRef, useState } from "react";
import { shiftTimestamp } from "../lib/time";
import type {
  ClientMessage,
  DriverSettingsView,
  PhraseMessage,
  ReadyMessage,
  RecommendStats,
  ServerMessage,
  ShiftSimulation,
  StateMessage,
  TimelineEvent,
  TranscriptMessage,
} from "../types";

export type ConnectionStatus = "idle" | "connecting" | "open" | "closed";

const RECONNECT_MS = 2000;

export function useAssistantSocket(
  shift: ShiftSimulation | undefined,
  mode: "speech" | "decision" = "speech",
  offsetMs = 0,
) {
  const [connection, setConnection] = useState<ConnectionStatus>("idle");
  const [ready, setReady] = useState<ReadyMessage>();
  const [phrase, setPhrase] = useState<PhraseMessage>();
  const [state, setState] = useState<StateMessage>();
  const [stats, setStats] = useState<RecommendStats>();
  const [settings, setSettings] = useState<DriverSettingsView>();
  const [transcript, setTranscript] = useState<TranscriptMessage>();
  const [error, setError] = useState<string>();
  const [speaking, setSpeaking] = useState(false);

  const socketRef = useRef<WebSocket | null>(null);
  const queueRef = useRef<ClientMessage[]>([]);
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const shiftRef = useRef(shift);
  shiftRef.current = shift;
  const offsetRef = useRef(offsetMs);
  offsetRef.current = offsetMs;

  const send = useCallback((message: ClientMessage) => {
    const socket = socketRef.current;
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify(message));
      return;
    }
    queueRef.current.push(message);
  }, []);

  const shiftId = shift?.shiftId;
  const driverId = shift?.driverId;

  useEffect(() => {
    // driverId=0 допустим: у финального фрагмента может не быть shifts.csv.
    if (!shiftId) {
      setConnection("idle");
      return;
    }

    let disposed = false;
    let reconnectTimer: number | undefined;
    queueRef.current = [];

    function connect() {
      if (disposed) {
        return;
      }

      setConnection("connecting");
      const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      const socket = new WebSocket(`${protocol}//${window.location.host}/ws`);
      socketRef.current = socket;

      socket.onopen = () => {
        if (disposed) {
          socket.close();
          return;
        }
        setConnection("open");
        setError(undefined);

        socket.send(
          JSON.stringify({
            type: "session.start",
            shiftId,
            driverId: driverId ?? 0,
            mode,
          }),
        );

        for (const message of queueRef.current.splice(0)) {
          socket.send(JSON.stringify(message));
        }
      };

      socket.onmessage = (event) => {
        let message: ServerMessage;
        try {
          message = JSON.parse(event.data) as ServerMessage;
        } catch {
          setError("Сервис прислал некорректный JSON");
          return;
        }

        switch (message.type) {
          case "session.ready":
            setReady(message);
            setSettings(message.settings);
            break;
          case "assistant.phrase":
            setPhrase(message);
            setError(undefined);
            audioRef.current?.pause();
            audioRef.current = null;
            setSpeaking(false);
            if (message.audioUrl) {
              const audio = new Audio(message.audioUrl);
              audioRef.current = audio;
              setSpeaking(true);
              audio.onended = () => {
                if (audioRef.current === audio) {
                  audioRef.current = null;
                }
                setSpeaking(false);
              };
              void audio.play().catch(() => {
                // Браузер может запретить автозвук до первого касания.
                // Текст фразы всё равно уже показан.
                setSpeaking(false);
              });
            }
            break;
          case "session.transcript":
            setTranscript(message);
            setError(undefined);
            break;
          case "session.state":
            setState(message);
            if (message.quiet) {
              audioRef.current?.pause();
              audioRef.current = null;
              setSpeaking(false);
            }
            break;
          case "session.stats":
            setStats(message.stats);
            break;
          case "session.settings":
            setSettings(message.settings);
            if (!message.settings.voiceEnabled) {
              audioRef.current?.pause();
              audioRef.current = null;
              setSpeaking(false);
            }
            break;
          case "error":
            setError(message.message);
            break;
        }
      };

      socket.onclose = () => {
        if (disposed) {
          return;
        }
        setConnection("closed");
        reconnectTimer = window.setTimeout(connect, RECONNECT_MS);
      };

      socket.onerror = () => {
        socket.close();
      };
    }

    connect();

    return () => {
      disposed = true;
      if (reconnectTimer !== undefined) {
        window.clearTimeout(reconnectTimer);
      }
      socketRef.current?.close();
      socketRef.current = null;
      audioRef.current?.pause();
      audioRef.current = null;
      setSpeaking(false);
    };
  }, [shiftId, driverId, mode]);

  const stopAudio = useCallback(() => {
    audioRef.current?.pause();
    audioRef.current = null;
    setSpeaking(false);
  }, []);

  const sendEvent = useCallback(
    (event: TimelineEvent) => {
      if (event.type === "feed") {
        send({ type: "feed", event });
      } else {
        send({ type: "notification", event });
      }
    },
    [send],
  );

  const sendCommand = useCallback(
    (text: string) => {
      send({
        type: "driver.command",
        text,
        ts: shiftTimestamp(shiftRef.current, offsetRef.current),
      });
    },
    [send],
  );

  const sendAudio = useCallback(
    (
      audioBase64: string,
      sampleRate = 16000,
      finishedAtMs?: number,
      auto = false,
      orderId?: number,
      autoListen = false,
    ) => {
      const ts = shiftTimestamp(shiftRef.current, offsetRef.current);
      send({
        type: "audio.command",
        audioBase64,
        sampleRate,
        ts,
        finishedAtMs,
        auto,
        orderId,
        autoListen,
      });
      return ts;
    },
    [send],
  );

  const updateSettings = useCallback(
    (next: DriverSettingsView) => {
      send({ type: "settings.update", settings: next });
    },
    [send],
  );

  return {
    connection,
    ready,
    phrase,
    state,
    stats,
    settings,
    transcript,
    error,
    speaking,
    sendEvent,
    sendCommand,
    sendAudio,
    updateSettings,
    stopAudio,
  };
}
