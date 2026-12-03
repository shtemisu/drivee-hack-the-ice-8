import { useCallback, useEffect, useRef, useState } from "react";
import { encodeWav, mergeChunks, toBase64 } from "../lib/audio";

export type MicStatus = "idle" | "recording" | "denied" | "unsupported";

const MAX_RECORD_MS = 8000;
const MIN_RECORD_S = 0.25;

export function useMicrophone(onAudio: (audioBase64: string, sampleRate: number) => void) {
  const [status, setStatus] = useState<MicStatus>("idle");
  const [error, setError] = useState<string>();

  const statusRef = useRef<MicStatus>("idle");
  const onAudioRef = useRef(onAudio);
  onAudioRef.current = onAudio;

  const contextRef = useRef<AudioContext | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const sourceRef = useRef<MediaStreamAudioSourceNode | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);
  const gainRef = useRef<GainNode | null>(null);
  const chunksRef = useRef<Float32Array[]>([]);
  const sampleRateRef = useRef(16000);
  const timerRef = useRef<number | undefined>(undefined);
  const activeRef = useRef(false);
  const stopRef = useRef<() => void>(() => {});

  const updateStatus = useCallback((next: MicStatus) => {
    statusRef.current = next;
    setStatus(next);
  }, []);

  const release = useCallback(() => {
    if (timerRef.current !== undefined) {
      window.clearTimeout(timerRef.current);
      timerRef.current = undefined;
    }

    processorRef.current?.disconnect();
    sourceRef.current?.disconnect();
    gainRef.current?.disconnect();
    streamRef.current?.getTracks().forEach((track) => track.stop());

    const context = contextRef.current;
    if (context && context.state !== "closed") {
      void context.close();
    }

    processorRef.current = null;
    sourceRef.current = null;
    gainRef.current = null;
    streamRef.current = null;
    contextRef.current = null;
  }, []);

  const stop = useCallback(() => {
    if (statusRef.current !== "recording") {
      return;
    }

    const hadProcessor = processorRef.current !== null;
    const chunks = chunksRef.current;
    const sampleRate = sampleRateRef.current;
    chunksRef.current = [];
    activeRef.current = false;

    release();
    updateStatus("idle");

    if (!hadProcessor) {
      return;
    }

    const samples = mergeChunks(chunks);
    if (samples.length / sampleRate < MIN_RECORD_S) {
      setError("Слишком коротко — скажите ещё раз");
      return;
    }

    onAudioRef.current(toBase64(encodeWav(samples, sampleRate)), sampleRate);
  }, [release, updateStatus]);

  stopRef.current = stop;

  const start = useCallback(async () => {
    if (statusRef.current === "recording") {
      return;
    }
    if (!window.isSecureContext) {
      updateStatus("unsupported");
      setError("Микрофон работает только на localhost или https");
      return;
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      updateStatus("unsupported");
      setError("Браузер не поддерживает микрофон");
      return;
    }

    setError(undefined);
    updateStatus("recording");
    activeRef.current = true;
    chunksRef.current = [];

    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
      });

      if (!activeRef.current) {
        stream.getTracks().forEach((track) => track.stop());
        return;
      }

      let context: AudioContext;
      try {
        context = new AudioContext({ sampleRate: 16000 });
      } catch {
        context = new AudioContext();
      }
      await context.resume();

      const source = context.createMediaStreamSource(stream);
      const processor = context.createScriptProcessor(4096, 1, 1);
      const silence = context.createGain();
      silence.gain.value = 0;

      processor.onaudioprocess = (event) => {
        if (!activeRef.current) {
          return;
        }
        const input = event.inputBuffer.getChannelData(0);
        chunksRef.current.push(new Float32Array(input));
      };

      source.connect(processor);
      processor.connect(silence);
      silence.connect(context.destination);

      contextRef.current = context;
      streamRef.current = stream;
      sourceRef.current = source;
      processorRef.current = processor;
      gainRef.current = silence;
      sampleRateRef.current = context.sampleRate || 16000;

      timerRef.current = window.setTimeout(() => stopRef.current(), MAX_RECORD_MS);
    } catch (reason) {
      activeRef.current = false;
      release();
      updateStatus("denied");
      if (reason instanceof DOMException && reason.name === "NotAllowedError") {
        setError("Разрешите доступ к микрофону в браузере");
      } else {
        setError("Не удалось открыть микрофон");
      }
    }
  }, [release, updateStatus]);

  const toggle = useCallback(() => {
    if (statusRef.current === "recording") {
      stopRef.current();
    } else {
      void start();
    }
  }, [start]);

  useEffect(() => {
    return () => {
      activeRef.current = false;
      release();
    };
  }, [release]);

  return { status, error, start, stop, toggle };
}
