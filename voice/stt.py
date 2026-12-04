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
    # Средняя уверенность Vosk по словам. 0 — движок её не даёт.
    # Нужна, чтобы не реагировать на фоновую речь и шум.
    confidence: float = 0.0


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
            confidence=1.0,
        )


def _number_variants() -> list[str]:
    from num2words import num2words  # noqa: PLC0415

    values = list(range(50, 1001, 50)) + [1200, 1500, 2000, 2500, 3000, 4000, 5000, 8000, 10000]
    return [num2words(value, lang="ru") for value in values]


def command_grammar() -> list[str]:
    """Словарь команд для Vosk.

    Маленькая модель без грамматики теряет «не» и «от»
    («не дальше 3 км» → «дальше 3 км»). Грамматика удерживает
    ожидаемые фразы и заметно повышает точность на 10 командах.
    """
    numbers = _number_variants()
    phrases = [
        "бери", "возьми", "беру", "принимаю", "согласен",
        "да", "нет", "да бери", "нет пропусти",
        "спасибо", "спасибо большое", "большое спасибо", "благодарю", "благодарствую", "спс",
        "тише", "потише", "громче", "погромче",
        "пропусти", "пропускай", "следующий", "дальше",
        "сколько я заработал", "сколько заработал", "сколько я сегодня заработал",
        "сбрось условия", "отмени условия", "верни настройки", "верни как было",
        "тихо", "помолчи", "замолчи", "говори", "не молчи",
        "что ты умеешь",
        "куда лучше ехать", "куда ехать", "где больше заказов",
        "где сейчас больше заказов", "где спрос", "где выгодные заказы",
        "где я могу больше заработать", "где можно больше заработать",
        "где я больше заработаю", "куда поехать чтобы заработать",
        "куда поехать за заработком", "в каком районе больше денег",
        "в какой зоне больше заработать",
        "в область не беру",
    ]
    # Голое число после рекомендации — тоже ставка («триста»).
    phrases.extend(numbers)
    for number in numbers:
        phrases.extend([
            f"ставь {number}", f"поставь {number}", f"предложи {number}",
            f"только от {number}", f"минимум {number}", f"не меньше {number}",
            f"не дальше {number} километров", f"не дальше {number} километра",
            f"не более {number} километров", f"не более {number} километра",
            f"минимум {number} километров", f"минимум {number} километра",
            f"не меньше {number} километров", f"не меньше {number} километра",
            f"минимум {number} метров",
            f"дистанция {number} километров", f"дистанция {number} километра",
            f"время подачи {number} минут", f"подача {number} минут",
            f"хочу заработать {number}", f"цель {number}", f"цель на смену {number}",
        ])
    from num2words import num2words  # noqa: PLC0415

    for zone in range(1, 58):
        zone_word = num2words(zone, lang="ru")
        phrases.extend([
            f"игнорируй зону {zone_word}", f"не бери зону {zone_word}",
            f"исключи зону {zone_word}",
        ])
    return phrases


class VoskSTT:
    engine = "vosk"

    def __init__(self, model_path: str, use_grammar: bool | None = None) -> None:
        from vosk import Model  # noqa: PLC0415

        self._model = Model(model_path)
        self._lock = threading.Lock()
        if use_grammar is None:
            use_grammar = os.getenv("VOSK_GRAMMAR", "1") not in ("0", "false", "no")
        self._grammar = json.dumps(command_grammar(), ensure_ascii=False) if use_grammar else None

    def transcribe(self, pcm: bytes, sample_rate: int) -> Transcript:
        from vosk import KaldiRecognizer  # noqa: PLC0415

        started = time.perf_counter()
        if sample_rate != TARGET_RATE:
            pcm = audio.resample_pcm16(pcm, sample_rate, TARGET_RATE)

        with self._lock:
            if self._grammar:
                recognizer = KaldiRecognizer(self._model, TARGET_RATE, self._grammar)
            else:
                recognizer = KaldiRecognizer(self._model, TARGET_RATE)
            recognizer.SetWords(True)
            recognizer.AcceptWaveform(pcm)
            raw = recognizer.FinalResult()

        payload = json.loads(raw)
        text = payload.get("text", "").strip()
        words = payload.get("result") or []
        confidence = (
            sum(float(word.get("conf", 0.0)) for word in words) / len(words)
            if words
            else 0.0
        )
        return Transcript(
            text=text,
            engine=self.engine,
            latency_ms=int((time.perf_counter() - started) * 1000),
            confidence=confidence,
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
