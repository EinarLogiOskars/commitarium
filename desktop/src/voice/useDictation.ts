import { useCallback, useEffect, useRef, useState } from "react";
import { onVoice, voiceAudio, voiceAvailable, voiceStart, voiceStop, voiceWordless } from "../ipc";
import { onPhone } from "../connection";
import { serverHearing as serverCanHear, serverText } from "../api/voice";
import { heardMyVoice } from "./level";

/** How long the server may take to make out a remark. */
const HEARING_MS = 8000;

export interface Dictation {
  /** This device can listen. */
  available: boolean;
  on: boolean;
  /** Words already said are still on their way into the message. */
  landing: boolean;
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
 *
 * `takenOver` says a call has just begun on the same microphone: the
 * dictation then ends without switching it off under the call.
 */
export function useDictation(
  onText: (text: string) => void,
  takenOver: () => boolean = () => false,
): Dictation {
  const [available, setAvailable] = useState(false);
  const [on, setOn] = useState(false);
  const [landing, setLanding] = useState(0);
  const [hearing, setHearing] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const onTextRef = useRef(onText);
  onTextRef.current = onText;
  const takenOverRef = useRef(takenOver);
  takenOverRef.current = takenOver;
  const serverHearing = useRef(true);
  // Each finished remark, in order: what the server makes of it, and the
  // phone's words for it should the server make nothing.
  const madeOut = useRef<{ made: Promise<string | null>; phones: string }[]>([]);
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
    setLanding((count) => count + 1);
    inTurn.current = inTurn.current.then(async () => {
      const text = ((await made.catch(() => null)) || phones).trim();
      if (text) onTextRef.current(text);
      setLanding((count) => count - 1);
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
          madeOut.current.push({
            made: voiceAudio(true).then(madeOutBy),
            phones: phoneWords.current,
          });
          phoneWords.current = "";
          break;
        case "heard": {
          if (!phoneWords.current) setHearing("");
          const remark = madeOut.current.shift();
          land(remark?.made ?? Promise.resolve(null), event.text || remark?.phones || "");
          break;
        }
        case "denied":
          setProblem(
            event.text === "speech"
              ? "Allow speech recognition for Commitarium in the phone's Settings."
              : onPhone()
                ? "Allow the microphone for Commitarium in the phone's Settings."
                : "Allow the microphone for Commitarium in this computer's privacy settings.",
          );
          setOn(false);
          break;
        case "failed":
        case "ended":
          setOn(false);
          break;
      }
    });
    // Stopped before it could listen, it never starts.
    let wanted = true;
    void stop
      // A computer leaves the words to the server's recognition: without
      // it nothing said would ever land.
      .then(async (): Promise<boolean> =>
        wanted && voiceWordless() ? Boolean(await serverCanHear()) : true,
      )
      .then((ears) => {
        if (!wanted) return;
        if (ears) return voiceStart();
        setProblem(
          "Saying a message on a computer needs the server's own voice. Turn it on in Settings, under Server and Voice.",
        );
        setOn(false);
      })
      .catch(() => setOn(false));
    return () => {
      wanted = false;
      // What was being said when it stopped still lands. Its sound is taken
      // and the microphone switched off at once, in that order, so nothing
      // that starts next (a call, another message) is stopped by this one;
      // making the words out may take a while longer.
      const phones = phoneWords.current;
      const takenOver = takenOverRef.current();
      const sound = takenOver ? null : voiceAudio(false);
      if (!takenOver) void voiceStop();
      // The list as it is now, at the stop, is the one meant.
      // eslint-disable-next-line react-hooks/exhaustive-deps
      for (const remark of madeOut.current.splice(0)) land(remark.made, remark.phones);
      // A call that took the microphone over hears the open remark out
      // itself: landed here too, it would be both typed and said.
      if (sound) land(sound.then(madeOutBy), phones);
      phoneWords.current = "";
      setHearing("");
      void stop.then((unlisten) => unlisten());
    };
  }, [on, land, madeOutBy]);

  const start = useCallback(() => {
    setProblem(null);
    serverHearing.current = true;
    setOn(true);
  }, []);
  const stop = useCallback(() => setOn(false), []);

  return { available, on, landing: landing > 0, hearing, problem, start, stop };
}
