import { useState, type ReactNode } from "react";
import { CallButton } from "../voice/CallButton";

const SYSTEM_OPEN_KEY = "commitarium.chats.systemOpen";

/** The foot of the left rail, the same in every mode: Call Mayka, and the
 * app's own controls folded under one line. */
export function RailFoot({ systemNav, waiting }: { systemNav: ReactNode; waiting: number }) {
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(SYSTEM_OPEN_KEY) === "true";
    } catch {
      return false;
    }
  });
  const toggle = () => {
    setOpen(!open);
    try {
      localStorage.setItem(SYSTEM_OPEN_KEY, JSON.stringify(!open));
    } catch {
      // It lasts until the window closes.
    }
  };
  return (
    <div className="chat-side__foot">
      {/* Folded away with the rest when those are shown. */}
      {!open && <CallButton className="chat-side__item chat-side__item--quiet" />}
      <button
        className="chat-side__item chat-side__item--quiet chat-side__foot-toggle"
        onClick={toggle}
        aria-expanded={open}
      >
        <span className="chat-side__name">Inbox and settings</span>
        {!open && waiting > 0 && <span className="topbar__badge">{waiting}</span>}
        <svg
          width="10"
          height="10"
          viewBox="0 0 10 10"
          aria-hidden
          className={`chat-side__chevron ${open ? "chat-side__chevron--open" : ""}`}
        >
          <path
            d="M3 2l3 3-3 3"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.4"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </button>
      {open && systemNav}
    </div>
  );
}
