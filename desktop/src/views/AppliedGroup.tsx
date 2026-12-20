import { useState } from "react";
import type { WorkItem } from "./appliedSummary";
import { QUIET_GLYPH, type QuietTone } from "./quietLines";

// A turn's work actions, or its helpers at work, as one summary line,
// collapsed by default; expanded, a line per work order whose title opens it.
export function AppliedGroup({
  summary,
  items,
  tone,
  onOpenOrder,
  projectNameOf,
}: {
  summary: string;
  items: WorkItem[];
  tone: QuietTone;
  onOpenOrder?: (featureId: string, projectId?: string) => void;
  /** In a workspace's chat, each item's project by name. */
  projectNameOf?: (projectId: string) => string | undefined;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div className={`quiet quiet--${tone}`}>
      <button
        className="quiet__line quiet__toggle"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {QUIET_GLYPH[tone] && (
          <span className="quiet__glyph" aria-hidden>
            {QUIET_GLYPH[tone]}
          </span>
        )}
        <span className="quiet__text">
          {summary.replace(/^✓ /, "")} {open ? "▾" : "▸"}
        </span>
      </button>
      {open && (
        <ul className="quiet__items">
          {items.map((item) => (
            <li key={item.key} className={item.bucket === "failed" ? "quiet--failed" : undefined}>
              {item.workOrderId && onOpenOrder ? (
                <button
                  className="quiet__link"
                  onClick={() => onOpenOrder(item.workOrderId!, item.projectId)}
                >
                  {item.title}
                </button>
              ) : (
                item.title
              )}
              {item.projectId && projectNameOf && (
                <span className="muted"> · {projectNameOf(item.projectId) ?? item.projectId}</span>
              )}
              : {item.state}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
