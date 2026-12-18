import { useCallback, useEffect, useRef } from "react";
import type React from "react";
import type { MenuAt } from "./ContextMenu";

// How long a finger rests on a row before its menu opens, and how far it may
// drift meanwhile, as in other phone apps.
const HOLD_MS = 500;
const SLOP_PX = 10;
// The click, or the browser's own context menu, that ends a long press.
const AFTER_MS = 700;

/** A row's menu, opened by a right-click, or on a phone by a long press,
 * since a phone has no right-click. The tap that ends the long press does
 * not also open the row. */
export function useRowMenu(open: (menu: MenuAt) => void) {
  const press = useRef<{ timer: number; x: number; y: number } | null>(null);
  const opened = useRef(0);
  // Whether the press going on now opened the menu, however long it is held.
  const openedNow = useRef(false);
  const clear = useCallback(() => {
    if (press.current) window.clearTimeout(press.current.timer);
    press.current = null;
  }, []);
  useEffect(() => clear, [clear]);

  return (items: () => MenuAt["items"]) => ({
    onContextMenu: (e: React.MouseEvent) => {
      e.preventDefault();
      e.stopPropagation();
      // Android fires one after a long press that already opened it, or
      // before the press's own timer, which it then stands in for.
      if (Date.now() - opened.current < AFTER_MS || openedNow.current) return;
      // Opened by a finger still down: its lift is swallowed as the timer's is.
      openedNow.current = press.current !== null;
      clear();
      opened.current = Date.now();
      open({ x: e.clientX, y: e.clientY, items: items() });
    },
    onTouchStart: (e: React.TouchEvent) => {
      clear();
      openedNow.current = false;
      if (e.touches.length !== 1) return;
      const { clientX: x, clientY: y } = e.touches[0];
      const timer = window.setTimeout(() => {
        press.current = null;
        opened.current = Date.now();
        openedNow.current = true;
        navigator.vibrate?.(10);
        open({ x, y, items: items() });
      }, HOLD_MS);
      press.current = { timer, x, y };
    },
    onTouchMove: (e: React.TouchEvent) => {
      const t = e.touches[0];
      const at = press.current;
      if (at && t && Math.hypot(t.clientX - at.x, t.clientY - at.y) > SLOP_PX) clear();
    },
    onTouchEnd: (e: React.TouchEvent) => {
      clear();
      // No mouse events after it, whose mousedown would close the menu again.
      if (openedNow.current || Date.now() - opened.current < AFTER_MS) {
        e.preventDefault();
        opened.current = Date.now();
      }
      openedNow.current = false;
    },
    onTouchCancel: clear,
    onClickCapture: (e: React.MouseEvent) => {
      if (Date.now() - opened.current < AFTER_MS) {
        e.preventDefault();
        e.stopPropagation();
      }
    },
  });
}
