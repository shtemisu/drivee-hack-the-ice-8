#!/usr/bin/env python3
"""Voice sidecar: VAD + STT + TTS по HTTP.

Запуск:
    python voice/app.py --port 8090

Эндпоинты:
    GET  /healthz
    POST /stt?sample_rate=16000&vad=1   body: WAV или PCM16
    POST /tts                          body: {"text":"Бери: 2 км, 400 ₽"}
    POST /vad?sample_rate=16000        body: WAV или PCM16
"""
from __future__ import annotations

import argparse
import base64
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

import audio
import stt as stt_module
import tts as tts_module
import vad as vad_module

MAX_BODY = 10 * 1024 * 1024
TARGET_RATE = 16000


class App:
    def __init__(self, stt, tts, vad) -> None:
        self.stt = stt
        self.tts = tts
        self.vad = vad
        self.started_at = time.time()

    def health(self) -> dict:
        return {
            "status": "ok",
            "uptimeS": round(time.time() - self.started_at, 1),
            "stt": getattr(self.stt, "engine", "unknown"),
            "tts": getattr(self.tts, "engine", "unknown"),
            "vad": type(self.vad).__name__,
        }

    def transcribe(self, body: bytes, content_type: str, sample_rate: int, use_vad: bool) -> dict:
        """body — WAV/PCM или JSON с base64."""
        if "application/json" in content_type:
            payload = json.loads(body)
            raw = base64.b64decode(payload.get("audioBase64", ""))
            sample_rate = int(payload.get("sampleRate", sample_rate))
        else:
            raw = body

        pcm, rate = audio.to_pcm16_mono(raw, sample_rate)
        pcm = audio.resample_pcm16(pcm, rate, TARGET_RATE)

        before_ms = audio.duration_ms(pcm, TARGET_RATE)
        if use_vad:
            pcm = self.vad.trim(pcm, TARGET_RATE)
        speech_ms = audio.duration_ms(pcm, TARGET_RATE)

        if not pcm:
            return {
                "text": "",
                "engine": getattr(self.stt, "engine", "unknown"),
                "latencyMs": 0,
                "audioMs": before_ms,
                "speechMs": 0,
                "confidence": 0.0,
            }

        result = self.stt.transcribe(pcm, TARGET_RATE)
        return {
            "text": result.text,
            "engine": result.engine,
            "latencyMs": result.latency_ms,
            "audioMs": before_ms,
            "speechMs": speech_ms,
            "confidence": getattr(result, "confidence", 0.0),
        }

    def synthesize(self, text: str) -> tts_module.Speech:
        return self.tts.synthesize(text)


class Handler(BaseHTTPRequestHandler):
    app: App
    server_version = "DriveeVoice/0.1"

    def _cors(self) -> None:
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
        self.send_header("Access-Control-Allow-Headers", "Content-Type")

    def _json(self, status: int, payload: dict) -> None:
        data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self._cors()
        self.end_headers()
        self.wfile.write(data)

    def _error(self, status: int, message: str) -> None:
        self._json(status, {"error": message})

    def do_OPTIONS(self) -> None:  # noqa: N802
        self.send_response(204)
        self._cors()
        self.end_headers()

    def do_GET(self) -> None:  # noqa: N802
        path = urlparse(self.path).path
        if path == "/healthz":
            self._json(200, self.app.health())
            return
        self._error(404, "not found")

    def do_POST(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        query = parse_qs(parsed.query)

        length = int(self.headers.get("Content-Length", "0"))
        if length <= 0:
            self._error(400, "empty body")
            return
        if length > MAX_BODY:
            self._error(413, "body too large")
            return

        body = self.rfile.read(length)
        content_type = self.headers.get("Content-Type", "")

        try:
            if parsed.path == "/stt":
                sample_rate = int(query.get("sample_rate", [TARGET_RATE])[0])
                use_vad = query.get("vad", ["1"])[0] not in ("0", "false", "no")
                self._json(200, self.app.transcribe(body, content_type, sample_rate, use_vad))
                return

            if parsed.path == "/tts":
                payload = json.loads(body)
                text = str(payload.get("text", "")).strip()
                if not text:
                    self._error(400, "text is required")
                    return

                speech = self.app.synthesize(text)
                self.send_response(200)
                self.send_header("Content-Type", "audio/wav")
                self.send_header("Content-Length", str(len(speech.wav)))
                self.send_header("X-Engine", speech.engine)
                self.send_header("X-Latency-Ms", str(speech.latency_ms))
                self.send_header("X-Duration-Ms", str(speech.duration_ms))
                self._cors()
                self.end_headers()
                self.wfile.write(speech.wav)
                return

            if parsed.path == "/vad":
                sample_rate = int(query.get("sample_rate", [TARGET_RATE])[0])
                pcm, rate = audio.to_pcm16_mono(body, sample_rate)
                pcm = audio.resample_pcm16(pcm, rate, TARGET_RATE)
                before = audio.duration_ms(pcm, TARGET_RATE)
                trimmed = self.app.vad.trim(pcm, TARGET_RATE)
                self._json(200, {
                    "audioMs": before,
                    "speechMs": audio.duration_ms(trimmed, TARGET_RATE),
                })
                return

            self._error(404, "not found")
        except Exception as exc:  # noqa: BLE001
            print(f"[voice] request failed: {exc}", file=sys.stderr)
            self._error(500, str(exc))

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        print(f"[voice] {self.address_string()} {format % args}", file=sys.stderr)


def build_app(args: argparse.Namespace) -> App:
    stt = stt_module.build_stt(
        args.stt,
        model_path=args.vosk_model,
        model_size=args.whisper_model,
        strict=args.strict,
    )
    tts = tts_module.build_tts(
        args.tts,
        model_path=args.piper_voice,
        strict=args.strict,
    )
    vad = vad_module.NoVAD() if args.vad == "none" else vad_module.EnergyVAD()
    return App(stt=stt, tts=tts, vad=vad)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", default=os.getenv("VOICE_HOST", "127.0.0.1"))
    parser.add_argument("--port", type=int, default=int(os.getenv("VOICE_PORT", "8090")))
    parser.add_argument("--stt", default=os.getenv("VOICE_STT", "auto"))
    parser.add_argument("--tts", default=os.getenv("VOICE_TTS", "auto"))
    parser.add_argument("--vad", default=os.getenv("VOICE_VAD", "energy"),
                        choices=["energy", "none"])
    parser.add_argument("--vosk-model", default=os.getenv("VOSK_MODEL_PATH", ""))
    parser.add_argument("--piper-voice", default=os.getenv("PIPER_VOICE_PATH", ""))
    parser.add_argument("--whisper-model", default=os.getenv("WHISPER_MODEL", "small"))
    parser.add_argument("--strict", action="store_true",
                        help="fail if the selected engine is unavailable")
    args = parser.parse_args()

    app = build_app(args)
    Handler.app = app

    server = ThreadingHTTPServer((args.host, args.port), Handler)
    print(
        f"[voice] listening on http://{args.host}:{args.port} "
        f"stt={app.stt.engine} tts={app.tts.engine} vad={type(app.vad).__name__}",
        file=sys.stderr,
    )
    server.serve_forever()


if __name__ == "__main__":
    main()
