import { useEffect, useRef, useState } from "react";
import { emitTo, listen } from "@tauri-apps/api/event";
import { CallPicture } from "./CallPicture";
import { EMPTY_MAP, type CallMap } from "./callMap";
import { AWAKE, SAYS } from "./CallBar";
import { FAILED, LEVELS, MAP, PRESSED, SHOWN, type CallLevels, type CallShown } from "./ownWindow";
import { heardHerVoice, heardMyVoice } from "./level";

const tell = (what: string) => void emitTo("main", PRESSED, what).catch(() => {});

/**
 * The page of the call's own window: the call's picture, who has the word,
 * and hanging up. The call itself goes on in the main window, which tells
 * this page what to show (ownWindow.ts).
 */
export function CallWindow() {
  const [shown, setShown] = useState<CallShown>({
    state: "starting",
    hearing: "",
    waiting: 0,
    focus: null,
  });
  const [map, setMap] = useState<CallMap>(EMPTY_MAP);
  // The press in flight, answered by the main window: done, or why not.
  const answer = useRef<{ done: () => void; failed: (why: Error) => void } | null>(null);
  useEffect(() => {
    const state = listen<CallShown>(SHOWN, (event) => setShown(event.payload));
    const levels = listen<CallLevels>(LEVELS, ({ payload }) => {
      if (payload.hers !== null) heardHerVoice(payload.hers);
      if (payload.mine !== null) heardMyVoice(payload.mine);
    });
    // Listening before asking, so the answer is not missed.
    const maps = listen<CallMap>(MAP, (event) => setMap(event.payload));
    const failed = listen<string>(FAILED, (event) => {
      if (event.payload) answer.current?.failed(new Error(event.payload));
      else answer.current?.done();
      answer.current = null;
    });
    void Promise.all([state, levels, maps, failed]).then(() => tell("ready"));
    return () => {
      void failed.then((stop) => stop());
      void maps.then((stop) => stop());
      void state.then((stop) => stop());
      void levels.then((stop) => stop());
    };
  }, []);
  return (
    <div className="call-screen call-screen--window" role="dialog" aria-label="Call with Mayka">
      <div className="call-screen__picture">
        <CallPicture
          state={shown.state}
          heard={shown.hearing}
          map={map}
          focus={shown.focus}
          lit={shown.lit}
          only={shown.only}
          onApp={() => tell("app")}
          onDeed={(deed) =>
            new Promise<void>((done, failed) => {
              answer.current = { done, failed };
              tell(`deed:${JSON.stringify(deed)}`);
            })
          }
          onOpen={
            shown.only === undefined
              ? (project, order) => tell(`open:${order ? `${project} ${order}` : project}`)
              : undefined
          }
        />
      </div>
      <div className="call-screen__says" role="status" aria-live="polite">
        <strong>{SAYS[shown.state]}</strong>
        <span className="muted">{shown.hearing || "\u00a0"}</span>
        {shown.waiting > 0 && (
          <button className="call-bar__waiting" onClick={() => tell("app")}>
            {shown.waiting === 1
              ? "Something waits for you"
              : `${shown.waiting} things wait for you`}
          </button>
        )}
      </div>
      <div className="call-screen__buttons">
        <button className="ghost" onClick={() => tell("back")}>
          Back into the app
        </button>
        {AWAKE.has(shown.state) && (
          <button className="ghost" onClick={() => tell("standby")}>
            Stand by
          </button>
        )}
        <button className="ghost" onClick={() => tell("mute")}>
          {shown.state === "muted" ? "Unmute" : "Mute"}
        </button>
        <button className="call-screen__end" onClick={() => tell("end")}>
          End call
        </button>
      </div>
    </div>
  );
}
