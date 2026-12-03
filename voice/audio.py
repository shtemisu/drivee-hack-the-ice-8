"""Аудио-утилиты: PCM16 <-> WAV, downmix, ресемплинг.

Сервис работает с PCM16 mono 16 кГц. Всё остальное приводим к этому виду.
"""
from __future__ import annotations

import audioop
import io
import wave

SAMPLE_WIDTH = 2  # PCM16
DEFAULT_SAMPLE_RATE = 16000


def pcm16_to_wav(pcm: bytes, sample_rate: int = DEFAULT_SAMPLE_RATE, channels: int = 1) -> bytes:
    buffer = io.BytesIO()
    with wave.open(buffer, "wb") as writer:
        writer.setnchannels(channels)
        writer.setsampwidth(SAMPLE_WIDTH)
        writer.setframerate(sample_rate)
        writer.writeframes(pcm)
    return buffer.getvalue()


def wav_to_pcm(data: bytes) -> tuple[bytes, int, int]:
    with wave.open(io.BytesIO(data), "rb") as reader:
        if reader.getsampwidth() != SAMPLE_WIDTH:
            raise ValueError("only PCM16 WAV is supported")
        return reader.readframes(reader.getnframes()), reader.getframerate(), reader.getnchannels()


def to_pcm16_mono(data: bytes, sample_rate: int = DEFAULT_SAMPLE_RATE) -> tuple[bytes, int]:
    """Приводит WAV или сырой PCM к PCM16 mono.

    Возвращает (pcm, sample_rate). Ресемплинг делает resample_pcm16.
    """
    if data[:4] == b"RIFF":
        pcm, rate, channels = wav_to_pcm(data)
    else:
        pcm, rate, channels = data, sample_rate, 1

    if channels == 2:
        pcm = audioop.tomono(pcm, SAMPLE_WIDTH, 0.5, 0.5)
        channels = 1
    if channels != 1:
        raise ValueError(f"only mono/stereo is supported, got {channels} channels")

    return pcm, rate


def resample_pcm16(pcm: bytes, source_rate: int, target_rate: int = DEFAULT_SAMPLE_RATE) -> bytes:
    if source_rate == target_rate:
        return pcm
    converted, _ = audioop.ratecv(pcm, SAMPLE_WIDTH, 1, source_rate, target_rate, None)
    return converted


def duration_ms(pcm: bytes, sample_rate: int = DEFAULT_SAMPLE_RATE) -> int:
    if sample_rate <= 0:
        return 0
    return int(len(pcm) / SAMPLE_WIDTH / sample_rate * 1000)


def silence_pcm(duration_ms: int, sample_rate: int = DEFAULT_SAMPLE_RATE) -> bytes:
    frames = int(sample_rate * duration_ms / 1000)
    return b"\x00\x00" * frames
