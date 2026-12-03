from __future__ import annotations

import math
import pathlib
import struct
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1]))

import app  # noqa: E402
import audio  # noqa: E402
import stt as stt_module  # noqa: E402
import tts as tts_module  # noqa: E402
import vad as vad_module  # noqa: E402


def tone(duration_ms: int, sample_rate: int = 16000, amplitude: int = 8000) -> bytes:
    frames = int(sample_rate * duration_ms / 1000)
    out = bytearray()
    for i in range(frames):
        value = int(amplitude * math.sin(2 * math.pi * 220 * i / sample_rate))
        out.extend(struct.pack("<h", value))
    return bytes(out)


class AudioTest(unittest.TestCase):
    def test_wav_roundtrip(self):
        pcm = audio.silence_pcm(100)
        wav = audio.pcm16_to_wav(pcm)
        parsed, rate, channels = audio.wav_to_pcm(wav)
        self.assertEqual(parsed, pcm)
        self.assertEqual(rate, 16000)
        self.assertEqual(channels, 1)
        self.assertEqual(audio.duration_ms(parsed), 100)

    def test_vad_trims_silence(self):
        pcm = audio.silence_pcm(200) + tone(300) + audio.silence_pcm(200)
        trimmed = vad_module.EnergyVAD().trim(pcm, 16000)
        self.assertGreater(len(trimmed), 0)
        self.assertLess(len(trimmed), len(pcm))


class EngineTest(unittest.TestCase):
    def test_mock_stt(self):
        result = stt_module.MockSTT("бери").transcribe(b"\x00\x00" * 100, 16000)
        self.assertEqual(result.text, "бери")

    def test_mock_tts(self):
        speech = tts_module.MockTTS().synthesize("бери заказ")
        self.assertEqual(speech.wav[:4], b"RIFF")
        self.assertGreater(speech.duration_ms, 0)

    def test_app_transcribe(self):
        application = app.App(
            stt=stt_module.MockSTT("бери"),
            tts=tts_module.MockTTS(),
            vad=vad_module.EnergyVAD(),
        )
        wav = audio.pcm16_to_wav(tone(300))
        result = application.transcribe(wav, "audio/wav", 16000, use_vad=True)
        self.assertEqual(result["text"], "бери")
        self.assertGreater(result["speechMs"], 0)


if __name__ == "__main__":
    unittest.main()
