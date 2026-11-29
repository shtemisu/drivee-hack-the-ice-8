"""TTS: синтез русской речи.

Реализации:
  * MockTTS — короткий тон, без модели; для интеграции и тестов;
  * PiperTTS — локальный Piper CLI с русским голосом (быстро на CPU).

Выбор — через VOICE_TTS=auto|piper|mock.
"""
from __future__ import annotations

import math
import os
import struct
import sys
import threading
import time
from dataclasses import dataclass

import audio

TARGET_RATE = 16000


@dataclass
class Speech:
    wav: bytes
    sample_rate: int
    engine: str
    latency_ms: int
    duration_ms: int


class MockTTS:
    engine = "mock"

    def __init__(self, sample_rate: int = TARGET_RATE) -> None:
        self.sample_rate = sample_rate

    def synthesize(self, text: str) -> Speech:
        started = time.perf_counter()
        words = max(1, len(text.split()))
        duration_ms = max(300, int(words * 120))
        frames = int(self.sample_rate * duration_ms / 1000)
        samples = bytearray()
        for i in range(frames):
            value = int(0.05 * 32767 * math.sin(2 * math.pi * 220 * i / self.sample_rate))
            samples.extend(struct.pack("<h", value))
        wav = audio.pcm16_to_wav(bytes(samples), self.sample_rate)
        return Speech(
            wav=wav,
            sample_rate=self.sample_rate,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
            duration_ms=duration_ms,
        )


class PiperTTS:
    engine = "piper"

    def __init__(self, model_path: str) -> None:
        if not model_path:
            raise ValueError("PIPER_VOICE_PATH is empty")
        if not os.path.exists(model_path):
            raise FileNotFoundError(model_path)

        from piper import PiperVoice  # noqa: PLC0415

        # Модель загружается один раз при старте, а не на каждый запрос.
        self._voice = PiperVoice.load(model_path)
        self._lock = threading.Lock()

    def synthesize(self, text: str) -> Speech:
        started = time.perf_counter()
        with self._lock:
            chunks = list(self._voice.synthesize(text))
        if not chunks:
            raise RuntimeError("piper returned no audio")

        first = chunks[0]
        pcm = b"".join(chunk.audio_int16_bytes for chunk in chunks)
        wav = audio.pcm16_to_wav(pcm, first.sample_rate, first.sample_channels)
        duration_ms = int(len(pcm) / first.sample_width / first.sample_channels
                          / first.sample_rate * 1000)

        return Speech(
            wav=wav,
            sample_rate=first.sample_rate,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
            duration_ms=duration_ms,
        )


def build_tts(name: str, model_path: str | None = None, strict: bool = False):
    name = (name or "auto").lower()

    if name == "mock":
        return MockTTS()

    candidates: list[str]
    if name == "auto":
        candidates = ["piper"] if model_path else []
    else:
        candidates = [name]

    for candidate in candidates:
        try:
            if candidate == "piper":
                return PiperTTS(model_path or "")
        except Exception as exc:  # noqa: BLE001
            print(f"[voice] TTS {candidate} unavailable: {exc}", file=sys.stderr)
            if strict:
                raise

    print("[voice] TTS falls back to mock", file=sys.stderr)
    return MockTTS()
