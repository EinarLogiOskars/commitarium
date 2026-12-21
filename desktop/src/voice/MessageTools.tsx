import { useEffect, useState } from "react";
import type { ReadAloud } from "./useReadAloud";

const icon = {
  width: 16,
  height: 16,
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.6,
  strokeLinecap: "round",
  strokeLinejoin: "round",
  "aria-hidden": true,
} as const;

/** Under one of Mayka's replies: copy it, or have it read aloud. */
export function MessageTools({
  id,
  text,
  aloud,
}: {
  id: string;
  text: string;
  /** Reading aloud, where this device has a voice and no call is on. */
  aloud: ReadAloud | null;
}) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(timer);
  }, [copied]);
  const reading = aloud?.reading === id;

  return (
    <div className="msg__tools">
      <button
        type="button"
        className="msg__tool"
        aria-label={copied ? "Copied" : "Copy"}
        title={copied ? "Copied" : "Copy"}
        onClick={() => {
          void navigator.clipboard.writeText(text).then(
            () => setCopied(true),
            () => undefined,
          );
        }}
      >
        {copied ? (
          <svg {...icon}>
            <path d="M5 12.5l4.5 4.5L19 7.5" />
          </svg>
        ) : (
          <svg {...icon}>
            <rect x="8.5" y="8.5" width="11" height="11" rx="2" />
            <path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2" />
          </svg>
        )}
      </button>
      {aloud && (
        <button
          type="button"
          className={`msg__tool${reading ? " msg__tool--on" : ""}`}
          aria-label={reading ? "Stop reading" : "Read aloud"}
          title={reading ? "Stop reading" : "Read aloud"}
          onClick={() => (reading ? aloud.stop() : aloud.read(id, text))}
        >
          {reading ? (
            <svg {...icon}>
              <rect x="7" y="7" width="10" height="10" rx="1.5" />
            </svg>
          ) : (
            <svg {...icon}>
              <path d="M4.5 9.5v5h3.5l4.5 4V5.5L8 9.5z" />
              <path d="M16 9a4.2 4.2 0 0 1 0 6" />
              <path d="M18.6 6.5a7.8 7.8 0 0 1 0 11" />
            </svg>
          )}
        </button>
      )}
    </div>
  );
}
