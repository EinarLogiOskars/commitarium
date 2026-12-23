/** Folds a rail away: a small handle on its edge, there open or closed. */
export function RailHandle({
  side,
  name,
  hidden,
  onToggle,
}: {
  side: "left" | "right";
  name: string;
  hidden: boolean;
  onToggle: () => void;
}) {
  const label = `${hidden ? "Show" : "Hide"} the ${name}`;
  // The chevron points the way the rail will move.
  const towardsLeft = side === "left" ? !hidden : hidden;
  return (
    <button
      className={`rail-handle rail-handle--${side}`}
      onClick={onToggle}
      aria-expanded={!hidden}
      aria-label={label}
      title={label}
    >
      <svg width="8" height="12" viewBox="0 0 8 12" aria-hidden>
        <path
          d={towardsLeft ? "M6 2 2 6l4 4" : "M2 2l4 4-4 4"}
          fill="none"
          stroke="currentColor"
          strokeWidth="1.4"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    </button>
  );
}
