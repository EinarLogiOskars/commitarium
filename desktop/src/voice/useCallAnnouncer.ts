import { useEffect, useRef } from "react";
import type { AttentionItem } from "../api/types";
import { planNotifications, seenIds } from "../attention/notifications";
import { tellLanded } from "../api/assistant";
import { announceOnCall, useStanding } from "./standing";

/** How many things one announcement tells; the rest are in the inbox. */
const TOLD_AT_ONCE = 3;

const lower = (text: string) => text.charAt(0).toLowerCase() + text.slice(1);
const sentence = (text: string) => (/[.!?]$/.test(text.trim()) ? text.trim() : `${text.trim()}.`);

/** What landed, each thing in a sentence; one thing alone with its detail. */
export function whatLanded(news: AttentionItem[]): string {
  const told = news.slice(0, TOLD_AT_ONCE).map((item) => {
    const where = item.feature_title
      ? `In ${item.project_name}, “${item.feature_title}”`
      : `In ${item.project_name}`;
    const detail = news.length === 1 && item.detail ? ` ${sentence(item.detail)}` : "";
    return `${where}: ${sentence(lower(item.title))}${detail}`;
  });
  const more = news.length - told.length;
  if (more > 0)
    told.push(
      `And ${more === 1 ? "one more thing" : `${more} more things`} landed; the inbox has them.`,
    );
  return told.join(" ");
}

/** The app's own line for it, said when she cannot be woken to say it. */
export const announcement = (news: AttentionItem[]): string =>
  `Hey, just to let you know. ${whatLanded(news)} Ask me if you want to hear more.`;

/**
 * On the standing call, what lands is said aloud (MAYKA_EVERYWHERE_PLAN.md,
 * E-D8): the attention items that would notify, as they appear. She is woken
 * in her own chat to say it herself, so it is in her chat and she knows of
 * it; only when she cannot be reached does the call say a line of the
 * app's own. What is worth saying is the coordinator's call, as for
 * notifications, whether or not those are on.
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
    // Kept for the whole session, not only since the last look: an item that
    // leaves the list and comes back unchanged is not said twice.
    seen.current = new Set([...seen.current, ...seenIds(items)]);
    primed.current = true;
    const news = landed.flatMap(({ event_id }) => items.find((each) => each.id === event_id) ?? []);
    if (news.length)
      void tellLanded(whatLanded(news)).catch(() => announceOnCall(announcement(news)));
  }, [items, loaded, foreground, on]);
}
