import { useSyncExternalStore } from "react";

// The standing call (MAYKA_EVERYWHERE_PLAN.md, E-D6): on a computer the app
// holds one call above its pages, in Mayka's own chat, whatever is on
// screen. One chat view is its holder (App mounts it); every other chat's
// Call Mayka asks the holder for it.

let held = false;
let on = false;
const watchers = new Set<() => void>();
const changed = () => watchers.forEach((watcher) => watcher());
const watch = (watcher: () => void) => {
  watchers.add(watcher);
  return () => watchers.delete(watcher);
};

/** Asks the holder to start the call. */
export const STANDING_ASKED = "commitarium:standing-call-asked";
export const askStandingCall = () => window.dispatchEvent(new Event(STANDING_ASKED));

/** The holder says it is there, and takes it back as it leaves. */
export function holdStanding(now: boolean) {
  held = now;
  if (!now) on = false;
  changed();
}

/** The holder says whether its call is on. */
export function setStandingOn(now: boolean) {
  if (on === now) return;
  on = now;
  changed();
}

/** Whether this window holds a standing call at all, and whether it is on. */
export function useStanding(): { held: boolean; on: boolean } {
  const isHeld = useSyncExternalStore(watch, () => held);
  const isOn = useSyncExternalStore(watch, () => on);
  return { held: isHeld, on: isOn };
}

/** Asks the standing call to say a line of the app's own, such as what just
 * landed (E-D8); nothing is said with no call on. */
export const ANNOUNCED = "commitarium:standing-call-announce";
export function announceOnCall(line: string) {
  if (on) window.dispatchEvent(new CustomEvent<string>(ANNOUNCED, { detail: line }));
}
