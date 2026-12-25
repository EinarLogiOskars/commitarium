import { useCallback, useEffect, useRef, useState } from "react";
import type { Conversation } from "../api/assistant";
import {
  onVoice,
  voiceAudio,
  voiceAvailable,
  voiceHush,
  voiceMute,
  voicePlay,
  voiceSpeak,
  voiceStart,
  voiceStop,
  voiceWordless,
} from "../ipc";
import { onPhone } from "../connection";
import { serverHearing as serverCanHear, serverSpeech, serverText } from "../api/voice";
import { heardHerVoice, heardMyVoice } from "./level";
import { Reader, calledFor, echoes, mostlyHers, speakable } from "./speech";

// A call with Mayka is her chat with speech at both ends. What the user says
// is sent as an ordinary message, marked spoken, and her reply is said aloud
// sentence by sentence as the chat shows it being written. The phone's
// speech (ipc voice*) only listens and speaks; everything about the call is
// here, so another voice or another device replaces that part alone.
//
// A computer's speech (webVoice.ts) tells when someone speaks and gives no
// words: there the server's recognition is the only one, its looks at the
// remark so far are what shows on screen, and they are what stops her when
// she is talked over.

// A call that stands by (MAYKA_EVERYWHERE_PLAN.md, E-D7) stays on for
// hours while the user works: after a short silence nothing said reaches
// her, until a remark calls her by name. She stays awake a short while
// after each reply, so a follow-up needs no name.

//
// Muted, the microphone hears nothing and she says nothing: what she would
// have said waits, and is said once the call is unmuted.

export type CallState =
  "off" | "starting" | "listening" | "thinking" | "speaking" | "standby" | "muted";

export interface Call {
  /** Whether this device can call her. */
  available: boolean;
  state: CallState;
  /** What the user is saying, as it is heard. */
  hearing: string;
  /** Why the call could not start or go on, in words for the user. */
  problem: string | null;
  start: () => void;
  end: () => void;
  /** Says a line of the app's own, such as what just landed, once nobody
   * has the word. */
  announce: (line: string) => void;
  /** Mutes the call, where it can be (a computer), or opens it again. */
  mute?: (muted: boolean) => void;
  /** Has her stand by now, on a call that can: she stops, and hears
   * nothing more until she is called by name. */
  standBy?: () => void;
}

/** How many words talked over her stop her; fewer is likely a noise. */
const INTERRUPTS = 2;
/** The same for a remark still being said, on the phone's own wording of
 * it: its first words are often wrong, and her own voice misheard must not
 * stop her. A shorter remark stops her once it is whole. */
const INTERRUPTS_UNFINISHED = 3;
/** How much of a whole remark, begun while she spoke, must be her own words
 * for it to be her voice heard back. */
const HERS_WHOLE = 0.6;
/** How long after she stops her voice can still come back as heard. */
const ECHO_MS = 1500;
/** How many of her last sentences what is heard is held against. */
const REMEMBERED = 12;

/** How long the server may take to make out a finished remark, and one
 * still being said. */
const HEARING_MS = 8000;
const LOOK_MS = 5000;
/** How often a remark still being said is looked at by the server, and how
 * many words it needs first. */
const LOOK_EVERY_MS = 2500;
const LOOK_FROM_WORDS = 4;
/** On a computer the server's looks are the only words there are to show:
 * a remark is looked at once this much of it is said, and as often as this
 * where the server's graphics card makes each look quick. */
const LOOK_AFTER_MS = 700;
const LOOK_EVERY_QUICK_MS = 900;
const LOOK_TICK_MS = 300;
// How long she may be silent in a turn before a word fills the wait, and the
// words, taken in turn.
const QUIET_MS = 6000;
const ONE_MOMENT = ["One moment.", "Let me think.", "Give me a second."];

/** How long she stays awake after the last thing said, by her or to her,
 * on a call that stands by. */
const AWAKE_MS = 30_000;
/** How long after a remark is sent its turn may still be about to start. */
const SENT_MS = 10_000;
/** How many sentences held back while muted are still said after it; a
 * longer answer is left to the chat. */
const SAID_AFTER_MUTE = 6;
/** How long a turn the user asked for keeps her awake; one that started on
 * its own does not, or a room would talk to her all through it. */
const TURN_MS = 5 * 60_000;

/** How many of the app's own lines are said in a row; the rest are counted. */
const ANNOUNCED_AT_ONCE = 3;

const count = (text: string) => text.trim().split(/\s+/).filter(Boolean).length;

/** What she says as a call connects, so the user hears the line is open. */
const OPENING = "Hey, what's up?";

const DENIED =
  "Commitarium may not use the microphone or speech recognition. Allow both in the iPhone's Settings, under Commitarium, to call Mayka.";
const DENIED_HERE =
  "Commitarium may not use the microphone. Allow it in this computer's privacy settings, under Microphone, to call Mayka.";
const NO_EARS =
  "A call from a computer needs the server's own voice. Turn it on in Settings, under Server and Voice, then call again.";

let canCall: boolean | null = null;

export function useCall(
  /** The chat on screen; a call belongs to the chat it started in. */
  chat: string,
  conversation: Conversation | null,
  /** Sends what the user said to this chat. */
  send: (text: string) => Promise<void>,
  /** Approves the cards the user said yes to aloud, as a tap would. */
  approve: (cards: string[]) => Promise<void>,
  /** The call stands by between remarks, and wakes at her name. */
  standsBy = false,
): Call {
  const [available, setAvailable] = useState(canCall ?? false);
  const [on, setOn] = useState(false);
  const [listening, setListening] = useState(false);
  const [speaking, setSpeaking] = useState(false);
  const [hearing, setHearing] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const reader = useRef(new Reader());
  const speakingNow = useRef(false);
  // What she said last and when she stopped, to know her own voice when the
  // microphone hears it.
  const said = useRef<string[]>([]);
  const spokeAt = useRef(0);
  // Standing by: when something was last said, and whether she was awake as
  // each remark began, in order.
  const stirred = useRef(0);
  const working = useRef(false);
  working.current = conversation?.status === "running";
  const awake = useCallback(
    () =>
      !standsBy ||
      speakingNow.current ||
      (working.current && Date.now() - stirred.current < TURN_MS) ||
      Date.now() - Math.max(stirred.current, spokeAt.current) < AWAKE_MS,
    [standsBy],
  );
  const awakeAtOpen = useRef<boolean | null>(null);
  const heardAwake = useRef<{ awake: boolean; at: number; cut: boolean }[]>([]);
  // The remark that was being said as the call was muted: cut off, it is
  // not sent. One finished before the mute still is.
  const cutOff = useRef(-1);
  // When a remark last reached her. One that began soon after is hers too,
  // though the one before it was still being made out as it began.
  const reached = useRef(0);
  // Remarks over but not yet made out and sent.
  const unsettled = useRef(0);
  const openedAt = useRef(0);
  const [asleep, setAsleep] = useState(false);
  const [muted, setMuted] = useState(false);
  // The last reply of hers the call has dealt with, so each is said once.
  const lastReply = useRef<string | null>(null);
  // The turn the user talked over: the rest of it goes unsaid.
  const talkedOver = useRef<string | null>(null);
  const turn = useRef<string | null>(null);
  // The reply as last looked at, to tell when she has stopped writing.
  const snapshot = useRef("");
  // How many of the lines she says while working have been said.
  const narrated = useRef(0);
  const quietSaid = useRef(0);
  // The turn she has been quiet in, when it was first seen, and whether the
  // wait has been filled with a word.
  const quiet = useRef<{ turn: string | null; since: number; filled: boolean } | null>(null);
  // The failed turn the call has already spoken of.
  const failed = useRef<string | null>(null);
  // She was asked to hang up: the call ends once her goodbye is said.
  const closing = useRef(false);
  const approveRef = useRef(approve);
  approveRef.current = approve;
  const sendRef = useRef(send);
  sendRef.current = send;
  // The server's own recognition hears better than the phone's: each remark
  // is made out there from its sound, and the phone's words only show while
  // it is being said (and stand in when the server has no recognition).
  const serverHearing = useRef(true);
  // What the server made of each finished remark, in order.
  const madeOut = useRef<Promise<string | null>[]>([]);
  // Remarks are dealt with one after the other, as they were said.
  const inTurn = useRef<Promise<void>>(Promise.resolve());
  // The remark being said: its number, the phone's words for it, and the
  // server's better wording of its first words.
  const remark = useRef(0);
  const phoneWords = useRef("");
  const better = useRef({ text: "", words: 0 });
  const calls = useRef(0);
  // The server's wording of the remark, begun at a lull in it.
  const early = useRef<Promise<string | null> | null>(null);
  // A remark is being said: on a computer, the only sign of it.
  const open = useRef(false);
  // The server makes a remark out quickly, on its graphics card.
  const quick = useRef(false);
  const makeOut = useCallback(async (sound: Uint8Array) => {
    if (!serverHearing.current || !sound.length) return null;
    const heard = await serverText(sound, HEARING_MS);
    if (heard === "none") serverHearing.current = false;
    return typeof heard === "object" ? heard.text : null;
  }, []);
  // Whether the remark being said began while she spoke or just after, and
  // the same for each finished remark, in order: her own voice heard back.
  const duringHers = useRef<"speaking" | "after" | null>(null);
  const heardDuringHers = useRef<("speaking" | "after" | null)[]>([]);
  const shown = () =>
    better.current.text
      ? [better.current.text, ...phoneWords.current.trim().split(/\s+/).slice(better.current.words)]
          .join(" ")
          .trim()
      : phoneWords.current;

  useEffect(() => {
    if (canCall !== null) return;
    void voiceAvailable()
      .then((can) => {
        canCall = can;
        setAvailable(can);
      })
      .catch(() => undefined);
  }, []);

  // Sentences are recorded by the server's voice all at once and handed to
  // the phone in order; a server without a voice leaves them to the phone's.
  const handOver = useRef<Promise<void>>(Promise.resolve());
  const hushes = useRef(0);
  const serverVoice = useRef(true);
  // The server's voice records one sentence at a time, so they are asked for
  // one after the other: asked for together, the later ones would wait
  // behind the earlier, run out of patience and fall to the phone's voice.
  const recording = useRef<Promise<unknown>>(Promise.resolve());
  // Sentences on their way to the phone: she is not done while any is.
  const coming = useRef(0);
  const mutedNow = useRef(false);
  const heldBack = useRef<string[]>([]);
  const say = useCallback((sentences: string[]) => {
    if (!sentences.length) return;
    // What the user said stays shown until she answers it.
    if (!open.current) setHearing("");
    if (mutedNow.current) {
      heldBack.current.push(...sentences);
      return;
    }
    speakingNow.current = true;
    setSpeaking(true);
    said.current = [...said.current, ...sentences].slice(-REMEMBERED);
    for (const sentence of sentences) {
      const hushed = hushes.current;
      const sound = recording.current.then(() => {
        if (hushed !== hushes.current) return "failed" as const;
        return serverVoice.current ? serverSpeech(sentence) : ("none" as const);
      });
      recording.current = sound;
      coming.current += 1;
      handOver.current = handOver.current.then(async () => {
        const recorded = await sound;
        if (hushed !== hushes.current) return;
        if (recorded === "none") serverVoice.current = false;
        await (recorded instanceof Uint8Array ? voicePlay(recorded) : voiceSpeak(sentence)).catch(
          () => undefined,
        );
        // Counted as coming until the phone has it: the sentence before it
        // ending in that moment must not pass for the end of what she says.
        if (hushed === hushes.current) coming.current -= 1;
      });
    }
  }, []);
  const hush = useCallback(() => {
    hushes.current += 1;
    coming.current = 0;
    void voiceHush();
  }, []);

  const over = useCallback(() => {
    setOn(false);
    setListening(false);
    setSpeaking(false);
    setHearing("");
    speakingNow.current = false;
    closing.current = false;
    calls.current += 1;
    open.current = false;
    madeOut.current = [];
    early.current = null;
    heardDuringHers.current = [];
    duringHers.current = null;
    heardAwake.current = [];
    mutedNow.current = false;
    cutOff.current = -1;
    setMuted(false);
    heldBack.current = [];
    unsettled.current = 0;
    awakeAtOpen.current = null;
    reached.current = 0;
    setAsleep(false);
    phoneWords.current = "";
    better.current = { text: "", words: 0 };
    // Sentences still on their way belong to the call that ended.
    hushes.current += 1;
    coming.current = 0;
    reader.current.reset();
  }, []);

  useEffect(() => {
    if (!on) return;
    const stop = onVoice((event) => {
      if (event.kind === "level") {
        heardHerVoice(Number(event.text));
        return;
      }
      if (event.kind === "loud") {
        heardMyVoice(Number(event.text));
        return;
      }
      // Her own voice, heard back: judged by when the words came, since a
      // remark is only whole a good while after its last word.
      const nearHer = speakingNow.current || Date.now() - spokeAt.current < ECHO_MS;
      if (event.kind === "hearing") {
        // More words: what the server began on at a lull is not the whole.
        early.current = null;
        if (nearHer) duringHers.current = speakingNow.current ? "speaking" : "after";
        if (nearHer && echoes(event.text, said.current, speakingNow.current)) return;
      }
      switch (event.kind) {
        case "started":
          setListening(true);
          stirred.current = Date.now();
          // The line is open: said at once, with no turn of hers behind it.
          say([OPENING]);
          break;
        case "hearing": {
          // Still talking: the call stays, and what the server began on at
          // a lull is no longer the whole remark.
          early.current = null;
          // Still talking, so the call stays. A computer's "hearing" has no
          // words to tell her goodbye by: near her voice it may be just that.
          if (!(voiceWordless() && nearHer)) closing.current = false;
          open.current = true;
          // A remark is for her if she was awake as it began.
          if (awakeAtOpen.current === null) {
            awakeAtOpen.current = awake();
            openedAt.current = Date.now();
          }
          phoneWords.current = event.text;
          // Over her voice, words count as the user's only once they are
          // enough and not mostly hers: until then they neither show nor
          // stop her. A remark begun near her voice stays hidden the same
          // way after she stops, while it is mostly hers.
          const overHer = speakingNow.current;
          const enough = event.text.trim().split(/\s+/).length >= INTERRUPTS_UNFINISHED;
          const theirs =
            !(overHer || duringHers.current) ||
            ((enough || !overHer) && !mostlyHers(event.text, said.current));
          if (awakeAtOpen.current && theirs) setHearing(shown());
          if (overHer && theirs) {
            speakingNow.current = false;
            setSpeaking(false);
            talkedOver.current = turn.current;
            hush();
          }
          break;
        }
        case "resumed":
          early.current = null;
          break;
        case "lull":
          // A short silence that may be the end: the server starts on the
          // remark's sound now. If nothing more is said, its wording is
          // ready that much sooner when the remark closes.
          if (serverHearing.current) {
            early.current = voiceAudio(false)
              .then(makeOut)
              .catch(() => null);
          }
          break;
        case "closed": {
          // The remark is over: the server's wording is what was begun at
          // the lull, or begun now, while the phone settles on its own.
          const cut = cutOff.current === remark.current;
          remark.current += 1;
          unsettled.current += 1;
          open.current = false;
          phoneWords.current = "";
          better.current = { text: "", words: 0 };
          heardDuringHers.current.push(duringHers.current);
          duringHers.current = null;
          heardAwake.current.push({
            awake: awakeAtOpen.current ?? awake(),
            at: openedAt.current,
            cut,
          });
          awakeAtOpen.current = null;
          const whole = voiceAudio(true);
          madeOut.current.push(early.current ?? whole.then(makeOut).catch(() => null));
          early.current = null;
          break;
        }
        case "heard": {
          const made = madeOut.current.shift() ?? Promise.resolve(null);
          const hers = heardDuringHers.current.shift() ?? null;
          const began = heardAwake.current.shift() ?? { awake: true, at: 0, cut: false };
          const call = calls.current;
          inTurn.current = inTurn.current.then(async () => {
            // The server's wording, or the phone's when it has none.
            const wording = await made;
            let text = wording || event.text;
            if (call !== calls.current) return;
            if (!phoneWords.current) setHearing("");
            if (began.cut) return;
            const wasAwake =
              began.awake || (reached.current > 0 && began.at - reached.current < AWAKE_MS);
            if (wording === null && voiceWordless()) {
              // A computer has no words of its own to fall back on.
              if (!serverHearing.current) {
                setProblem(NO_EARS);
                void voiceStop();
                over();
              } else if (!speakingNow.current && wasAwake) {
                say(["I did not catch that. Say it again?"]);
              }
              return;
            }
            if (!wasAwake) {
              // Standing by: only a remark that calls her is hers, and the
              // rest of it is what is asked. Anything else is dropped here.
              const asked = calledFor(text);
              if (asked === null) return;
              stirred.current = Date.now();
              reached.current = Date.now();
              unsaidNext.current = false;
              setAsleep(false);
              if (!asked) {
                say(["Yes?"]);
                return;
              }
              text = asked;
            }
            if (!text || (hers && echoes(text, said.current, hers === "speaking"))) return;
            // Begun while she spoke and mostly her words: her voice, misheard.
            if (hers === "speaking" && mostlyHers(text, said.current, HERS_WHOLE)) return;
            reached.current = Date.now();
            if (speakingNow.current) {
              // A single word over her voice counts once it is a whole remark.
              speakingNow.current = false;
              setSpeaking(false);
              talkedOver.current = turn.current;
              hush();
            }
            stirred.current = Date.now();
            // What reached her, in the server's wording, while she works on
            // it: on a computer often the first the user sees of it.
            if (!open.current) setHearing(text);
            await sendRef.current(text).catch(() => {
              say(["That did not reach me. Say it again?"]);
            });
          });
          inTurn.current = inTurn.current.finally(() => {
            if (call === calls.current) unsettled.current = Math.max(0, unsettled.current - 1);
          });
          break;
        }
        case "spoke":
          // A pause while the next sentence is recorded is not the end.
          if (coming.current > 0) break;
          spokeAt.current = Date.now();
          speakingNow.current = false;
          setSpeaking(false);
          if (closing.current) {
            void voiceStop();
            over();
          }
          break;
        case "denied":
          setProblem(onPhone() ? DENIED : DENIED_HERE);
          over();
          break;
        case "failed":
          setProblem(event.text || "The call stopped.");
          over();
          break;
        case "ended":
          over();
          break;
      }
    });
    // Only once the call can hear the phone's speech is it started: a quick
    // answer (the microphone already refused, say) would otherwise be lost.
    // A call ended before that never starts.
    let wanted = true;
    void stop
      // A computer has no recognition of its own: without the server's the
      // call would hear nothing, so it does not start.
      .then(async (): Promise<boolean> => {
        if (!wanted || !voiceWordless()) return true;
        const ears = await serverCanHear();
        quick.current = Boolean(ears?.card);
        return Boolean(ears);
      })
      .then((ears) => {
        if (!wanted) return;
        if (!ears) {
          setProblem(NO_EARS);
          over();
          return;
        }
        return voiceStart();
      })
      .catch((error) => {
        setProblem(String(error));
        over();
      });
    return () => {
      wanted = false;
      void stop.then((unlisten) => unlisten());
    };
  }, [on, over, say, hush, makeOut, awake]);

  // While the user speaks, the server looks at the remark so far now and
  // then, and its wording replaces the phone's on screen.
  useEffect(() => {
    if (!on) return;
    let looking = false;
    let looked = 0;
    let lookedIn = -1;
    let slow = 0;
    const timer = setInterval(() => {
      const at = Date.now();
      // Quick looks only where the server's card makes them cheap, and not
      // while she speaks: a finished remark waits behind a look still being
      // made out, and a short clip of her own voice heard back is the one
      // most easily taken for the user's.
      const wordless = voiceWordless();
      const fast = wordless && quick.current && !speakingNow.current;
      if (!fast) {
        if (at - slow < LOOK_EVERY_MS) return;
        slow = at;
      }
      if (looking || !serverHearing.current) return;
      // Standing by, a remark is made out once, when it is whole.
      if (awakeAtOpen.current === false) return;
      const words = count(phoneWords.current);
      if (wordless ? !open.current : words < LOOK_FROM_WORDS || words === better.current.words)
        return;
      if (fast) {
        if (at - openedAt.current < LOOK_AFTER_MS) return;
        // A new remark is not held back by the looks at the one before.
        if (lookedIn !== remark.current) looked = 0;
        lookedIn = remark.current;
        if (at - looked < LOOK_EVERY_QUICK_MS) return;
        looked = at;
      }
      const of = remark.current;
      const call = calls.current;
      looking = true;
      void voiceAudio(false)
        .then((sound) => (sound.length ? serverText(sound, LOOK_MS, true) : "failed"))
        .then((heard) => {
          if (heard === "none") serverHearing.current = false;
          if (typeof heard !== "object" || !heard.text) return;
          if (of !== remark.current || call !== calls.current) return;
          if (wordless) {
            // Her own voice, heard back, neither shows nor stops her.
            const nearHer = speakingNow.current || Date.now() - spokeAt.current < ECHO_MS;
            if (nearHer && echoes(heard.text, said.current, speakingNow.current)) return;
            if (speakingNow.current && count(heard.text) >= INTERRUPTS) {
              speakingNow.current = false;
              setSpeaking(false);
              talkedOver.current = turn.current;
              hush();
            }
          }
          // The server's wording of her own voice is not shown as the user's.
          if (
            speakingNow.current &&
            (echoes(heard.text, said.current, true) || mostlyHers(heard.text, said.current))
          )
            return;
          better.current = { text: heard.text, words };
          setHearing(shown());
        })
        .catch(() => undefined)
        .finally(() => {
          looking = false;
        });
    }, LOOK_TICK_MS);
    return () => clearInterval(timer);
  }, [on, hush]);

  // Her reply, said as it is written and once more when it is whole.
  useEffect(() => {
    if (!on || !conversation) return;
    const replies = conversation.messages.filter((message) => message.role === "assistant");
    const last = replies[replies.length - 1]?.id ?? null;
    if (conversation.status === "running") {
      turn.current = conversation.turn_started_at ?? null;
      if (unsaidNext.current) {
        unsaidNext.current = false;
        talkedOver.current = turn.current;
      }
      if (talkedOver.current && talkedOver.current === turn.current) return;
      // What she says while she works, each line once.
      const lines = conversation.activity?.said ?? [];
      if (lines.length < narrated.current) narrated.current = 0;
      say(lines.slice(narrated.current));
      narrated.current = lines.length;
      const reply = conversation.activity?.reply ?? "";
      // Unchanged since the last look: she has turned to work, and her last
      // sentence is whole.
      say(
        reply === snapshot.current ? reader.current.settled() : reader.current.next(reply, false),
      );
      snapshot.current = reply;
      // Thinking is silence on a call: a word once, so a long wait is not
      // taken for a dropped line.
      if (quiet.current?.turn !== turn.current) {
        quiet.current = { turn: turn.current, since: Date.now(), filled: false };
      }
      if (lines.length > 0 || reply !== "") quiet.current.filled = true;
      // Only where the user spoke and waits for her: not for a turn an event
      // or a typed message began, and not into a muted call.
      const asked = conversation.messages[conversation.messages.length - 1];
      const waitedFor = asked?.role === "user" && asked.spoken === true && !mutedNow.current;
      if (!quiet.current.filled && Date.now() - quiet.current.since >= QUIET_MS) {
        quiet.current.filled = true;
        if (waitedFor) say([ONE_MOMENT[quietSaid.current++ % ONE_MOMENT.length]]);
      }
      return;
    }
    quiet.current = null;
    snapshot.current = "";
    narrated.current = 0;
    const failure = conversation.failure?.message_id ?? null;
    if (failure && failure !== failed.current) {
      failed.current = failure;
      say([
        "Something went wrong on my side, and I could not answer. The chat shows what happened.",
      ]);
    }
    if (last && last !== lastReply.current) {
      lastReply.current = last;
      const unsaid = talkedOver.current !== null && talkedOver.current === turn.current;
      if (!unsaid) say(reader.current.next(replies[replies.length - 1].text, true));
      const yes = replies[replies.length - 1].approve ?? [];
      if (yes.length) {
        void approveRef.current(yes).catch(() => {
          say(["I could not apply that. It is still waiting on the screen."]);
        });
      }
      if (replies[replies.length - 1].hang_up && !unsaid) {
        // With nothing left to say the call ends here; otherwise after it.
        if (speakingNow.current) closing.current = true;
        else {
          void voiceStop();
          over();
        }
      }
    }
    reader.current.reset();
    // Her turn is over, with or without a word said: so is what it answered.
    if (turn.current !== null && !open.current) setHearing("");
    turn.current = null;
  }, [on, conversation, say, over]);

  const start = useCallback(() => {
    if (on) return;
    setProblem(null);
    serverVoice.current = true;
    serverHearing.current = true;
    // What she said before the call stays unsaid.
    const replies = conversation?.messages.filter((message) => message.role === "assistant") ?? [];
    lastReply.current = replies[replies.length - 1]?.id ?? null;
    talkedOver.current = null;
    reader.current.reset();
    failed.current = conversation?.failure?.message_id ?? null;
    setOn(true);
  }, [on, conversation]);

  const end = useCallback(() => {
    void voiceStop();
    over();
  }, [over]);

  // A call belongs to its chat: leaving the chat, or showing another in its
  // place, ends it rather than carrying it into a conversation it was not
  // part of.
  const endRef = useRef(end);
  endRef.current = end;
  const onRef = useRef(on);
  onRef.current = on;
  useEffect(
    () => () => {
      if (onRef.current) endRef.current();
    },
    [chat],
  );

  // The app's own lines wait their turn: never over the user, nor over her.
  const waiting = useRef<string[]>([]);
  const listeningNow = useRef(listening);
  listeningNow.current = listening;
  const announce = useCallback((line: string) => {
    if (onRef.current) waiting.current.push(line);
  }, []);
  useEffect(() => {
    if (!on) return;
    const timer = setInterval(() => {
      if (!waiting.current.length) return;
      // A remark still being made out may be hers, and would cut the line
      // off: it waits for that too, and for the call's greeting.
      if (mutedNow.current) return;
      if (!listeningNow.current || open.current || unsettled.current > 0) return;
      if (speakingNow.current || working.current) return;
      // One at a time, so talking over one loses only that one.
      const more = waiting.current.length - ANNOUNCED_AT_ONCE;
      if (more > 0) {
        waiting.current = [
          ...waiting.current.slice(0, ANNOUNCED_AT_ONCE - 1),
          `And ${more + 1} more things landed. The inbox has them.`,
        ];
      }
      const line = speakable(waiting.current.shift() ?? "");
      if (line) say([line]);
    }, 500);
    return () => {
      clearInterval(timer);
      waiting.current = [];
    };
  }, [on, say]);

  // Sent to stand by just after a remark went to her: its answer, on a turn
  // that had yet to start, is left unsaid.
  const unsaidNext = useRef(false);
  // Standing by at the user's word, not after a silence: as if nothing had
  // been said for a long while. What she was saying stops, and a remark
  // being said is not hers.
  const standBy = useCallback(() => {
    if (!onRef.current || mutedNow.current) return;
    // A remark just sent, whose turn has yet to start, goes unsaid too.
    unsaidNext.current = !turn.current && Date.now() - reached.current < SENT_MS;
    stirred.current = 0;
    spokeAt.current = 0;
    reached.current = 0;
    // The remark being said is not hers, nor are those still being made out.
    if (open.current) {
      cutOff.current = remark.current;
      awakeAtOpen.current = false;
    }
    for (const waiting of heardAwake.current) waiting.cut = true;
    // The answer she is on stays in the chat, unsaid.
    if (turn.current) talkedOver.current = turn.current;
    speakingNow.current = false;
    setSpeaking(false);
    hush();
    setAsleep(true);
  }, [hush]);

  const mute = useCallback(
    (next: boolean) => {
      // Not before the microphone is there to mute.
      if (!onRef.current || !listeningNow.current || mutedNow.current === next) return;
      mutedNow.current = next;
      setMuted(next);
      voiceMute(next);
      if (next) {
        if (open.current) cutOff.current = remark.current;
        // Muted over her goodbye, the call ends as it was about to.
        if (closing.current) {
          void voiceStop();
          over();
          return;
        }
        // She stops where she is; what she says next waits.
        if (speakingNow.current) {
          speakingNow.current = false;
          setSpeaking(false);
          hush();
        }
        return;
      }
      // Back: she is awake, and says what she held back.
      stirred.current = Date.now();
      const held = heldBack.current.splice(0);
      say(
        held.length > SAID_AFTER_MUTE
          ? ["I answered while you were muted. It is in the chat."]
          : held,
      );
    },
    [say, hush, over],
  );

  // Whether she stands by now, looked at as time passes.
  useEffect(() => {
    if (!on || !standsBy) return;
    // A remark of the user's that is hers keeps the picture awake too.
    const timer = setInterval(() => setAsleep(!awake() && !awakeAtOpen.current), 500);
    return () => clearInterval(timer);
  }, [on, standsBy, awake]);

  const state: CallState = !on
    ? "off"
    : !listening
      ? "starting"
      : muted
        ? "muted"
        : speaking
          ? "speaking"
          : // Sent to stand by while she works, she is standing by.
            asleep
            ? "standby"
            : conversation?.status === "running"
              ? "thinking"
              : "listening";
  return {
    available,
    state,
    hearing,
    problem,
    start,
    end,
    announce,
    mute: voiceWordless() ? mute : undefined,
    standBy: standsBy ? standBy : undefined,
  };
}
