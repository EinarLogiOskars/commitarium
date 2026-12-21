"""Mayka's voice: turns a sentence into speech with the open Kokoro model.

The coordinator asks for one sentence at a time (POST /speech) and hands the
audio to the app on a call. Nothing leaves the server. The model speaks
several times faster than real time on an ordinary processor; requests are
answered one at a time, in the order they came, so a reply's first sentence is
never held up by its later ones.
"""

import io
import json
import os
import re
import threading
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from kokoro_onnx import Kokoro

VOICE = os.environ.get("COMMITARIUM_VOICE", "af_heart")
MAX_TEXT = 2000

kokoro = Kokoro("/model/kokoro-v1.0.onnx", "/model/voices-v1.0.bin")
one_at_a_time = threading.Lock()

# Her name is Spanish, short for María del Carmen, and said like "mica". The
# model reads it as English unless it is spelled the way it sounds.
NAME = re.compile(r"\bMayka\b", re.IGNORECASE)


def speech(text: str) -> bytes:
    with one_at_a_time:
        samples, rate = kokoro.create(NAME.sub("Myka", text), voice=VOICE, speed=1.0, lang="en-us")
    pcm = (np.clip(samples, -1.0, 1.0) * 32767).astype("<i2")
    out = io.BytesIO()
    with wave.open(out, "wb") as audio:
        audio.setnchannels(1)
        audio.setsampwidth(2)
        audio.setframerate(rate)
        audio.writeframes(pcm.tobytes())
    return out.getvalue()


class Handler(BaseHTTPRequestHandler):
    def answer(self, status: int, kind: str, body: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:
        if self.path == "/health":
            self.answer(200, "text/plain", b"ok")
        else:
            self.answer(404, "text/plain", b"not found")

    def do_POST(self) -> None:
        if self.path != "/speech":
            self.answer(404, "text/plain", b"not found")
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            text = str(json.loads(self.rfile.read(length))["text"]).strip()
        except (ValueError, KeyError, TypeError):
            self.answer(400, "text/plain", b"expected {\"text\": ...}")
            return
        if not text or len(text) > MAX_TEXT:
            self.answer(400, "text/plain", b"text is empty or too long")
            return
        try:
            sound = speech(text)
        except Exception as error:  # noqa: BLE001 - whatever the model trips on
            self.answer(500, "text/plain", str(error).encode()[:500])
            return
        self.answer(200, "audio/wav", sound)

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        pass


if __name__ == "__main__":
    # Say something once, so the first sentence of a call is not the slow one.
    speech("Ready.")
    ThreadingHTTPServer(("0.0.0.0", 8880), Handler).serve_forever()
