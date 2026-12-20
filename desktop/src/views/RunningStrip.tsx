import { useState } from "react";

/** Something under way in a chat: a work order, a helper, a lookup. */
export interface RunningItem {
  key: string;
  text: string;
  /** Where it stands, such as a work order's stage. */
  state?: string;
  onOpen?: () => void;
}

// What runs right now, pinned above the chat box so it never scrolls away:
// the chat keeps a plain line where each thing started, and this says it is
// still going. One thing shows by name; several fold into one line that
// opens, so six work orders at once do not take the screen.
export function RunningStrip({ items }: { items: RunningItem[] }) {
  const [open, setOpen] = useState(false);
  if (items.length === 0) return null;
  const folded = items.length > 1;
  return (
    <div className="running-strip" aria-label="Running now">
      {folded && (
        <button
          className="running-strip__row quiet__order"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          <span className="assistant__pulse" aria-hidden />
          <span className="running-strip__text">
            {items.length} running {open ? "▾" : "▸"}
          </span>
        </button>
      )}
      {(!folded || open) && (
        <ul
          className={
            folded ? "running-strip__list running-strip__list--under" : "running-strip__list"
          }
        >
          {items.map((item) => (
            <li key={item.key} className="running-strip__row">
              {!folded && <span className="assistant__pulse" aria-hidden />}
              {item.onOpen ? (
                <button className="running-strip__text quiet__order" onClick={item.onOpen}>
                  {item.text}
                  {item.state && <span className="running-strip__state"> · {item.state}</span>} ›
                </button>
              ) : (
                <span className="running-strip__text">
                  {item.text}
                  {item.state && <span className="running-strip__state"> · {item.state}</span>}
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
