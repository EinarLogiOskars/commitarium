"""Mayka's voice and ears on a call. Nothing said leaves the server.

Voice: turns a sentence into speech with the open Kokoro model. The
coordinator asks for one sentence at a time (POST /speech) and hands the audio
to the app. The model speaks several times faster than real time on an
ordinary processor; requests are answered one at a time, in the order they
came, so a reply's first sentence is never held up by its later ones.

Ears: turns what the user said into text with the open Whisper model (POST
/text, the remark as 16 kHz mono 16-bit samples). It hears through noise, a
low voice and unusual names far better than a phone's own recognition. One
size of the model comes with the image; the server's owner may choose a
smaller or a larger one (the X-Hearing header, or POST /hearing), which is
downloaded once and kept. Until it is there the built-in one listens.

Nothing is loaded until it is asked for, and what has not been used for a
while is let go, so a server that never takes a call spends no memory on one.

Where the image has the libraries for it and the server an NVIDIA graphics
card, both models run on the card, which is several times faster. Anything
the card cannot do is done on the processor instead.
"""

import gc
import io
import json
import os
import re
import shutil
import threading
import time
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import ctranslate2
import numpy as np
import onnxruntime
from faster_whisper import WhisperModel
from faster_whisper.utils import download_model
from kokoro_onnx import Kokoro

VOICE = os.environ.get("COMMITARIUM_VOICE", "af_heart")
MAX_TEXT = 2000
# A minute of talk, at 16 kHz and two bytes a sample.
MAX_REMARK = 60 * 16000 * 2
# What is loaded and unused this long is let go.
IDLE = 30 * 60

# The recognition models on offer, smallest first. The built-in one is in the
# image; the others are downloaded to STORE when chosen.
OFFERED = ("tiny.en", "base.en", "small.en", "medium.en", "large-v3-turbo", "large-v3")
BUILT_IN = "small.en"
STORE = "/models"

one_at_a_time = threading.Lock()
one_remark_at_a_time = threading.Lock()
kokoro = None
whisper = None
whisper_name = None
used = time.monotonic()
# Models on their way, or that could not be had: name to "downloading" or
# "failed".
fetching: dict[str, str] = {}
fetching_lock = threading.Lock()

# Her name is Spanish, short for María del Carmen, and said like "mica". The
# model reads it as English unless it is spelled the way it sounds.
NAME = re.compile(r"\bMayka\b", re.IGNORECASE)
# Names the recognition would not guess; it leans towards words it was shown.
KNOWN = "Mayka, Commitarium."
# Her name as it is still heard at times: it sounds like all of these.
HEARD_NAME = re.compile(r"\b(Myka|Micah|Maika|Mica)\b", re.IGNORECASE)




def card_found() -> bool:
    try:
        return ctranslate2.get_cuda_device_count() > 0
    except Exception:  # noqa: BLE001 - no driver, no libraries
        return False


# Whether each model goes on a graphics card. Turned off for good the first
# time the card cannot take that model, so a call is slowed once and not
# each time.
on_card = {
    part: os.environ.get("COMMITARIUM_VOICE_CARD", "") != "off" and card_found() for part in ("ears", "voice")
}


def no_card(part: str, error: Exception) -> None:
    on_card[part] = False
    print(f"[voice] the graphics card could not take the {part}, the processor does: {error}", flush=True)


def listener(name: str) -> WhisperModel:
    if on_card["ears"]:
        try:
            return WhisperModel(where(name), device="cuda", compute_type="float32")
        except Exception as error:  # noqa: BLE001 - too old a driver, no room left
            no_card("ears", error)
    return WhisperModel(where(name), device="cpu", compute_type="int8")


def speaker() -> Kokoro:
    model, voices = "/model/kokoro-v1.0.onnx", "/model/voices-v1.0.bin"
    if on_card["voice"] and "CUDAExecutionProvider" in onnxruntime.get_available_providers():
        try:
            session = onnxruntime.InferenceSession(model, providers=["CUDAExecutionProvider", "CPUExecutionProvider"])
            # A card it cannot use is not an error to the library: it takes
            # the processor and says nothing.
            if "CUDAExecutionProvider" in session.get_providers():
                return Kokoro.from_session(session, voices)
            no_card("voice", RuntimeError("the speech library would not use it"))
        except Exception as error:  # noqa: BLE001
            no_card("voice", error)
    on_card["voice"] = False
    return Kokoro.from_session(onnxruntime.InferenceSession(model, providers=["CPUExecutionProvider"]), voices)


def where(name: str) -> str:
    return "/model/whisper" if name == BUILT_IN else os.path.join(STORE, name)


def ready(name: str) -> bool:
    return name == BUILT_IN or os.path.exists(os.path.join(STORE, name, ".ready"))


def fetch(name: str, again: bool = False) -> None:
    """Starts downloading a model on offer, unless it is here or on its way.

    One that could not be had is tried `again` only when the owner chooses
    it once more, not with every remark of a call.
    """
    if name not in OFFERED:
        return
    with fetching_lock:
        # Looked at under the lock: a download finishing just now must not
        # be taken for one to start, which would delete what it brought.
        if ready(name) or fetching.get(name) == "downloading":
            return
        if fetching.get(name) == "failed" and not again:
            return
        fetching[name] = "downloading"

    def work() -> None:
        target = where(name)
        try:
            shutil.rmtree(target, ignore_errors=True)
            download_model(name, output_dir=target)
            with fetching_lock:
                open(os.path.join(target, ".ready"), "w").close()
                fetching.pop(name, None)
        except Exception:  # noqa: BLE001 - no network, no room, no such model
            shutil.rmtree(target, ignore_errors=True)
            with fetching_lock:
                fetching[name] = "failed"

    threading.Thread(target=work, daemon=True).start()


def hearing() -> dict:
    with fetching_lock:
        on_their_way = dict(fetching)
    return {
        "built_in": BUILT_IN,
        "loaded": whisper_name,
        # Whether the graphics card does any of the work.
        "card": any(on_card.values()),
        "models": {name: "ready" if ready(name) else on_their_way.get(name, "absent") for name in OFFERED},
    }


# What the model says for a click, a breath or a hum: the closing lines of
# the videos it learned from. Said for real they are heard clearly, so one of
# these counts only when the model is sure of it.
PHANTOMS = {
    "thank you",
    "thank you very much",
    "thanks",
    "thanks for watching",
    "thank you for watching",
    "bye",
    "bye bye",
    "you",
    "okay",
    "so",
}


def made_up(part) -> bool:
    """Whether a part of a remark is words the model made up for a noise."""
    said = re.sub(r"[^a-z ]", "", part.text.lower()).strip()
    if said not in PHANTOMS:
        return False
    unsure = part.no_speech_prob > 0.2 or part.avg_logprob < -0.5
    if unsure:
        print(
            f"left out {part.text.strip()!r}: likely a noise "
            f"(no speech {part.no_speech_prob:.2f}, sureness {part.avg_logprob:.2f})",
            flush=True,
        )
    return unsure


def text_of(remark: bytes, wanted: str = "", wait: bool = True) -> str | None:
    """The words in a remark; None when it would have to wait and may not."""
    global whisper, whisper_name, used
    samples = np.frombuffer(remark[: len(remark) // 2 * 2], dtype="<i2").astype(np.float32) / 32768.0
    # The model the owner chose, once it is here; the built-in one until then.
    fetch(wanted)
    name = wanted if wanted in OFFERED and ready(wanted) else BUILT_IN
    # A look at a remark still being said gives way to a finished one.
    if not one_remark_at_a_time.acquire(blocking=wait):
        return None
    try:
        if whisper_name != name:
            whisper, whisper_name = None, None
            gc.collect()
            whisper, whisper_name = listener(name), name
        used = time.monotonic()

        def heard() -> str:
            # Each remark stands alone; the parts with no voice in them are
            # left out, since the model makes up words for silence.
            parts, _ = whisper.transcribe(
                samples,
                language="en",
                beam_size=5,
                initial_prompt=KNOWN,
                condition_on_previous_text=False,
                vad_filter=True,
            )
            words = " ".join(part.text.strip() for part in parts if not made_up(part)).strip()
            return HEARD_NAME.sub("Mayka", words)

        try:
            return heard()
        except Exception as error:  # noqa: BLE001
            if not on_card["ears"]:
                raise
            # The card gave out mid-remark (no room left, say): the
            # processor hears this one and those after it.
            no_card("ears", error)
            whisper = None
            gc.collect()
            whisper = listener(name)
            return heard()
    finally:
        one_remark_at_a_time.release()


def speech(text: str) -> bytes:
    global kokoro, used
    with one_at_a_time:
        if kokoro is None:
            kokoro = speaker()
        used = time.monotonic()
        said = NAME.sub("Myka", text)
        try:
            samples, rate = kokoro.create(said, voice=VOICE, speed=1.0, lang="en-us")
        except Exception as error:  # noqa: BLE001
            if not on_card["voice"]:
                raise
            # As with the ears: the processor says this and what follows.
            no_card("voice", error)
            kokoro = None
            gc.collect()
            kokoro = speaker()
            samples, rate = kokoro.create(said, voice=VOICE, speed=1.0, lang="en-us")
    pcm = (np.clip(samples, -1.0, 1.0) * 32767).astype("<i2")
    out = io.BytesIO()
    with wave.open(out, "wb") as audio:
        audio.setnchannels(1)
        audio.setsampwidth(2)
        audio.setframerate(rate)
        audio.writeframes(pcm.tobytes())
    return out.getvalue()


def let_go_when_idle() -> None:
    global kokoro, whisper, whisper_name
    while True:
        time.sleep(60)
        if (kokoro is None and whisper is None) or time.monotonic() - used < IDLE:
            continue
        with one_at_a_time, one_remark_at_a_time:
            if time.monotonic() - used >= IDLE:
                kokoro, whisper, whisper_name = None, None, None
        gc.collect()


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
        elif self.path == "/hearing":
            self.answer(200, "application/json", json.dumps(hearing()).encode())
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
            text = text_of(
                self.rfile.read(length),
                wanted=self.headers.get("X-Hearing", "").strip(),
                wait=not self.path.endswith("?live=1"),
            )
        except Exception as error:  # noqa: BLE001 - whatever the model trips on
            self.answer(500, "text/plain", str(error).encode()[:500])
            return
        if text is None:
            self.answer(429, "text/plain", b"busy with a finished remark")
            return
        self.answer(200, "application/json", json.dumps({"text": text}).encode())

    def body(self) -> dict | None:
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if length <= 0 or length > 4 * MAX_TEXT:
                return None
            body = json.loads(self.rfile.read(length))
            return body if isinstance(body, dict) else None
        except (ValueError, TypeError):
            return None

    def do_POST(self) -> None:
        if self.path in ("/text", "/text?live=1"):
            self.hear()
            return
        if self.path == "/hearing":
            # The owner chose a model: have it here before the next call.
            fetch(str((self.body() or {}).get("name", "")).strip(), again=True)
            self.answer(200, "application/json", json.dumps(hearing()).encode())
            return
        if self.path != "/speech":
            self.answer(404, "text/plain", b"not found")
            return
        text = str((self.body() or {}).get("text", "")).strip()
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
    threading.Thread(target=let_go_when_idle, daemon=True).start()
    ThreadingHTTPServer(("0.0.0.0", 8880), Handler).serve_forever()
