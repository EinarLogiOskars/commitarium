import { useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CallPicture } from "./CallPicture";
import type { CallFocus, CallMap, CallDeed } from "./callMap";
import { AWAKE, SAYS } from "./CallBar";
import type { Call } from "./useCall";

/**
 * The call, over the chat: its picture, who has the word, and hanging up.
 * What waits for the user in this chat has a button under the picture,
 * which brings that decision up over the call; it leaves once it is settled.
 */
export function CallScreen({
  call,
  map,
  focus,
  only,
  lit,
  onOpenProject,
  decisionFor,
  onDeed,
  waiting,
  decision,
  onChat,
  chatLabel = "Show the chat",
  onWindow,
  onEnd,
}: {
  call: Call;
  /** What the picture draws around her, and the project she is on. */
  map: CallMap;
  focus: CallFocus | null;
  /** The one project the call is about, where it is about one. */
  only?: string;
  /** Projects she names together: each lights up in the picture. */
  lit?: string[];
  /** Opens a project in the app, or one of its work orders, from the
   * picture. */
  onOpenProject?: (project: string, order?: string) => void;
  /** Her card that waits in a project, to approve inside the picture. */
  decisionFor?: (project: string | null) => ReactNode;
  /** Settles what a work order waits for, from the picture. */
  onDeed?: (deed: CallDeed) => Promise<void> | void;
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
      <div className="call-screen__picture">
        <CallPicture
          state={call.state}
          heard={call.hearing}
          map={map}
          focus={focus}
          only={only}
          lit={lit}
          onOpen={onOpenProject}
          decisionFor={decisionFor}
          onDeed={onDeed}
        />
      </div>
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
