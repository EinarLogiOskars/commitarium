import { useEffect, useState } from "react";
import { onPhone } from "./connection";

// The phone layout (MOBILE_APP_PLAN.md, M4, D3): the phone app always, and a
// narrow or touch-first window too, so one set of screens serves both.
// A large touch screen (a tablet, a 2-in-1) keeps the desktop layout.
const QUERY = "(max-width: 640px), (pointer: coarse) and (max-width: 900px)";

const matches = () => onPhone() || window.matchMedia(QUERY).matches;

export function usePhone(): boolean {
  const [phone, setPhone] = useState(matches);
  useEffect(() => {
    const media = window.matchMedia(QUERY);
    const update = () => setPhone(matches());
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return phone;
}

/** Whether the on-screen keyboard is up: it shrinks the visual viewport.
 * The tabs step aside so the composer sits right above it.
 *
 * On iOS the keyboard shrinks only the visual viewport (window.innerHeight
 * follows it too), so it is measured against the layout viewport, which keeps
 * its height. While it is up the keyboard's height takes the tabs' place at
 * the bottom of the shell and its sheets, and the page stays scrolled to the
 * top, or iOS scrolls the top bar out of view. */
export function useKeyboardUp(enabled: boolean): boolean {
  const [up, setUp] = useState(false);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!enabled || !viewport) return;
    const root = document.documentElement;
    const update = () => {
      // A pinch zoom shrinks the visual viewport too; only an unzoomed one
      // that shrank is the keyboard.
      const covered = root.clientHeight - viewport.height;
      const keyboard = viewport.scale <= 1.01 && covered > 150;
      setUp(keyboard);
      if (keyboard) {
        root.style.setProperty("--keyboard-height", `${covered}px`);
        if (window.scrollY !== 0) window.scrollTo(0, 0);
      } else {
        root.style.removeProperty("--keyboard-height");
      }
    };
    update();
    viewport.addEventListener("resize", update);
    viewport.addEventListener("scroll", update);
    return () => {
      viewport.removeEventListener("resize", update);
      viewport.removeEventListener("scroll", update);
      root.style.removeProperty("--keyboard-height");
    };
  }, [enabled]);
  return enabled && up;
}
