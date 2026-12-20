import { useEffect, useRef, useState } from "react";
import {
  onPushRegistered,
  onPushTap,
  pushRegister,
  pushRegistered,
  pushTakeTap,
  pushUnregister,
  type PushTap,
} from "../ipc";

/**
 * Push notifications on a phone (PUSH_PLAN.md). While notifications are on,
 * the phone leaves its token with the server shown, and the server notifies
 * it whether the app is open or not. A tap on one leads to what it is about.
 *
 * Returns whether the server notifies this phone: the app then makes no
 * notifications of its own, or each would arrive twice.
 */
export function usePush({
  phone,
  enabled,
  ready,
  onTap,
}: {
  phone: boolean;
  /** The user's opt-in, the same switch as on a computer. */
  enabled: boolean;
  /** Whether the app has opened its server, so a tap has somewhere to go. */
  ready: boolean;
  onTap: (tap: PushTap) => void;
}): boolean {
  const [registered, setRegistered] = useState(false);

  useEffect(() => {
    if (!phone) return;
    void pushRegistered()
      .then(setRegistered)
      .catch(() => {});
    const heard = onPushRegistered(setRegistered);
    return () => void heard.then((stop) => stop());
  }, [phone]);

  useEffect(() => {
    if (!phone || !ready) return;
    // Best effort both ways: without push the app notifies as before.
    void (enabled ? pushRegister() : pushUnregister()).catch(() => {});
  }, [phone, enabled, ready]);

  const follow = useRef(onTap);
  follow.current = onTap;
  useEffect(() => {
    if (!phone || !ready) return;
    const take = () =>
      void pushTakeTap()
        .then((tap) => tap && follow.current(tap))
        .catch(() => {});
    // The tap that opened the app came before the page could hear of it.
    take();
    const heard = onPushTap(take);
    return () => void heard.then((stop) => stop());
  }, [phone, ready]);

  return phone && registered;
}
