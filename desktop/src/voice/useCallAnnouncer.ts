import { useEffect, useRef } from "react";
import type { AttentionItem } from "../api/types";
import { planNotifications, seenIds } from "../attention/notifications";
import { announceOnCall, useStanding } from "./standing";

/**
 * On the standing call, what lands is said aloud (MAYKA_EVERYWHERE_PLAN.md,
 * E-D8): the attention items that would notify, as they appear, each in a
 * line of the app's own with no turn of hers. What is worth saying is the
 * coordinator's call, as for notifications, whether or not those are on.
 */
export function useCallAnnouncer({
  items,
  loaded,
  foreground,
}: {
  items: AttentionItem[];
  loaded: boolean;
  /** The work order on screen, which needs no telling. */
  foreground: string | null;
}): void {
  const { on } = useStanding();
  const seen = useRef<ReadonlySet<string>>(new Set<string>());
  const primed = useRef(false);
  useEffect(() => {
    if (!loaded) return;
    const landed = on
      ? planNotifications({
          items,
          seen: seen.current,
          // Said unless the user is looking at it: a window behind another
          // shows them nothing.
          foreground: document.hasFocus() ? foreground : null,
          primed: primed.current,
        })
      : [];
    seen.current = seenIds(items);
    primed.current = true;
    for (const { event_id } of landed) {
      const item = items.find((each) => each.id === event_id);
      if (!item) continue;
      const what = item.feature_title ? `, ${item.feature_title}` : "";
      announceOnCall(`In ${item.project_name}${what}: ${item.title}.`);
    }
  }, [items, loaded, foreground, on]);
}
