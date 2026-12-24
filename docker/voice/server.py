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

Experimental: on a card the owner may choose Chatterbox as her voice, its
Turbo model or the smaller and quicker Nano (the X-Voice header, or POST
/hearing). It sounds more natural, takes more of
the card and a second or so longer to start a sentence, and is no longer
maintained by its makers, so nothing of it is in the image: its libraries and
model are downloaded to the models' volume when it is chosen and run in a
process of their own (chatter.py). It copies her voice from a sample Kokoro
speaks. Until it is ready, and whenever it fails, Kokoro speaks.
"""

import gc
import io
import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import ctranslate2
import numpy as np
import onnxruntime
from faster_whisper import WhisperModel
from faster_whisper.utils import _MODELS as MODEL_HOMES
from faster_whisper.utils import download_model
from huggingface_hub import HfApi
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

# The experimental voices: what chatter.py is told for each, their libraries
# (the release for what they need, then the makers' last code, which has the
# Nano model), the sample of her voice they copy, and where their process
# answers.
CHATTER_VOICES = {"chatterbox": [], "chatterbox-nano": ["nano"]}
CHATTER_LIBRARIES = "chatterbox-tts==0.1.7"
CHATTER_CODE = "https://github.com/resemble-ai/chatterbox/archive/ab55923c27757c90cfcc407baa57dc25a7d25217.zip"
CHATTER_HOME = os.path.join(STORE, "chatterbox")
CHATTER_SAMPLE = os.path.join(CHATTER_HOME, "mayka.wav")
CHATTER_URL = "http://127.0.0.1:8881"
SAMPLE_TEXT = (
    "Hello, this is Myka. I looked through the project this morning, and two work orders are ready for you "
    "to check. The first one adds the new settings page, and the second one fixes the sign in flow on the phone."
)
# Which of them is wanted ("" for none) and how far it is: "absent",
# "downloading" (its libraries, then its model, then loading), "ready" or
# "failed". Each time that changes hands the turn goes up, so work begun for
# an earlier choice knows to stop.
chatter_voice = ""
chatter_state = "absent"
chatter_process = None
chatter_turn = 0
# Whether its set-up is downloading (its libraries, or its model the first
# time) rather than only loading what is here.
chatter_installing = False
# About how much of the card it holds, in MiB, as its process last told.
chatter_took = 0
chatter_lock = threading.Lock()
# One download of the libraries at a time, whichever voice asked.
chatter_install = threading.Lock()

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
# What a model's home holds that is not downloaded with it.
NOT_FETCHED = (".gitattributes", "README.md")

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
CARD = os.environ.get("COMMITARIUM_VOICE_CARD", "") != "off" and card_found()
on_card = {part: CARD for part in ("ears", "voice")}


def no_card(part: str, error: Exception) -> None:
    on_card[part] = False
    print(f"[voice] the graphics card could not take the {part}, the processor does: {error}", flush=True)


def listener(name: str) -> WhisperModel:
    global ears_form
    if on_card["ears"]:
        # Its compact form first: about a quarter of the card's memory, and
        # no slower. A card that cannot take that form gets the full one.
        for form in ("int8_float32", "float32"):
            try:
                model = WhisperModel(where(name), device="cuda", compute_type=form)
                ears_form = form
                return model
            except ValueError:
                continue
            except Exception as error:  # noqa: BLE001 - too old a driver, no room left
                no_card("ears", error)
                break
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


def card_memory() -> tuple[int, int] | None:
    """The card's memory in use and in all, in MiB; None where it cannot be read."""
    try:
        told = subprocess.run(
            ["nvidia-smi", "--query-gpu=memory.used,memory.total", "--format=csv,noheader,nounits"],
            capture_output=True,
            text=True,
            timeout=5,
            check=True,
        ).stdout.splitlines()[0]
        used_now, total = (int(part) for part in told.split(","))
        return used_now, total
    except Exception:  # noqa: BLE001 - no such tool, no card
        return None


# About how much of the card each part took, in MiB: what the card's use
# grew by from before the part was loaded to after it first worked. Zero
# while it is not on the card.
took = {"hearing": 0, "kokoro": 0}
# The form the recognition model was last loaded in on the card.
ears_form = ""


# What each part was last counted to take when nothing else was moving onto
# the card, by its name (and for hearing, its model's).
usual: dict[str, int] = {}


def guessed(part: str, name: str) -> int:
    """About what a part takes on a card, in MiB, where it cannot be counted.

    From the homelab's card: Kokoro some 600 MiB for a sentence, and a
    recognition model a little over half its file's size in its compact form
    and twice it in its full one.
    """
    if part != "hearing":
        return 600
    try:
        size = os.path.getsize(os.path.join(where(name), "model.bin")) >> 20
    except OSError:
        return 0
    return size * 11 // 20 if ears_form == "int8_float32" else size * 2


def measured(part: str, on: bool, before: tuple[int, int] | None, name: str = "") -> None:
    """Counts what a part added to the card's use, off the thread that answers.

    While the experimental voice is loading too, the growth is not this
    part's alone: what it was last counted to take stands in.
    """
    if not (on and before):
        took[part] = 0
        return
    alone = chatter_state != "downloading"
    took[part] = usual.get(part + name) or guessed(part, name)

    def count() -> None:
        after = card_memory()
        if after and alone and chatter_state != "downloading" and took[part]:
            usual[part + name] = took[part] = max(0, after[0] - before[0])

    threading.Thread(target=count, daemon=True).start()


def folder_size(path: str) -> int:
    """What a folder holds, in bytes, for how far a download is."""
    size = 0
    for where_, _, files in os.walk(path):
        for name in files:
            try:
                size += os.lstat(os.path.join(where_, name)).st_size
            except OSError:
                pass
    return size


# How large each recognition model on its way is, in bytes, once known.
fetch_sizes: dict[str, int] = {}
# About what the experimental voice downloads the first time, in bytes: its
# libraries, which arrive packed in its temporary folder before they are
# unpacked, and then its model.
CHATTER_LIBRARIES_SIZE = 3177 << 20
CHATTER_MODEL_SIZE = 2900 << 20
# How far its download was last seen, so unpacking never counts backwards,
# and what its models' folder held when this set-up began.
chatter_seen = {"libraries": 0, "models_before": 0, "fresh": False}


def progress() -> dict:
    """For each download under way: how much is here and how much it is, in MiB.

    The whole is left out where it is not known.
    """
    with fetching_lock:
        models = [name for name, state in fetching.items() if state == "downloading"]
    under_way = {}
    for name in models:
        under_way[name] = {"done": folder_size(where(name)) >> 20}
        if name in fetch_sizes:
            under_way[name]["total"] = fetch_sizes[name] >> 20
    with chatter_lock:
        voice, installing = chatter_voice, chatter_state == "downloading" and chatter_installing
    if installing:
        models = max(0, folder_size(os.path.join(CHATTER_HOME, "hf")) - chatter_seen["models_before"])
        if chatter_seen["fresh"]:
            if os.path.exists(os.path.join(CHATTER_HOME, "env", ".ready")):
                chatter_seen["libraries"] = CHATTER_LIBRARIES_SIZE
            else:
                packed = min(folder_size(os.path.join(CHATTER_HOME, "tmp")), CHATTER_LIBRARIES_SIZE)
                chatter_seen["libraries"] = max(chatter_seen["libraries"], packed)
            # It is about that much: never shown as done before it is.
            total = CHATTER_LIBRARIES_SIZE + CHATTER_MODEL_SIZE
            done = min(chatter_seen["libraries"] + models, total * 99 // 100)
            under_way[voice] = {"done": done >> 20, "total": total >> 20}
        else:
            # Another of its models, whose size is not known.
            under_way[voice] = {"done": models >> 20}
    return under_way


def wav_of(samples, rate: int) -> bytes:
    pcm = (np.clip(samples, -1.0, 1.0) * 32767).astype("<i2")
    out = io.BytesIO()
    with wave.open(out, "wb") as audio:
        audio.setnchannels(1)
        audio.setsampwidth(2)
        audio.setframerate(rate)
        audio.writeframes(pcm.tobytes())
    return out.getvalue()


def chatter_stop(state: str = "absent", turn: int | None = None) -> None:
    """Ends the experimental voice's process, leaving what it downloaded.

    With a turn, only when that turn is still the current one.
    """
    global chatter_voice, chatter_state, chatter_process, chatter_turn, chatter_took
    with chatter_lock:
        if turn is not None and turn != chatter_turn:
            return
        process, chatter_process, chatter_state = chatter_process, None, state
        chatter_turn += 1
        chatter_took = 0
        if state == "absent":
            chatter_voice = ""
    if process is not None:
        process.kill()
        process.wait()


def want_chatterbox(voice: str, again: bool = False) -> None:
    """Gets an experimental voice ready, unless it is or is on its way.

    Only on a card: on a processor it speaks slower than speech. One that
    failed is tried `again` only when the owner chooses it once more.
    """
    global chatter_voice, chatter_state
    # By the card itself, not by whether Kokoro still runs on it: Kokoro
    # giving the card up says nothing about this voice.
    if not CARD:
        return
    with chatter_lock:
        same = chatter_voice == voice
        if same and (chatter_state in ("downloading", "ready") or (chatter_state == "failed" and not again)):
            return
    # The other one, or a failed one, makes way first.
    chatter_stop()
    with chatter_lock:
        if chatter_voice:
            return
        chatter_voice, chatter_state, turn = voice, "downloading", chatter_turn

    def work() -> None:
        global chatter_state, chatter_process, chatter_installing, chatter_took, used
        env = dict(
            os.environ,
            HF_HOME=os.path.join(CHATTER_HOME, "hf"),
            TMPDIR=os.path.join(CHATTER_HOME, "tmp"),
            NUMBA_CACHE_DIR=os.path.join(CHATTER_HOME, "tmp"),
            TQDM_DISABLE="1",
        )
        # Its libraries bring their own for the card.
        env.pop("LD_LIBRARY_PATH", None)
        venv = os.path.join(CHATTER_HOME, "env")
        pip = [os.path.join(venv, "bin", "pip"), "install", "--quiet", "--no-cache-dir"]
        # Its models are marked once a start has brought them, each its own.
        fetched = os.path.join(CHATTER_HOME, "hf", f".{voice}-ready")
        try:
            with chatter_lock:
                if turn == chatter_turn:
                    chatter_seen.update(
                        libraries=0,
                        models_before=folder_size(os.path.join(CHATTER_HOME, "hf")),
                        fresh=not os.path.exists(os.path.join(venv, ".ready")),
                    )
                    chatter_installing = not (os.path.exists(os.path.join(venv, ".ready")) and os.path.exists(fetched))
            with chatter_install:
                if not os.path.exists(os.path.join(venv, ".ready")):
                    shutil.rmtree(CHATTER_HOME, ignore_errors=True)
                    os.makedirs(env["TMPDIR"])
                    subprocess.run([sys.executable, "-m", "venv", venv], check=True, env=env)
                    subprocess.run([*pip, CHATTER_LIBRARIES], check=True, env=env)
                    subprocess.run([*pip, "--no-deps", "--force-reinstall", CHATTER_CODE], check=True, env=env)
                    open(os.path.join(venv, ".ready"), "w").close()
                if not os.path.exists(CHATTER_SAMPLE):
                    # Her voice as Kokoro speaks it, on the processor: the
                    # card is kept for the model that copies it.
                    kokoro_cpu = Kokoro.from_session(
                        onnxruntime.InferenceSession("/model/kokoro-v1.0.onnx", providers=["CPUExecutionProvider"]),
                        "/model/voices-v1.0.bin",
                    )
                    samples, rate = kokoro_cpu.create(SAMPLE_TEXT, voice=VOICE, speed=1.0, lang="en-us")
                    with open(CHATTER_SAMPLE, "wb") as sample:
                        sample.write(wav_of(samples, rate))
            with chatter_lock:
                if turn != chatter_turn:
                    return
                process = chatter_process = subprocess.Popen(
                    [
                        os.path.join(venv, "bin", "python"),
                        os.path.join(os.path.dirname(os.path.abspath(__file__)), "chatter.py"),
                        CHATTER_SAMPLE,
                        *CHATTER_VOICES[voice],
                    ],
                    env=env,
                )
            # Its first start downloads the model, some GB.
            while process.poll() is None:
                try:
                    with urllib.request.urlopen(CHATTER_URL + "/health", timeout=2) as health:
                        holds = int(health.headers.get("X-Card-MiB") or 0)
                        with chatter_lock:
                            if turn == chatter_turn:
                                chatter_state = "ready"
                                chatter_took = holds
                                chatter_installing = False
                                open(fetched, "w").close()
                                # Made ready from Settings, it waits for a
                                # call as long as one that just spoke.
                                used = time.monotonic()
                        return
                except OSError:
                    time.sleep(2)
            raise RuntimeError(f"its process ended ({process.returncode})")
        except Exception as error:  # noqa: BLE001 - no network, no room, a card it cannot use
            print(f"[voice] the experimental voice could not be had, Kokoro speaks: {error}", flush=True)
            chatter_stop("failed", turn)

    threading.Thread(target=work, daemon=True).start()


def chatter_says(text: str) -> bytes | None:
    """The sentence in the experimental voice; None when Kokoro is to say it."""
    global chatter_took
    with chatter_lock:
        if chatter_state != "ready":
            return None
        turn = chatter_turn
    try:
        request = urllib.request.Request(
            CHATTER_URL + "/speech",
            data=json.dumps({"text": text}).encode(),
            headers={"Content-Type": "application/json"},
        )
        with urllib.request.urlopen(request, timeout=60) as response:
            sound, holds = response.read(), int(response.headers.get("X-Card-MiB") or 0)
        with chatter_lock:
            if turn == chatter_turn:
                chatter_took = holds
        return sound
    except urllib.error.HTTPError as error:
        # It is there and could not say this one sentence: Kokoro says it.
        print(f"[voice] the experimental voice could not say a sentence, Kokoro does: {error}", flush=True)
        return None
    except OSError as error:
        # Its process is gone or hangs. Not when the choice changed
        # meanwhile: that ended it, and the new one is not to blame.
        print(f"[voice] the experimental voice gave out, Kokoro speaks: {error}", flush=True)
        chatter_stop("failed", turn)
        return None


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
            try:
                files = HfApi().model_info(MODEL_HOMES[name], files_metadata=True).siblings
                fetch_sizes[name] = sum(file.size or 0 for file in files if file.rfilename not in NOT_FETCHED)
            except Exception:  # noqa: BLE001 - its size is only for showing how far it is
                pass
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
    memory = card_memory() if CARD else None
    return {
        # The card's memory in MiB: in use and in all, and about how much of
        # it her hearing and her voice hold.
        **(
            {
                "memory": {
                    "used": memory[0],
                    "total": memory[1],
                    # Counted apart, so never more together than is in use.
                    "hearing": min(took["hearing"], memory[0]),
                    "voice": min(took["kokoro"] + chatter_took, max(0, memory[0] - took["hearing"])),
                }
            }
            if memory
            else {}
        ),
        # Downloads under way, by the name of what is downloaded.
        "progress": progress(),
        "built_in": BUILT_IN,
        "loaded": whisper_name,
        # Whether the graphics card does any of the work.
        "card": any(on_card.values()),
        # The experimental voice, where a card can run it.
        "voice": {
            name: "unavailable" if not CARD else chatter_state if name == chatter_voice else "absent"
            for name in CHATTER_VOICES
        },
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
    "you",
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


def text_of(remark: bytes, wanted: str = "", wait: bool = True, voice: str = "") -> str | None:
    """The words in a remark; None when it would have to wait and may not."""
    global whisper, whisper_name, used
    if voice in CHATTER_VOICES:
        # A call opens with a remark: her voice loads while it is heard.
        want_chatterbox(voice)
    samples = np.frombuffer(remark[: len(remark) // 2 * 2], dtype="<i2").astype(np.float32) / 32768.0
    # The model the owner chose, once it is here; the built-in one until then.
    fetch(wanted)
    name = wanted if wanted in OFFERED and ready(wanted) else BUILT_IN
    # A look at a remark still being said gives way to a finished one.
    if not one_remark_at_a_time.acquire(blocking=wait):
        return None
    try:
        loaded_now = whisper_name != name
        if loaded_now:
            whisper, whisper_name = None, None
            gc.collect()
            before = card_memory() if on_card["ears"] else None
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
            words = heard()
            if loaded_now:
                measured("hearing", on_card["ears"], before, name)
            return words
        except Exception as error:  # noqa: BLE001
            took["hearing"] = 0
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


def speech(text: str, voice: str = "") -> bytes:
    global kokoro, used
    with one_at_a_time:
        used = time.monotonic()
        said = NAME.sub("Myka", text)
        if voice in CHATTER_VOICES:
            want_chatterbox(voice)
            sound = chatter_says(said)
            if sound is not None:
                # Kokoro gives the card back while the other voice speaks.
                if kokoro is not None:
                    kokoro = None
                    took["kokoro"] = 0
                    gc.collect()
                return sound
        elif chatter_voice:
            # No longer chosen: its process and its share of the card go.
            chatter_stop()
        loaded_now = kokoro is None
        if loaded_now:
            before = card_memory() if on_card["voice"] else None
            kokoro = speaker()
        try:
            samples, rate = kokoro.create(said, voice=VOICE, speed=1.0, lang="en-us")
            if loaded_now:
                measured("kokoro", on_card["voice"], before)
        except Exception as error:  # noqa: BLE001
            took["kokoro"] = 0
            if not on_card["voice"]:
                raise
            # As with the ears: the processor says this and what follows.
            no_card("voice", error)
            kokoro = None
            gc.collect()
            kokoro = speaker()
            samples, rate = kokoro.create(said, voice=VOICE, speed=1.0, lang="en-us")
    return wav_of(samples, rate)


def let_go_when_idle() -> None:
    global kokoro, whisper, whisper_name
    while True:
        time.sleep(60)
        if (kokoro is None and whisper is None and chatter_state != "ready") or time.monotonic() - used < IDLE:
            continue
        with one_at_a_time, one_remark_at_a_time:
            if time.monotonic() - used >= IDLE:
                kokoro, whisper, whisper_name = None, None, None
                took["hearing"] = took["kokoro"] = 0
                if chatter_state == "ready":
                    chatter_stop()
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
                voice=self.headers.get("X-Voice", "").strip(),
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
            chosen = self.body() or {}
            fetch(str(chosen.get("name", "")).strip(), again=True)
            voice = str(chosen.get("voice", "")).strip()
            if voice in CHATTER_VOICES:
                want_chatterbox(voice, again=True)
            elif chatter_voice:
                chatter_stop()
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
            sound = speech(text, self.headers.get("X-Voice", "").strip())
        except Exception as error:  # noqa: BLE001 - whatever the model trips on
            self.answer(500, "text/plain", str(error).encode()[:500])
            return
        self.answer(200, "audio/wav", sound)

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        pass


if __name__ == "__main__":
    threading.Thread(target=let_go_when_idle, daemon=True).start()
    ThreadingHTTPServer(("0.0.0.0", 8880), Handler).serve_forever()
