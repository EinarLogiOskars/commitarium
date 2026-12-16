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

const ICONS: Record<Exclude<PhoneTab, "inbox">, ReactNode> = {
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
};

const LABELS: Record<Exclude<PhoneTab, "inbox">, string> = {
  mayka: "Mayka",
  projects: "Projects",
  apps: "Apps",
};

/** The phone's bottom tabs (MOBILE_APP_PLAN.md, M4). Projects only shows in
 * Developer mode, as on the desktop; the inbox is the bell in the top bar. */
export function PhoneTabs({
  tab,
  projects,
  onChoose,
}: {
  tab: PhoneTab;
  projects: boolean;
  onChoose: (tab: PhoneTab) => void;
}) {
  const tabs = (["mayka", "projects", "apps"] as const).filter(
    (value) => value !== "projects" || projects,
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
          <span className="phonetabs__icon">{ICONS[value]}</span>
        </button>
      ))}
    </nav>
  );
}
