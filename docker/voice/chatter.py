"""The experimental voice's own process: Chatterbox on the graphics card, its
Turbo model or, told "nano", the smaller Nano.

Started by server.py with the libraries it downloaded, and the sample of her
voice to copy. Answers server.py only, on this machine: GET /health once the
model is loaded, POST /speech with a sentence for its sound.
"""

import io
import json
import sys
import wave
from http.server import BaseHTTPRequestHandler, HTTPServer

import numpy as np
import torch
from chatterbox.tts_turbo import ChatterboxTurboTTS

# About what the card holds for this process besides what the model's
# library counts, in MiB: its working context there.
CONTEXT = 150

model = ChatterboxTurboTTS.from_pretrained(device="cuda", nano="nano" in sys.argv[2:])
model.prepare_conditionals(sys.argv[1])


class Handler(BaseHTTPRequestHandler):
    def answer(self, status: int, kind: str, body: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        # About how much of the card this process holds.
        self.send_header("X-Card-MiB", str((torch.cuda.memory_reserved() >> 20) + CONTEXT))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:
        self.answer(200, "text/plain", b"ok")

    def do_POST(self) -> None:
        try:
            text = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))))["text"]
            samples = model.generate(text).squeeze().cpu().numpy()
            pcm = (np.clip(samples, -1.0, 1.0) * 32767).astype("<i2")
            out = io.BytesIO()
            with wave.open(out, "wb") as audio:
                audio.setnchannels(1)
                audio.setsampwidth(2)
                audio.setframerate(model.sr)
                audio.writeframes(pcm.tobytes())
            self.answer(200, "audio/wav", out.getvalue())
        except Exception as error:  # noqa: BLE001 - whatever the model trips on
            self.answer(500, "text/plain", str(error).encode()[:500])

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        pass


HTTPServer(("127.0.0.1", 8881), Handler).serve_forever()
