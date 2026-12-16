import { useEffect, useRef } from "react";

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

/** Touch handlers that close a side panel swiped back toward its edge. */
export function swipeToClose(onClose: () => void, direction: "left" | "right" = "left") {
  let start: Point | null = null;
  return {
    onTouchStart: (e: React.TouchEvent) => {
      start = e.touches.length === 1 ? point(e.touches[0]) : null;
    },
    onTouchEnd: (e: React.TouchEvent) => {
      if (start && sideSwipe(start, point(e.changedTouches[0]), direction)) onClose();
      start = null;
    },
  };
}
