import { useEffect, useRef, useState } from "react";
import {
  onPushRegistered,
  onPushTap,
  places,
  pushOnScreen,
  pushPeekTap,
  pushRegister,
  pushRegistered,
  pushTakeTap,
  pushUnregister,
  type PushTap,
} from "../ipc";
import { showPlace } from "../views/PlaceSwitch";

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
  kinds,
  shown,
  onTap,
}: {
  phone: boolean;
  /** The user's opt-in, the same switch as on a computer. */
  enabled: boolean;
  /** Whether the app has opened its server, so a tap has somewhere to go. */
  ready: boolean;
  /** The kinds the user wants, in any form that changes when they do. */
  kinds: string;
  /** What is on screen: work orders by id, chats as `scope/chat`. */
  shown: string[];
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
    // Asked again when the kinds change: the server is told which to send.
  }, [phone, enabled, ready, kinds]);

  const follow = useRef(onTap);
  follow.current = onTap;
  useEffect(() => {
    if (!phone || !ready) return;
    const take = () => void followTap(follow.current).catch(() => {});
    // The tap that opened the app came before the page could hear of it.
    take();
    const heard = onPushTap(take);
    return () => void heard.then((stop) => stop());
  }, [phone, ready]);

  // What is on screen gets no push of its own while the app is in front.
  const seen = shown.join("\n");
  useEffect(() => {
    if (!phone || !registered) return;
    const tell = () =>
      void pushOnScreen(document.hidden || !seen ? [] : seen.split("\n")).catch(() => {});
    tell();
    document.addEventListener("visibilitychange", tell);
    return () => document.removeEventListener("visibilitychange", tell);
  }, [phone, registered, seen]);

  return phone && registered;
}

/** Follows the waiting tap. One from another paired server switches to that
 * server first; the window reloads there and the tap is followed then. */
async function followTap(follow: (tap: PushTap) => void) {
  const waiting = await pushPeekTap();
  if (!waiting) return;
  if (waiting.server) {
    const known = await places();
    if (known.active !== waiting.server) {
      if (known.servers.some((server) => server.fingerprint === waiting.server)) {
        return showPlace(waiting.server);
      }
      // From a server this phone no longer knows: nowhere to go.
      await pushTakeTap();
      return;
    }
  }
  const tap = await pushTakeTap();
  if (tap) follow(tap);
}
