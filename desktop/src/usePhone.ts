import { useEffect, useState } from "react";
import { onPhone } from "./connection";

// The phone layout (MOBILE_APP_PLAN.md, M4, D3): the phone app always, and a
// narrow or touch-first window too, so one set of screens serves both.
const QUERY = "(max-width: 640px), (pointer: coarse)";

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
 * The tabs step aside so the composer sits right above it. */
export function useKeyboardUp(enabled: boolean): boolean {
  const [up, setUp] = useState(false);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!enabled || !viewport) return;
    const update = () => setUp(window.innerHeight - viewport.height > 150);
    viewport.addEventListener("resize", update);
    return () => viewport.removeEventListener("resize", update);
  }, [enabled]);
  return enabled && up;
}
