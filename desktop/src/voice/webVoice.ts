// The speech at both ends of a call on a computer: the page's own microphone
// and sound, in place of the phone's (Voice.swift), telling the call the same
// events. It has no speech recognition of its own: it only tells when
// someone is speaking, and the server's recognition makes the words out from
// the sound. So "hearing" and "heard" carry no words here.

type Tell = (event: { kind: string; text: string }) => void;

const told = new Set<Tell>();
const say = (kind: string, text = "") => {
  for (const tell of [...told]) tell({ kind, text });
};

/** Hears what the computer's speech tells; the returned function stops it. */
export function onWebVoice(tell: Tell): () => void {
  told.add(tell);
  return () => void told.delete(tell);
}

/** Whether this page can listen at all. */
export const webVoiceCan = () =>
  typeof navigator !== "undefined" && Boolean(navigator.mediaDevices?.getUserMedia);

// How a remark is told from the room, in seconds; as on the phone.
const PAUSE = 1.3;
const LULL = 0.5;
/** A voice has to sound this long before it opens a remark, and this long in
 * all for the remark to count: a click or a cough is neither. */
const OPENS = 0.12;
const COUNTS = 0.25;
const LONGEST = 60;
/** Sound kept from before a remark opens, so its first word is whole. */
const BEFORE = 0.6;
const RATE = 16000;

// ---- Listening ----

let active = false;
let stream: MediaStream | null = null;
let ears: AudioContext | null = null;
/** Each start has a number: one overtaken by a stop does nothing more. */
let starts = 0;

let before: Int16Array[] = [];
let beforeLength = 0;
let remark: Int16Array[] | null = null;
let remarkLength = 0;
const finished: Uint8Array[] = [];

function bytes(parts: Int16Array[], length: number): Uint8Array {
  const whole = new Int16Array(length);
  let at = 0;
  for (const part of parts) {
    whole.set(part, at);
    at += part.length;
  }
  return new Uint8Array(whole.buffer);
}

/**
 * Takes the microphone's sound as it comes, at its own rate, and tells the
 * remarks in it apart from the room.
 */
export function hearer(rate: number): (samples: Float32Array) => void {
  const step = Math.max(rate / RATE, 1);
  let sum = 0;
  let count = 0;
  let along = 0;
  let room = 0.02;
  let clock = 0;
  let voiced = 0;
  let voicedInAll = 0;
  let lastSound = 0;
  let opened = 0;
  let lulled = false;

  return (samples) => {
    const length = samples.length / rate;
    clock += length;
    // Down to the server's rate: each sample out is the mean of its stretch.
    const out = new Int16Array(Math.ceil(samples.length / step) + 1);
    let made = 0;
    let power = 0;
    for (let i = 0; i < samples.length; i++) {
      const sample = samples[i];
      power += sample * sample;
      sum += sample;
      count += 1;
      along += 1;
      if (along >= step) {
        along -= step;
        out[made++] = Math.max(-32768, Math.min(32767, Math.round((sum / count) * 32767)));
        sum = 0;
        count = 0;
      }
    }
    const sound = out.subarray(0, made);
    const level = Math.sqrt(power / samples.length);
    room = Math.min(Math.max(level, 0.0005), room * 1.002);
    say("loud", Math.min(1, Math.max(0, level - room) * 14).toFixed(2));
    const voice = level > Math.max(room * 3, 0.003);
    voiced = voice ? voiced + length : 0;
    if (voice) lastSound = clock;

    if (!remark) {
      before.push(sound);
      beforeLength += sound.length;
      while (before.length > 1 && beforeLength - before[0].length >= BEFORE * RATE) {
        beforeLength -= before[0].length;
        before.shift();
      }
      if (voiced < OPENS) return;
      remark = before;
      remarkLength = beforeLength;
      before = [];
      beforeLength = 0;
      opened = clock;
      voicedInAll = voiced;
      lulled = false;
      return;
    }
    remark.push(sound);
    remarkLength += sound.length;
    if (voice) {
      // Told only once it counts: a noise that opened it is never heard of,
      // so every remark told of is also closed.
      if (voicedInAll < COUNTS && voicedInAll + length >= COUNTS) say("hearing");
      voicedInAll += length;
      if (lulled) {
        lulled = false;
        say("resumed");
      }
      if (clock - opened < LONGEST) return;
    }
    const silence = clock - lastSound;
    if (silence >= LULL && !lulled && voicedInAll >= COUNTS) {
      lulled = true;
      say("lull");
    }
    if (silence < PAUSE && clock - opened < LONGEST) return;
    const whole = bytes(remark, remarkLength);
    remark = null;
    remarkLength = 0;
    if (voicedInAll < COUNTS) return;
    finished.push(whole);
    say("closed");
    say("heard");
  };
}

function listen(context: AudioContext, source: MediaStreamAudioSourceNode) {
  // Deprecated, and the one tap on the microphone every webview has.
  const tap = context.createScriptProcessor(2048, 1, 1);
  const mute = context.createGain();
  mute.gain.value = 0;
  source.connect(tap);
  tap.connect(mute);
  mute.connect(context.destination);
  const hear = hearer(context.sampleRate);
  tap.onaudioprocess = (event) => {
    if (active) hear(event.inputBuffer.getChannelData(0));
  };
}

function quietDown() {
  active = false;
  starts += 1;
  for (const track of stream?.getTracks() ?? []) track.stop();
  stream = null;
  void ears?.close().catch(() => undefined);
  ears = null;
  before = [];
  beforeLength = 0;
  remark = null;
  remarkLength = 0;
  finished.length = 0;
  silence();
}

/** Starts listening; the first time, the computer asks for the microphone. */
export async function webVoiceStart(): Promise<void> {
  if (active) {
    // Already listening, for a message being said: the call takes it over.
    say("started");
    return;
  }
  const mine = ++starts;
  reading = false;
  silence();
  said = 0;
  let heard: MediaStream;
  try {
    // The computer takes her voice out of what the microphone hears, so she
    // can be talked over without headphones.
    heard = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
    });
  } catch (error) {
    if (mine !== starts) return;
    const name = error instanceof DOMException ? error.name : "";
    if (name === "NotAllowedError" || name === "SecurityError") say("denied", "microphone");
    else say("failed", "No microphone could be used.");
    return;
  }
  if (mine !== starts) {
    for (const track of heard.getTracks()) track.stop();
    return;
  }
  stream = heard;
  ears = new AudioContext();
  void ears.resume().catch(() => undefined);
  active = true;
  listen(ears, ears.createMediaStreamSource(heard));
  // The microphone unplugged, or taken away: the call is over.
  for (const track of heard.getTracks()) {
    track.onended = () => {
      if (mine !== starts) return;
      quietDown();
      say("failed", "The microphone stopped.");
    };
  }
  say("started");
}

/** Mutes the microphone, or opens it again: muted, it hears nothing. */
export function webVoiceMute(muted: boolean) {
  for (const track of stream?.getTracks() ?? []) track.enabled = !muted;
}

export function webVoiceStop() {
  if (!active) {
    // Not listening yet: a start still asking for the microphone is dropped.
    starts += 1;
    return;
  }
  quietDown();
  say("ended");
}

/** The sound of what the user said (16 kHz, one channel, 16-bit): the oldest
 * finished remark, or the one being said so far. */
export function webVoiceAudio(done: boolean): Uint8Array {
  if (done) return finished.shift() ?? new Uint8Array();
  return remark ? bytes(remark, remarkLength) : new Uint8Array();
}

// ---- Speaking ----

type Line = { sound: Uint8Array } | { words: string };

let reading = false;
let lines: Line[] = [];
let saying = false;
let said = 0;
/** Each silence has a number: a sentence that ends after one says nothing. */
let silences = 0;
let mouth: AudioContext | null = null;
let playing: AudioBufferSourceNode | null = null;
let meter: ReturnType<typeof setInterval> | null = null;
/** Held while it is said: let go of, its end might never be told. */
const uttering = new Set<SpeechSynthesisUtterance>();
/** A sentence whose end is never told is taken as said after this long
 * past its length, so a call cannot stay on "speaking" for good. */
const OVERDUE_MS = 3000;
let overdue: ReturnType<typeof setTimeout> | null = null;

function silence() {
  silences += 1;
  lines = [];
  saying = false;
  if (playing) {
    playing.onended = null;
    try {
      playing.stop();
    } catch {
      // Not started yet.
    }
    playing = null;
  }
  if (meter) clearInterval(meter);
  meter = null;
  if (overdue) clearTimeout(overdue);
  overdue = null;
  uttering.clear();
  if (typeof speechSynthesis !== "undefined") speechSynthesis.cancel();
}

function sentenceSaid(of: number) {
  if (of !== silences || !saying) return;
  saying = false;
  said += 1;
  playing = null;
  uttering.clear();
  if (meter) clearInterval(meter);
  meter = null;
  if (overdue) clearTimeout(overdue);
  overdue = null;
  sayNext();
}

function sayNext() {
  if (!(active || reading) || saying) return;
  const line = lines.shift();
  if (!line) {
    say("spoke", String(said));
    return;
  }
  saying = true;
  const of = silences;
  if ("words" in line) {
    // The computer's own voice, where the server has none.
    if (typeof speechSynthesis === "undefined") {
      sentenceSaid(of);
      return;
    }
    const utterance = new SpeechSynthesisUtterance(line.words.replace(/\bMayka\b/g, "Myka"));
    utterance.lang = "en-US";
    utterance.onend = () => sentenceSaid(of);
    utterance.onerror = () => sentenceSaid(of);
    uttering.add(utterance);
    overdue = setTimeout(() => sentenceSaid(of), 5000 + line.words.length * 120);
    speechSynthesis.speak(utterance);
    return;
  }
  mouth ??= new AudioContext();
  const context = mouth;
  void context.resume().catch(() => undefined);
  // A copy: decoding takes the buffer away.
  const copy = line.sound.buffer.slice(
    line.sound.byteOffset,
    line.sound.byteOffset + line.sound.byteLength,
  ) as ArrayBuffer;
  context.decodeAudioData(copy).then(
    (sound) => {
      if (of !== silences) return;
      const source = context.createBufferSource();
      const ear = context.createAnalyser();
      ear.fftSize = 1024;
      source.buffer = sound;
      source.connect(ear);
      ear.connect(context.destination);
      source.onended = () => sentenceSaid(of);
      playing = source;
      // How loud her voice is, for the call's picture: as the phone tells it.
      const wave = new Float32Array(ear.fftSize);
      meter = setInterval(() => {
        ear.getFloatTimeDomainData(wave);
        let power = 0;
        for (const sample of wave) power += sample * sample;
        const decibels = 20 * Math.log10(Math.sqrt(power / wave.length) || 1e-6);
        say("level", Math.max(0, Math.min(1, (decibels + 45) / 35)).toFixed(2));
      }, 50);
      overdue = setTimeout(() => sentenceSaid(of), sound.duration * 1000 + OVERDUE_MS);
      source.start();
    },
    () => sentenceSaid(of),
  );
}

/** Says a sentence in the computer's own voice, after the ones waiting. */
export function webVoiceSpeak(text: string) {
  if (!(active || reading)) return;
  lines.push({ words: text });
  sayNext();
}

/** Plays a sentence the server's voice recorded, after the ones waiting. */
export function webVoicePlay(sound: Uint8Array) {
  if (!(active || reading)) return;
  lines.push({ sound });
  sayNext();
}

/** Stops her mid-word and drops what she had yet to say. */
export function webVoiceHush() {
  silence();
}

/** Gets ready to read a reply aloud outside a call: no microphone. */
export function webVoiceRead() {
  if (active) return;
  silence();
  said = 0;
  reading = true;
}

export function webVoiceReadStop() {
  if (!reading) return;
  reading = false;
  silence();
}
