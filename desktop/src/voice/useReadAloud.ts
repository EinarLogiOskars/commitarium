import { useCallback, useEffect, useRef, useState } from "react";
import { onVoice, voiceAvailable, voicePlay, voiceRead, voiceReadStop, voiceSpeak } from "../ipc";
import { serverSpeech } from "../api/voice";
import { Reader } from "./speech";

export interface ReadAloud {
  /** This device has a voice. */
  available: boolean;
  /** The message being read, if any. */
  reading: string | null;
  read: (id: string, text: string) => void;
  stop: () => void;
}

/**
 * Reading one of Mayka's replies aloud, outside a call: her voice (the
 * server's, or the phone's where the server has none), sentence by sentence
 * as on a call, with no microphone.
 */
export function useReadAloud(): ReadAloud {
  const [available, setAvailable] = useState(false);
  const [reading, setReading] = useState<string | null>(null);
  // Each reading has a number; one that was stopped or replaced does nothing
  // more.
  const turn = useRef(0);
  const sentences = useRef(0);

  useEffect(() => {
    void voiceAvailable()
      .then(setAvailable)
      .catch(() => setAvailable(false));
  }, []);

  const stop = useCallback(() => {
    turn.current += 1;
    setReading(null);
    void voiceReadStop().catch(() => undefined);
  }, []);

  useEffect(() => {
    if (!reading) return;
    const mine = turn.current;
    const unlisten = onVoice((event) => {
      // Done once the phone has said every sentence handed to it.
      if (event.kind !== "spoke" || mine !== turn.current) return;
      if (Number(event.text) >= sentences.current) stop();
    });
    return () => void unlisten.then((off) => off());
  }, [reading, stop]);

  // Leaving the chat ends the reading.
  useEffect(() => () => void voiceReadStop().catch(() => undefined), []);

  const read = useCallback(
    (id: string, text: string) => {
      const lines = new Reader().next(text, true);
      if (!lines.length) return;
      turn.current += 1;
      const mine = turn.current;
      sentences.current = lines.length;
      setReading(id);
      void (async () => {
        await voiceRead();
        let serverVoice = true;
        // One sentence at a time: the server's voice records them in turn.
        for (const line of lines) {
          if (mine !== turn.current) return;
          const sound = serverVoice ? await serverSpeech(line) : ("none" as const);
          if (mine !== turn.current) return;
          if (sound === "none") serverVoice = false;
          await (sound instanceof Uint8Array ? voicePlay(sound) : voiceSpeak(line));
        }
      })().catch(() => {
        if (mine === turn.current) stop();
      });
    },
    [stop],
  );

  return { available, reading, read, stop };
}
