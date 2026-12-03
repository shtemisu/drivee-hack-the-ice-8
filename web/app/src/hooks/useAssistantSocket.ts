import { useCallback, useEffect, useRef, useState } from "react";
import type {
  ClientMessage,
  DriverSettingsView,
  PhraseMessage,
  ReadyMessage,
  ServerMessage,
  ShiftSimulation,
  StateMessage,
  TimelineEvent,
  TranscriptMessage,
} from "../types";

export type ConnectionStatus = "idle" | "connecting" | "open" | "closed";

const RECONNECT_MS = 2000;

function localTimestamp() {
  const now = new Date();
  const pad = (value: number) => String(value).padStart(2, "0");
  return (
    `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}` +
    `T${pad(now.getHours())}:${pad(now.getMinutes())}:${pad(now.getSeconds())}`
  );
}

export function useAssistantSocket(
  shift: ShiftSimulation | undefined,
  mode: "speech" | "decision" = "speech",
) {
  const [connection, setConnection] = useState<ConnectionStatus>("idle");
  const [ready, setReady] = useState<ReadyMessage>();
  const [phrase, setPhrase] = useState<PhraseMessage>();
  const [state, setState] = useState<StateMessage>();
  const [settings, setSettings] = useState<DriverSettingsView>();
  const [transcript, setTranscript] = useState<TranscriptMessage>();
  const [error, setError] = useState<string>();

  const socketRef = useRef<WebSocket | null>(null);
  const queueRef = useRef<ClientMessage[]>([]);
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const shiftRef = useRef(shift);
  shiftRef.current = shift;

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
    if (!shiftId || !driverId) {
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
            driverId,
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
            if (message.audioUrl) {
              const audio = new Audio(message.audioUrl);
              audioRef.current = audio;
              void audio.play().catch(() => {
                // Браузер может запретить автозвук до первого касания.
                // Текст фразы всё равно уже показан.
              });
            }
            break;
          case "session.transcript":
            setTranscript(message);
            setError(undefined);
            break;
          case "session.state":
            setState(message);
            break;
          case "session.settings":
            setSettings(message.settings);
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
    };
  }, [shiftId, driverId, mode]);

  const stopAudio = useCallback(() => {
    audioRef.current?.pause();
    audioRef.current = null;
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
      send({ type: "driver.command", text, ts: localTimestamp() });
    },
    [send],
  );

  const sendAudio = useCallback(
    (audioBase64: string, sampleRate = 16000) => {
      send({ type: "audio.command", audioBase64, sampleRate, ts: localTimestamp() });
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
    settings,
    transcript,
    error,
    sendEvent,
    sendCommand,
    sendAudio,
    updateSettings,
    stopAudio,
  };
}
