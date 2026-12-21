"""Mayka's voice and ears on a call. Nothing leaves the server.

Voice: turns a sentence into speech with the open Kokoro model. The
coordinator asks for one sentence at a time (POST /speech) and hands the audio
to the app. The model speaks several times faster than real time on an
ordinary processor; requests are answered one at a time, in the order they
came, so a reply's first sentence is never held up by its later ones.

Ears: turns what the user said into text with the open Whisper model (POST
/text, the remark as 16 kHz mono 16-bit samples). It hears through noise, a
low voice and unusual names far better than a phone's own recognition.
"""

import io
import json
import os
import re
import threading
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from faster_whisper import WhisperModel
from kokoro_onnx import Kokoro

VOICE = os.environ.get("COMMITARIUM_VOICE", "af_heart")
MAX_TEXT = 2000

kokoro = Kokoro("/model/kokoro-v1.0.onnx", "/model/voices-v1.0.bin")
one_at_a_time = threading.Lock()

# A minute of talk, at 16 kHz and two bytes a sample.
MAX_REMARK = 60 * 16000 * 2
whisper = WhisperModel("/model/whisper", device="cpu", compute_type="int8")
one_remark_at_a_time = threading.Lock()
# Names the model would not guess; it leans towards words it was shown.
KNOWN = "Mayka, Commitarium."
# Her name as it is still heard at times: it sounds like all of these.
HEARD_NAME = re.compile(r"\b(Myka|Micah|Maika|Mica)\b", re.IGNORECASE)


def text_of(remark: bytes, wait: bool = True) -> str | None:
    """The words in a remark; None when it would have to wait and may not."""
    samples = np.frombuffer(remark[: len(remark) // 2 * 2], dtype="<i2").astype(np.float32) / 32768.0
    # A look at a remark still being said gives way to a finished one.
    if not one_remark_at_a_time.acquire(blocking=wait):
        return None
    try:
        # Each remark stands alone; the parts with no voice in them are left
        # out, since the model makes up words for silence.
        parts, _ = whisper.transcribe(
            samples,
            language="en",
            beam_size=5,
            initial_prompt=KNOWN,
            condition_on_previous_text=False,
            vad_filter=True,
        )
        return HEARD_NAME.sub("Mayka", " ".join(part.text.strip() for part in parts).strip())
    finally:
        one_remark_at_a_time.release()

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

    def hear(self) -> None:
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        if length <= 0 or length > MAX_REMARK:
            self.answer(400, "text/plain", b"the remark is empty or too long")
            return
        try:
            text = text_of(self.rfile.read(length), wait=not self.path.endswith("?live=1"))
        except Exception as error:  # noqa: BLE001 - whatever the model trips on
            self.answer(500, "text/plain", str(error).encode()[:500])
            return
        if text is None:
            self.answer(429, "text/plain", b"busy with a finished remark")
            return
        self.answer(200, "application/json", json.dumps({"text": text}).encode())

    def do_POST(self) -> None:
        if self.path in ("/text", "/text?live=1"):
            self.hear()
            return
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
    text_of(bytes(16000 * 2))
    ThreadingHTTPServer(("0.0.0.0", 8880), Handler).serve_forever()
