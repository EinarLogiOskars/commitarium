import { useSyncExternalStore } from "react";

// The standing call (MAYKA_EVERYWHERE_PLAN.md, E-D6): on a computer the app
// holds one call above its pages, in Mayka's own chat, whatever is on
// screen. One chat view is its holder (App mounts it); every other chat's
// Call Mayka asks the holder for it.

let held = false;
let on = false;
let can = false;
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
  if (!now) on = can = false;
  changed();
}

/** The holder says whether its call is on. */
export function setStandingOn(now: boolean) {
  if (on === now) return;
  on = now;
  changed();
}

/** The holder says whether she can be called at all: the server has a
 * voice to hear with, and this computer a microphone. */
export function setStandingCan(now: boolean) {
  if (can === now) return;
  can = now;
  changed();
}

/** Asks the holder to bring the call that is on back into view. */
export const STANDING_SHOWN = "commitarium:standing-call-shown";
export const showStandingCall = () => window.dispatchEvent(new Event(STANDING_SHOWN));

/** Whether this window holds a standing call at all, whether it is on, and
 * whether one can be started. */
export function useStanding(): { held: boolean; on: boolean; can: boolean } {
  const isHeld = useSyncExternalStore(watch, () => held);
  const isOn = useSyncExternalStore(watch, () => on);
  const isCan = useSyncExternalStore(watch, () => can);
  return { held: isHeld, on: isOn, can: isCan };
}

/** Asks the standing call to say a line of the app's own, such as what just
 * landed (E-D8); nothing is said with no call on. */
export const ANNOUNCED = "commitarium:standing-call-announce";
export function announceOnCall(line: string) {
  if (on) window.dispatchEvent(new CustomEvent<string>(ANNOUNCED, { detail: line }));
}
