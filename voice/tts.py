"""TTS: синтез русской речи.

Реализации:
  * MockTTS — короткий тон, без модели; для интеграции и тестов;
  * PiperTTS — локальный Piper с русским голосом (быстро на CPU);
  * SileroTTS — локальная Silero TTS (естественнее, тяжелее).

Выбор — через VOICE_TTS=auto|silero|piper|mock.
"""
from __future__ import annotations

import html
import math
import os
import re
import struct
import sys
import threading
import time
from dataclasses import dataclass

import audio

try:
    from num2words import num2words
except ImportError:  # Silero/Piper прочитают цифры как получится
    num2words = None

TARGET_RATE = 16000


@dataclass
class Speech:
    wav: bytes
    sample_rate: int
    engine: str
    latency_ms: int
    duration_ms: int


def normalize_numbers(text: str) -> str:
    """Silero не проговаривает цифры: перед синтезом заменяем их словами."""
    if num2words is None:
        return text
    return re.sub(
        r"\d+",
        lambda match: num2words(int(match.group()), lang="ru"),
        text,
    )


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
        text = normalize_numbers(text)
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


class SileroTTS:
    engine = "silero"

    def __init__(self) -> None:
        import torch  # noqa: PLC0415

        self._torch = torch
        self._speaker = os.getenv("SILERO_SPEAKER", "baya")
        self._sample_rate = int(os.getenv("SILERO_SAMPLE_RATE", "48000"))
        # fast/x-fast ускоряют речь без смены тона.
        self._rate = os.getenv("SILERO_RATE", "fast").strip()
        model_id = os.getenv("SILERO_MODEL", "v4_ru")

        # Первый запуск скачивает код репозитория и модель в TORCH_HOME.
        self._model, _ = torch.hub.load(
            repo_or_dir="snakers4/silero-models",
            model="silero_tts",
            language="ru",
            speaker=model_id,
            trust_repo=True,
        )
        speakers = getattr(self._model, "speakers", [])
        if speakers and self._speaker not in speakers:
            raise ValueError(
                f"SILERO_SPEAKER={self._speaker!r}, available: {', '.join(speakers)}"
            )
        self._lock = threading.Lock()

    def synthesize(self, text: str) -> Speech:
        started = time.perf_counter()
        normalized = normalize_numbers(text)
        with self._lock:
            if self._rate in ("fast", "x-fast", "slow", "x-slow"):
                ssml = (
                    f'<speak><prosody rate="{self._rate}">'
                    f"{html.escape(normalized)}</prosody></speak>"
                )
                try:
                    tensor = self._model.apply_tts(
                        ssml_text=ssml,
                        speaker=self._speaker,
                        sample_rate=self._sample_rate,
                    )
                except Exception:  # noqa: BLE001
                    tensor = self._model.apply_tts(
                        text=normalized,
                        speaker=self._speaker,
                        sample_rate=self._sample_rate,
                    )
            else:
                tensor = self._model.apply_tts(
                    text=normalized,
                    speaker=self._speaker,
                    sample_rate=self._sample_rate,
                )

        if tensor.dim() > 1:
            tensor = tensor.squeeze()
        pcm = (
            tensor.clamp(-1, 1)
            .mul(32767)
            .clamp(-32768, 32767)
            .to(self._torch.int16)
            .cpu()
            .numpy()
            .tobytes()
        )
        wav = audio.pcm16_to_wav(pcm, self._sample_rate, 1)
        duration_ms = int(len(pcm) / 2 / self._sample_rate * 1000)

        return Speech(
            wav=wav,
            sample_rate=self._sample_rate,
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
    elif name == "silero":
        candidates = ["silero"]
        if not strict:
            if model_path:
                candidates.append("piper")
            candidates.append("mock")
    else:
        candidates = [name]

    for candidate in candidates:
        try:
            if candidate == "silero":
                return SileroTTS()
            if candidate == "piper":
                return PiperTTS(model_path or "")
            if candidate == "mock":
                return MockTTS()
        except Exception as exc:  # noqa: BLE001
            print(f"[voice] TTS {candidate} unavailable: {exc}", file=sys.stderr)
            if strict:
                raise

    print("[voice] TTS falls back to mock", file=sys.stderr)
    return MockTTS()
