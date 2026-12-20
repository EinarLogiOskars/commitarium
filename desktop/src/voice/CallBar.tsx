import type { Call } from "./useCall";

const SAYS: Record<Call["state"], string> = {
  off: "",
  starting: "Starting the call…",
  listening: "Listening",
  thinking: "Mayka is working on it",
  speaking: "Mayka is speaking",
};

/** The call, where the message box was: who has the word, and hanging up. */
export function CallBar({ call }: { call: Call }) {
  return (
    <div className={`call-bar call-bar--${call.state}`} role="status" aria-live="polite">
      <svg className="call-bar__mark" viewBox="0 0 24 24" aria-hidden="true">
        <path d="M12 2.5 20.2 7.25v9.5L12 21.5l-8.2-4.75v-9.5z" />
      </svg>
      <div className="call-bar__text">
        <strong>{SAYS[call.state]}</strong>
        {call.hearing && <span className="muted">{call.hearing}</span>}
      </div>
      <button className="call-bar__end" onClick={call.end}>
        End call
      </button>
    </div>
  );
}
