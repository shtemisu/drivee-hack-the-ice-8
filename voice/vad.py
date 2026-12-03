"""VAD: обрезает тишину по краям запроса.

Пока это энергетический VAD без внешних зависимостей. Silero VAD можно
подключить позже как ещё одну реализацию.
"""
from __future__ import annotations

import audioop

SAMPLE_WIDTH = 2


class EnergyVAD:
    def __init__(
        self,
        frame_ms: int = 20,
        min_rms: int = 300,
        noise_multiplier: float = 2.5,
        padding_ms: int = 120,
        min_speech_ms: int = 100,
    ) -> None:
        self.frame_ms = frame_ms
        self.min_rms = min_rms
        self.noise_multiplier = noise_multiplier
        self.padding_ms = padding_ms
        self.min_speech_ms = min_speech_ms

    def trim(self, pcm: bytes, sample_rate: int) -> bytes:
        frame_bytes = max(2, int(sample_rate * self.frame_ms / 1000) * SAMPLE_WIDTH)
        frames = [pcm[i : i + frame_bytes] for i in range(0, len(pcm), frame_bytes)]
        if not frames:
            return b""

        rms_values = [audioop.rms(frame, SAMPLE_WIDTH) for frame in frames]
        noise = sorted(rms_values)[max(0, int(len(rms_values) * 0.2) - 1)]
        threshold = max(self.min_rms, int(noise * self.noise_multiplier))

        active = [i for i, value in enumerate(rms_values) if value >= threshold]
        # Если запись целиком из речи, адаптивный порог оказывается выше
        # сигнала. Тогда возвращаемся к абсолютному минимуму.
        if not active:
            active = [i for i, value in enumerate(rms_values) if value >= self.min_rms]
        if not active:
            return b""

        speech_frames = active[-1] - active[0] + 1
        if speech_frames * self.frame_ms < self.min_speech_ms:
            return b""

        pad = max(1, int(self.padding_ms / self.frame_ms))
        start = max(0, active[0] - pad)
        end = min(len(frames), active[-1] + pad + 1)
        return b"".join(frames[start:end])


class NoVAD:
    def trim(self, pcm: bytes, sample_rate: int) -> bytes:
        return pcm
