import type { Dictation } from "./useDictation";

/** The composer's microphone: say the message instead of typing it. */
export function MicButton({ dictation, disabled }: { dictation: Dictation; disabled?: boolean }) {
  const label = dictation.on ? "Stop listening" : "Say your message";
  return (
    <button
      type="button"
      className={`composer-box__mic${dictation.on ? " composer-box__mic--on" : ""}`}
      onClick={dictation.on ? dictation.stop : dictation.start}
      disabled={disabled}
      aria-label={label}
      aria-pressed={dictation.on}
      title={label}
    >
      <svg
        width="18"
        height="18"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <rect x="9" y="3" width="6" height="11" rx="3" />
        <path d="M5.5 11a6.5 6.5 0 0 0 13 0" />
        <path d="M12 17.5V21" />
      </svg>
    </button>
  );
}
