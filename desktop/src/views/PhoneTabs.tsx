import type { ReactNode } from "react";

export type PhoneTab = "mayka" | "projects" | "apps" | "inbox";

const ICON = {
  viewBox: "0 0 24 24",
  width: 22,
  height: 22,
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.6,
  strokeLinecap: "round" as const,
  strokeLinejoin: "round" as const,
  "aria-hidden": true,
};

const ICONS: Record<PhoneTab, ReactNode> = {
  mayka: (
    <svg {...ICON}>
      <path d="M12 3l1.8 4.9L19 9.7l-5.2 1.8L12 16.4l-1.8-4.9L5 9.7l5.2-1.8z" />
      <path d="M18.5 15.5l.8 2.2 2.2.8-2.2.8-.8 2.2-.8-2.2-2.2-.8 2.2-.8z" />
    </svg>
  ),
  projects: (
    <svg {...ICON}>
      <path d="M3.5 6.5A1.5 1.5 0 015 5h4l2 2h8a1.5 1.5 0 011.5 1.5v9A1.5 1.5 0 0119 19H5a1.5 1.5 0 01-1.5-1.5z" />
    </svg>
  ),
  apps: (
    <svg {...ICON}>
      <rect x="4" y="4" width="6.5" height="6.5" rx="1.5" />
      <rect x="13.5" y="4" width="6.5" height="6.5" rx="1.5" />
      <rect x="4" y="13.5" width="6.5" height="6.5" rx="1.5" />
      <rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.5" />
    </svg>
  ),
  inbox: (
    <svg {...ICON}>
      <path d="M4 13l2.5-7.5h11L20 13v5a1.5 1.5 0 01-1.5 1.5h-13A1.5 1.5 0 014 18v-5z" />
      <path d="M4 13h4.5l1 2h5l1-2H20" />
    </svg>
  ),
};

const LABELS: Record<PhoneTab, string> = {
  mayka: "Mayka",
  projects: "Projects",
  apps: "Apps",
  inbox: "Inbox",
};

/** The phone's bottom tabs (MOBILE_APP_PLAN.md, M4). Projects only shows in
 * Developer mode, as on the desktop. */
export function PhoneTabs({
  tab,
  projects,
  inbox,
  inboxCount,
  onChoose,
}: {
  tab: PhoneTab;
  projects: boolean;
  /** The server keeps an inbox; an older one does not. */
  inbox: boolean;
  inboxCount: number;
  onChoose: (tab: PhoneTab) => void;
}) {
  const tabs = (["mayka", "projects", "apps", "inbox"] as const).filter(
    (value) => (value !== "projects" || projects) && (value !== "inbox" || inbox),
  );
  return (
    <nav className="phonetabs" role="tablist" aria-label="Sections">
      {tabs.map((value) => (
        <button
          key={value}
          role="tab"
          aria-selected={tab === value}
          className={`phonetabs__tab ${tab === value ? "phonetabs__tab--on" : ""}`}
          aria-label={LABELS[value]}
          onClick={() => onChoose(value)}
        >
          <span className="phonetabs__icon">
            {ICONS[value]}
            {value === "inbox" && inboxCount > 0 && (
              <span className="phonetabs__badge">{inboxCount}</span>
            )}
          </span>
        </button>
      ))}
    </nav>
  );
}
