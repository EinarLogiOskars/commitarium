import { useCallback, useEffect, useRef, useState } from "react";
import type { Conversation } from "../api/assistant";
import { onVoice, voiceAvailable, voiceHush, voicePlay, voiceSpeak, voiceStart, voiceStop } from "../ipc";
import { serverSpeech } from "../api/voice";
import { Reader, echoes } from "./speech";

// A call with Mayka is her chat with speech at both ends. What the user says
// is sent as an ordinary message, marked spoken, and her reply is said aloud
// sentence by sentence as the chat shows it being written. The phone's
// speech (ipc voice*) only listens and speaks; everything about the call is
// here, so another voice or another device replaces that part alone.

export type CallState = "off" | "starting" | "listening" | "thinking" | "speaking";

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
}

/** How many words talked over her stop her; fewer is likely a noise. */
const INTERRUPTS = 2;
/** How long after she stops her voice can still come back as heard. */
const ECHO_MS = 2500;
/** How many of her last sentences what is heard is held against. */
const REMEMBERED = 12;

/** What she says as a call connects, so the user hears the line is open. */
const OPENING = "Hi, I'm here.";

const DENIED =
  "Commitarium may not use the microphone or speech recognition. Allow both in the iPhone's Settings, under Commitarium, to call Mayka.";

let canCall: boolean | null = null;

export function useCall(
  /** The chat on screen; a call belongs to the chat it started in. */
  chat: string,
  conversation: Conversation | null,
  /** Sends what the user said to this chat. */
  send: (text: string) => Promise<void>,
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
  // The last reply of hers the call has dealt with, so each is said once.
  const lastReply = useRef<string | null>(null);
  // The turn the user talked over: the rest of it goes unsaid.
  const talkedOver = useRef<string | null>(null);
  const turn = useRef<string | null>(null);
  const sendRef = useRef(send);
  sendRef.current = send;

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
  // Sentences on their way to the phone: she is not done while any is.
  const coming = useRef(0);
  const say = useCallback((sentences: string[]) => {
    if (!sentences.length) return;
    speakingNow.current = true;
    setSpeaking(true);
    said.current = [...said.current, ...sentences].slice(-REMEMBERED);
    for (const sentence of sentences) {
      const sound = serverVoice.current ? serverSpeech(sentence) : Promise.resolve(null);
      const hushed = hushes.current;
      coming.current += 1;
      handOver.current = handOver.current.then(async () => {
        const recorded = await sound;
        if (hushed !== hushes.current) return;
        coming.current -= 1;
        if (!recorded) serverVoice.current = false;
        await (recorded ? voicePlay(recorded) : voiceSpeak(sentence)).catch(() => undefined);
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
    reader.current.reset();
  }, []);

  useEffect(() => {
    if (!on) return;
    const stop = onVoice((event) => {
      const herOwn =
        (event.kind === "hearing" || event.kind === "heard") &&
        (speakingNow.current || Date.now() - spokeAt.current < ECHO_MS) &&
        echoes(event.text, said.current);
      if (herOwn) return;
      switch (event.kind) {
        case "started":
          setListening(true);
          // The line is open: said at once, with no turn of hers behind it.
          say([OPENING]);
          break;
        case "hearing":
          setHearing(event.text);
          if (speakingNow.current && event.text.trim().split(/\s+/).length >= INTERRUPTS) {
            speakingNow.current = false;
            setSpeaking(false);
            talkedOver.current = turn.current;
            hush();
          }
          break;
        case "heard":
          setHearing("");
          if (speakingNow.current) {
            // A single word over her voice counts once it is a whole remark.
            speakingNow.current = false;
            setSpeaking(false);
            talkedOver.current = turn.current;
            hush();
          }
          void sendRef.current(event.text).catch(() => {
            say(["That did not reach me. Say it again?"]);
          });
          break;
        case "spoke":
          // A pause while the next sentence is recorded is not the end.
          if (coming.current > 0) break;
          spokeAt.current = Date.now();
          speakingNow.current = false;
          setSpeaking(false);
          break;
        case "denied":
          setProblem(DENIED);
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
    return () => {
      void stop.then((unlisten) => unlisten());
    };
  }, [on, over, say, hush]);

  // Her reply, said as it is written and once more when it is whole.
  useEffect(() => {
    if (!on || !conversation) return;
    const replies = conversation.messages.filter((message) => message.role === "assistant");
    const last = replies[replies.length - 1]?.id ?? null;
    if (conversation.status === "running") {
      turn.current = conversation.turn_started_at ?? null;
      if (talkedOver.current && talkedOver.current === turn.current) return;
      say(reader.current.next(conversation.activity?.reply ?? "", false));
      return;
    }
    if (last && last !== lastReply.current) {
      lastReply.current = last;
      const unsaid = talkedOver.current !== null && talkedOver.current === turn.current;
      if (!unsaid) say(reader.current.next(replies[replies.length - 1].text, true));
    }
    reader.current.reset();
    turn.current = null;
  }, [on, conversation, say]);

  const start = useCallback(() => {
    if (on) return;
    setProblem(null);
    serverVoice.current = true;
    // What she said before the call stays unsaid.
    const replies = conversation?.messages.filter((message) => message.role === "assistant") ?? [];
    lastReply.current = replies[replies.length - 1]?.id ?? null;
    talkedOver.current = null;
    reader.current.reset();
    setOn(true);
    void voiceStart().catch((error) => {
      setProblem(String(error));
      over();
    });
  }, [on, conversation, over]);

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

  const state: CallState = !on
    ? "off"
    : !listening
      ? "starting"
      : speaking
        ? "speaking"
        : conversation?.status === "running"
          ? "thinking"
          : "listening";
  return { available, state, hearing, problem, start, end };
}
