import { useCallback, useEffect, useRef, useState } from "react";
import { onVoice, voiceAudio, voiceAvailable, voiceStart, voiceStop } from "../ipc";
import { serverText } from "../api/voice";
import { heardMyVoice } from "./level";

/** How long the server may take to make out a remark. */
const HEARING_MS = 8000;

export interface Dictation {
  /** This device can listen. */
  available: boolean;
  on: boolean;
  /** The words of the remark being said, as the phone hears them. */
  hearing: string;
  problem: string | null;
  start: () => void;
  stop: () => void;
}

/**
 * Saying a message instead of typing it: each remark lands in the composer
 * as text, for the user to read over and send. It listens with the call's
 * ears (useCall): the phone's words show at once, and the server's own
 * recognition, where it has one, gives the wording that is kept.
 */
export function useDictation(onText: (text: string) => void): Dictation {
  const [available, setAvailable] = useState(false);
  const [on, setOn] = useState(false);
  const [hearing, setHearing] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const onTextRef = useRef(onText);
  onTextRef.current = onText;
  const serverHearing = useRef(true);
  // What the server made of each finished remark, in order.
  const madeOut = useRef<Promise<string | null>[]>([]);
  // Remarks land one after the other, as they were said.
  const inTurn = useRef<Promise<void>>(Promise.resolve());
  const phoneWords = useRef("");

  useEffect(() => {
    void voiceAvailable()
      .then(setAvailable)
      .catch(() => setAvailable(false));
  }, []);

  const madeOutBy = useCallback(async (sound: Uint8Array) => {
    if (!serverHearing.current || !sound.length) return null;
    const heard = await serverText(sound, HEARING_MS);
    if (heard === "none") serverHearing.current = false;
    return typeof heard === "object" ? heard.text : null;
  }, []);

  const land = useCallback((made: Promise<string | null>, phones: string) => {
    inTurn.current = inTurn.current.then(async () => {
      const text = ((await made.catch(() => null)) || phones).trim();
      if (text) onTextRef.current(text);
    });
  }, []);

  useEffect(() => {
    if (!on) return;
    const stop = onVoice((event) => {
      switch (event.kind) {
        case "loud":
          heardMyVoice(Number(event.text));
          break;
        case "hearing":
          phoneWords.current = event.text;
          setHearing(event.text);
          break;
        case "closed":
          phoneWords.current = "";
          madeOut.current.push(voiceAudio(true).then(madeOutBy));
          break;
        case "heard":
          if (!phoneWords.current) setHearing("");
          land(madeOut.current.shift() ?? Promise.resolve(null), event.text);
          break;
        case "denied":
          setProblem(
            event.text === "speech"
              ? "Allow speech recognition for Commitarium in the phone's Settings."
              : "Allow the microphone for Commitarium in the phone's Settings.",
          );
          setOn(false);
          break;
        case "failed":
        case "ended":
          setOn(false);
          break;
      }
    });
    void voiceStart().catch(() => setOn(false));
    return () => {
      // What was being said when it stopped still lands.
      const phones = phoneWords.current;
      const open = voiceAudio(false).then(madeOutBy);
      // The list as it is now, at the stop, is the one meant.
      // eslint-disable-next-line react-hooks/exhaustive-deps
      for (const made of madeOut.current.splice(0)) land(made, "");
      land(open, phones);
      phoneWords.current = "";
      setHearing("");
      void open.finally(() => voiceStop()).catch(() => undefined);
      void stop.then((unlisten) => unlisten());
    };
  }, [on, land, madeOutBy]);

  const start = useCallback(() => {
    setProblem(null);
    serverHearing.current = true;
    setOn(true);
  }, []);
  const stop = useCallback(() => setOn(false), []);

  return { available, on, hearing, problem, start, stop };
}
