import { CallGraphic } from "./CallGraphic";
import type { Call } from "./useCall";

const SAYS: Record<Call["state"], string> = {
  off: "",
  starting: "Starting the call…",
  listening: "Listening",
  thinking: "Mayka is working on it",
  speaking: "Mayka is speaking",
};

/** The call, where the message box was: who has the word, what she has
 * running, what waits for the user, and hanging up. */
export function CallBar({
  call,
  running,
  waiting,
  onWaiting,
}: {
  call: Call;
  /** How many things she has running. */
  running: number;
  /** How many of her cards and questions wait for the user. */
  waiting: number;
  /** Shows what waits for the user. */
  onWaiting: () => void;
}) {
  const graphic = (
    <CallGraphic state={call.state} heard={call.hearing} running={running} waiting={waiting} />
  );
  return (
    <div className={`call-bar call-bar--${call.state}`} role="status" aria-live="polite">
      {waiting > 0 ? (
        <button
          className="call-bar__graphic"
          onClick={onWaiting}
          aria-label="Show what waits for you"
        >
          {graphic}
        </button>
      ) : (
        <div className="call-bar__graphic">{graphic}</div>
      )}
      <div className="call-bar__text">
        <strong>{SAYS[call.state]}</strong>
        {call.hearing && <span className="muted">{call.hearing}</span>}
        {waiting > 0 && (
          <button className="call-bar__waiting" onClick={onWaiting}>
            {waiting === 1 ? "Something waits for you" : `${waiting} things wait for you`}
          </button>
        )}
      </div>
      <button className="call-bar__end" onClick={call.end}>
        End call
      </button>
    </div>
  );
}
