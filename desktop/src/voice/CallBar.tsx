import { CallGraphic } from "./CallGraphic";
import type { CallMap } from "./callMap";
import type { Call } from "./useCall";

/** The states she can be sent to stand by from. */
export const AWAKE: ReadonlySet<Call["state"]> = new Set(["listening", "thinking", "speaking"]);

export const SAYS: Record<Call["state"], string> = {
  off: "",
  starting: "Starting the call…",
  listening: "Listening",
  thinking: "Mayka is working on it",
  speaking: "Mayka is speaking",
  standby: "Say “Hey Mayka”",
  muted: "Muted",
};

/** The call while the chat shows: a bar where the message box was. A tap on
 * its picture goes back to the call's own screen (CallScreen). */
export function CallBar({
  call,
  map,
  only,
  waiting,
  onOpen,
}: {
  call: Call;
  /** What her picture draws around her. */
  map: CallMap;
  /** The one project the call is about, where it is about one. */
  only?: string;
  /** How many of her cards and questions wait for the user. */
  waiting: number;
  /** Goes back to the call's screen. */
  onOpen: () => void;
}) {
  const graphic = <CallGraphic state={call.state} heard={call.hearing} map={map} only={only} />;
  return (
    <div className={`call-bar call-bar--${call.state}`} role="status" aria-live="polite">
      <button className="call-bar__graphic" onClick={onOpen} aria-label="Back to the call">
        {graphic}
      </button>
      <div className="call-bar__text">
        <strong>{SAYS[call.state]}</strong>
        {call.hearing && <span className="muted">{call.hearing}</span>}
        {waiting > 0 && (
          <button className="call-bar__waiting" onClick={onOpen}>
            {waiting === 1 ? "Something waits for you" : `${waiting} things wait for you`}
          </button>
        )}
      </div>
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
        className="call-bar__end"
        onClick={() => {
          onOpen();
          call.end();
        }}
      >
        End call
      </button>
    </div>
  );
}
