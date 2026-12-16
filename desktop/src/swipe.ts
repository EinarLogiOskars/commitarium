import { useEffect, useRef, useState } from "react";

/** How near the screen's edge a swipe must start to open a side panel. */
const EDGE = 24;
/** How far a finger travels before it counts as a swipe. */
const DISTANCE = 50;

interface Point {
  x: number;
  y: number;
}

/**
 * Which edge a swipe opened from, if any: one that starts at the left edge
 * and moves right, or at the right edge and moves left, mostly sideways.
 */
export function edgeSwipe(start: Point, now: Point, width: number): "left" | "right" | null {
  const dx = now.x - start.x;
  const dy = now.y - start.y;
  if (Math.abs(dx) < DISTANCE || Math.abs(dy) > Math.abs(dx)) return null;
  if (start.x <= EDGE && dx > 0) return "left";
  if (start.x >= width - EDGE && dx < 0) return "right";
  return null;
}

/** Whether a swipe went far enough sideways, in the given direction. */
export function sideSwipe(start: Point, end: Point, direction: "left" | "right"): boolean {
  const dx = end.x - start.x;
  if (Math.abs(dx) < DISTANCE || Math.abs(end.y - start.y) > Math.abs(dx)) return false;
  return direction === "left" ? dx < 0 : dx > 0;
}

const point = (touch: { clientX: number; clientY: number }): Point => ({
  x: touch.clientX,
  y: touch.clientY,
});

/** Opens a side panel when a finger swipes in from that edge of the screen. */
export function useEdgeSwipe(side: "left" | "right", enabled: boolean, onSwipe: () => void): void {
  const act = useRef(onSwipe);
  act.current = onSwipe;
  useEffect(() => {
    if (!enabled) return;
    let start: Point | null = null;
    const down = (e: TouchEvent) => {
      start = e.touches.length === 1 ? point(e.touches[0]) : null;
    };
    const move = (e: TouchEvent) => {
      if (!start) return;
      const found = edgeSwipe(start, point(e.touches[0]), window.innerWidth);
      if (!found) return;
      start = null;
      if (found === side) act.current();
    };
    document.addEventListener("touchstart", down, { passive: true });
    document.addEventListener("touchmove", move, { passive: true });
    return () => {
      document.removeEventListener("touchstart", down);
      document.removeEventListener("touchmove", move);
    };
  }, [side, enabled]);
}

/**
 * Closes a side panel swiped back toward its edge; returns the ref for the
 * panel. Native listeners, since React hands touches on portaled content
 * (the phone sidebar's lists) to the portal's owner, not to the panel.
 * Decided while the finger moves: once a list under it starts to scroll,
 * iOS cancels the touch and no touchend arrives.
 */
export function useSwipeToClose(
  onClose: () => void,
  direction: "left" | "right" = "left",
  enabled = true,
): (el: HTMLElement | null) => void {
  const [el, setEl] = useState<HTMLElement | null>(null);
  const act = useRef(onClose);
  act.current = onClose;
  useEffect(() => {
    if (!el || !enabled) return;
    let start: Point | null = null;
    const down = (e: TouchEvent) => {
      start = e.touches.length === 1 ? point(e.touches[0]) : null;
    };
    const move = (e: TouchEvent) => {
      if (start && sideSwipe(start, point(e.touches[0]), direction)) {
        start = null;
        act.current();
      }
    };
    el.addEventListener("touchstart", down, { passive: true });
    el.addEventListener("touchmove", move, { passive: true });
    return () => {
      el.removeEventListener("touchstart", down);
      el.removeEventListener("touchmove", move);
    };
  }, [el, enabled, direction]);
  return setEl;
}
