import type { CallMap } from "./callMap";

// What moves in the call's picture, as plain rules: which projects are new
// on the map, which were just named, and when a press is a drag.

/** How far, in pixels, a press moves before it turns the globe and is no
 * longer a click. */
export const DRAG_PX = 5;

/** A press that moved this far is a drag, not a click. */
export function isDrag(dx: number, dy: number): boolean {
  return Math.hypot(dx, dy) > DRAG_PX;
}

/** How many projects may be born in one change of the map: more is another
 * map (a server switched to), not new work. */
const BORN_AT_ONCE = 3;

/**
 * The projects that are new on the map since the one before. None on the
 * first map, after an empty one (a call that starts, a map that loads), or
 * where the whole map changed.
 */
export function bornIds(before: CallMap | null, after: CallMap): string[] {
  if (!before || (before.projects.length === 0 && before.chats.length === 0)) return [];
  const known = new Set(before.projects.map((project) => project.id));
  const born = after.projects.filter((project) => !known.has(project.id)).map(({ id }) => id);
  if (born.length === 0 || born.length > BORN_AT_ONCE) return [];
  const kept = after.projects.length - born.length;
  return before.projects.length > 0 && kept === 0 ? [] : born;
}

/** The ids in `after` that `before` did not have, each once. */
export function addedIds(before: readonly string[], after: readonly string[]): string[] {
  const had = new Set(before);
  return [...new Set(after)].filter((id) => !had.has(id));
}

/** Fast, then gently to rest: 0 to 1. */
export function easeOut(t: number): number {
  const left = 1 - Math.max(0, Math.min(1, t));
  return 1 - left * left * left;
}

/** A title short enough for a label in the picture. */
export function shortTitle(title: string, most = 34): string {
  const plain = title.trim();
  return plain.length > most ? `${plain.slice(0, most - 1).trimEnd()}…` : plain;
}
