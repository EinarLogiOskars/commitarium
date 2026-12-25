import { askStandingCall, showStandingCall, useStanding } from "./standing";

/**
 * Call Mayka, wherever the app's own controls are: on a computer one call
 * stands above every page (standing.ts), and this starts it. While it is
 * on, the button says so and brings it back into view. Nothing shows where
 * she cannot be called.
 */
export function CallButton({ className, onAct }: { className: string; onAct?: () => void }) {
  const { held, on, can } = useStanding();
  if (!held || !(can || on)) return null;
  return (
    <button
      className={`${className} call-button ${on ? "call-button--on" : ""}`}
      onClick={() => {
        (on ? showStandingCall : askStandingCall)();
        onAct?.();
      }}
      title={on ? "Back to the call" : "Talk to her about anything, on any page"}
    >
      <svg
        viewBox="0 0 24 24"
        width="16"
        height="16"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden
      >
        <path d="M5 4h4l2 5-2.5 1.5a11 11 0 005 5L15 13l5 2v4a2 2 0 01-2 2A16 16 0 013 6a2 2 0 012-2z" />
      </svg>
      {on ? "On a call" : "Call Mayka"}
    </button>
  );
}
