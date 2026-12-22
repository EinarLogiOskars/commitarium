import { useEffect, useState } from "react";
import { emitTo, listen } from "@tauri-apps/api/event";
import { CallGraphic } from "./CallGraphic";
import { AWAKE, SAYS } from "./CallBar";
import { LEVELS, PRESSED, SHOWN, type CallLevels, type CallShown } from "./ownWindow";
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
    running: 0,
    waiting: 0,
  });
  useEffect(() => {
    const state = listen<CallShown>(SHOWN, (event) => setShown(event.payload));
    const levels = listen<CallLevels>(LEVELS, ({ payload }) => {
      if (payload.hers !== null) heardHerVoice(payload.hers);
      if (payload.mine !== null) heardMyVoice(payload.mine);
    });
    // Listening before asking, so the answer is not missed.
    void Promise.all([state, levels]).then(() => tell("ready"));
    return () => {
      void state.then((stop) => stop());
      void levels.then((stop) => stop());
    };
  }, []);
  return (
    <div className="call-screen call-screen--window" role="dialog" aria-label="Call with Mayka">
      {/* One element whether or not something waits: the picture keeps
          turning as a decision is settled. */}
      <button
        className="call-screen__picture"
        onClick={() => shown.waiting > 0 && tell("app")}
        tabIndex={shown.waiting > 0 ? 0 : -1}
        aria-label={shown.waiting > 0 ? "Show what waits for you" : undefined}
        aria-hidden={shown.waiting > 0 ? undefined : true}
        style={{ cursor: shown.waiting > 0 ? "pointer" : "default" }}
      >
        <CallGraphic
          className="call-screen__graphic"
          state={shown.state}
          heard={shown.hearing}
          running={shown.running}
          waiting={shown.waiting}
        />
      </button>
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
