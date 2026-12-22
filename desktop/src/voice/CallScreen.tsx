import { useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CallGraphic } from "./CallGraphic";
import { AWAKE, SAYS } from "./CallBar";
import type { Call } from "./useCall";

/**
 * The call, over the chat: its picture, who has the word, and hanging up.
 * What waits for the user lights a cell amber; a tap on the picture brings
 * that decision up over the call, and it leaves once it is settled.
 */
export function CallScreen({
  call,
  running,
  waiting,
  decision,
  onChat,
  chatLabel = "Show the chat",
  onWindow,
  onEnd,
}: {
  call: Call;
  /** How many things she has running. */
  running: number;
  /** How many of her cards and questions wait for the user. */
  waiting: number;
  /** The first of them, as the chat draws it. */
  decision: ReactNode | null;
  /** Shows the chat, with the call going on in a bar. */
  onChat: () => void;
  /** What that button says; the app's standing call shows the app. */
  chatLabel?: string;
  /** Moves the call to a window of its own, where there can be one. */
  onWindow?: () => void;
  /** The call is hung up from here: the next one opens on this screen. */
  onEnd: () => void;
}) {
  const [deciding, setDeciding] = useState(false);
  // Settled: the decision leaves, and its cell goes back to blue.
  useEffect(() => {
    if (!decision) setDeciding(false);
  }, [decision]);
  const picture = (
    <CallGraphic
      className="call-screen__graphic"
      state={call.state}
      heard={call.hearing}
      running={running}
      waiting={waiting}
    />
  );
  // Over the whole window, whatever the chat sits inside.
  return createPortal(
    <div className="call-screen" role="dialog" aria-label="Call with Mayka">
      <div className="call-screen__chat">
        {onWindow && (
          <button className="ghost" onClick={onWindow}>
            Own window
          </button>
        )}
        <button className="ghost" onClick={onChat}>
          {chatLabel}
        </button>
      </div>
      {decision ? (
        <button
          className="call-screen__picture"
          onClick={() => setDeciding(true)}
          aria-label="Show what waits for you"
        >
          {picture}
        </button>
      ) : (
        <div className="call-screen__picture">{picture}</div>
      )}
      <div className="call-screen__says" role="status" aria-live="polite">
        <strong>{SAYS[call.state]}</strong>
        <span className="muted">{call.hearing || "\u00a0"}</span>
        {decision && !deciding && (
          <button className="call-bar__waiting" onClick={() => setDeciding(true)}>
            {waiting === 1 ? "Something waits for you" : `${waiting} things wait for you`}
          </button>
        )}
      </div>
      <div className="call-screen__buttons">
        {call.standBy && AWAKE.has(call.state) && (
          <button className="ghost" onClick={call.standBy}>
            Stand by
          </button>
        )}
        {call.mute && (
          <button className="ghost" onClick={() => call.mute?.(call.state !== "muted")}>
            {call.state === "muted" ? "Unmute" : "Mute"}
          </button>
        )}
        <button
          className="call-screen__end"
          onClick={() => {
            onEnd();
            call.end();
          }}
        >
          End call
        </button>
      </div>
      {decision && deciding && (
        <div className="call-screen__sheet" role="dialog" aria-label="Waiting for you">
          <div className="call-screen__decision">{decision}</div>
          <button className="ghost" onClick={() => setDeciding(false)}>
            Not now
          </button>
        </div>
      )}
    </div>,
    document.body,
  );
}

/**
 * What waits for the user, over the app: asked for from the call's own
 * window, which shows the call and nothing to decide with.
 */
export function CallDecision({ decision, onClose }: { decision: ReactNode; onClose: () => void }) {
  return createPortal(
    <div className="call-decision" onClick={onClose}>
      <div
        className="call-screen__sheet"
        role="dialog"
        aria-label="Waiting for you"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="call-screen__decision">{decision}</div>
        <button className="ghost" onClick={onClose}>
          Not now
        </button>
      </div>
    </div>,
    document.body,
  );
}
