"""STT: распознавание русской речи.

Реализации:
  * MockSTT — без модели, для интеграции и тестов;
  * VoskSTT — локальный Vosk с русской моделью (низкая задержка);
  * WhisperSTT — faster-whisper (точнее, тяжелее).

Выбор — через VOICE_STT=auto|vosk|whisper|mock.
"""
from __future__ import annotations

import json
import os
import sys
import threading
import time
from dataclasses import dataclass

import audio

TARGET_RATE = 16000


@dataclass
class Transcript:
    text: str
    engine: str
    latency_ms: int


class MockSTT:
    engine = "mock"

    def __init__(self, text: str | None = None) -> None:
        self.text = os.getenv("VOICE_MOCK_STT_TEXT", "тест") if text is None else text

    def transcribe(self, pcm: bytes, sample_rate: int) -> Transcript:
        started = time.perf_counter()
        return Transcript(
            text=self.text,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
        )


class VoskSTT:
    engine = "vosk"

    def __init__(self, model_path: str) -> None:
        from vosk import Model  # noqa: PLC0415

        self._model = Model(model_path)
        self._lock = threading.Lock()

    def transcribe(self, pcm: bytes, sample_rate: int) -> Transcript:
        from vosk import KaldiRecognizer  # noqa: PLC0415

        started = time.perf_counter()
        if sample_rate != TARGET_RATE:
            pcm = audio.resample_pcm16(pcm, sample_rate, TARGET_RATE)

        with self._lock:
            recognizer = KaldiRecognizer(self._model, TARGET_RATE)
            recognizer.AcceptWaveform(pcm)
            raw = recognizer.FinalResult()

        text = json.loads(raw).get("text", "").strip()
        return Transcript(
            text=text,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
        )


class WhisperSTT:
    engine = "faster-whisper"

    def __init__(self, model_size: str = "small") -> None:
        from faster_whisper import WhisperModel  # noqa: PLC0415

        self._model = WhisperModel(model_size, device="cpu", compute_type="int8")
        self._lock = threading.Lock()

    def transcribe(self, pcm: bytes, sample_rate: int) -> Transcript:
        import numpy as np  # noqa: PLC0415

        started = time.perf_counter()
        if sample_rate != TARGET_RATE:
            pcm = audio.resample_pcm16(pcm, sample_rate, TARGET_RATE)

        samples = np.frombuffer(pcm, dtype=np.int16).astype(np.float32) / 32768.0
        with self._lock:
            segments, _ = self._model.transcribe(
                samples,
                language="ru",
                beam_size=1,
                vad_filter=False,
            )
            text = " ".join(segment.text.strip() for segment in segments).strip()

        return Transcript(
            text=text,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
        )


def build_stt(name: str, model_path: str | None = None, model_size: str = "small",
              strict: bool = False):
    name = (name or "auto").lower()

    if name == "mock":
        return MockSTT()

    candidates: list[str]
    if name == "auto":
        candidates = []
        if model_path:
            candidates.append("vosk")
        candidates.extend(["whisper", "vosk"])
    else:
        candidates = [name]

    for candidate in candidates:
        try:
            if candidate == "vosk":
                if not model_path:
                    continue
                return VoskSTT(model_path)
            if candidate in ("whisper", "faster-whisper"):
                return WhisperSTT(model_size)
        except Exception as exc:  # noqa: BLE001
            print(f"[voice] STT {candidate} unavailable: {exc}", file=sys.stderr)
            if strict:
                raise

    print("[voice] STT falls back to mock", file=sys.stderr)
    return MockSTT()
