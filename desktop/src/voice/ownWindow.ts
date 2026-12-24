import { useCallback, useEffect, useRef, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import { emitTo, listen } from "@tauri-apps/api/event";
import { getCurrentWindow } from "@tauri-apps/api/window";
import { onPhone } from "../connection";
import { herVoice, myVoice } from "./level";
import type { CallDeed, CallFocus, CallMap } from "./callMap";
import type { Call, CallState } from "./useCall";

// A call in a small window of its own, on a computer, so the app stays free
// while it goes on (src-tauri/src/call_window.rs). The call stays in the
// main window; that window tells this one what to show, and hears back what
// was pressed.

/** What the call's window shows. */
export interface CallShown {
  state: CallState;
  hearing: string;
  waiting: number;
  /** The project she is on, and the one the call is about if it is one. */
  focus: CallFocus | null;
  /** The projects her words name, lit where they are. */
  lit?: string[];
  only?: string;
}

/** How loud both voices are, told twenty times a second while they sound. */
export interface CallLevels {
  hers: number | null;
  mine: number | null;
}

/** From the main window to the call's. */
export const SHOWN = "call-shown";
export const LEVELS = "call-levels";
/** What the picture draws around her (CallMap): told when it changes, not
 * with every word heard. */
export const MAP = "call-map";
/** A press from the call's window did not go through: why, in words. */
export const FAILED = "call-deed-failed";
/** From the call's window (and its closing) to the main one: "ready",
 * "end", "app", "back", "mute", "standby", "closed", or "open:" and the
 * project to open in the app (then a space and one of its work orders, to
 * open that). */
export const PRESSED = "call-window";

/** How fresh a loudness must be to be worth telling. */
const FRESH_MS = 300;

/**
 * The call's own window, as the chat holding the call uses it: whether there
 * can be one, whether it is open, and opening and closing it.
 */
export function useCallWindow(
  call: Call,
  map: CallMap,
  focus: CallFocus | null,
  lit: string[],
  only: string | undefined,
  waiting: number,
  /** What waits for the user was asked for from the call's window. */
  onWaiting?: () => void,
  /** A project, or one of its work orders, was asked for from the call's
   * window. */
  onOpen?: (project: string, order?: string) => void,
  /** Something was settled from the call's window: done here. */
  onDeed?: (deed: CallDeed) => Promise<void>,
) {
  const can = isTauri() && !onPhone();
  const [on, setOn] = useState(false);
  const calling = call.state !== "off";
  const told: CallShown = { state: call.state, hearing: call.hearing, waiting, focus, lit, only };
  const shown = useRef(told);
  shown.current = told;
  const mapNow = useRef(map);
  mapNow.current = map;
  const openAsked = useRef(onOpen);
  openAsked.current = onOpen;
  const end = useRef(call.end);
  end.current = call.end;
  const muteNow = useRef(() => {});
  muteNow.current = () => call.mute?.(call.state !== "muted");
  const standByNow = useRef(() => {});
  standByNow.current = () => call.standBy?.();
  const waitingAsked = useRef(onWaiting);
  waitingAsked.current = onWaiting;
  const deedAsked = useRef(onDeed);
  deedAsked.current = onDeed;

  const close = useCallback(() => {
    setOn(false);
    void invoke("call_window_close").catch(() => {});
  }, []);
  const callingNow = useRef(calling);
  callingNow.current = calling;
  const open = useCallback(() => {
    setOn(true);
    void invoke("call_window_open").then(
      // The call ended while the window was being made.
      () => callingNow.current || invoke("call_window_close"),
      () => setOn(false),
    );
  }, []);
  // The chat holding the call left the screen, and the call with it: the
  // window does not stay behind.
  const onNow = useRef(on);
  onNow.current = on;
  useEffect(
    () => () => {
      if (onNow.current) void invoke("call_window_close").catch(() => {});
    },
    [],
  );

  // The call ended: its window goes with it.
  useEffect(() => {
    if (!calling && on) close();
  }, [calling, on, close]);

  // What the window shows, as it changes.
  useEffect(() => {
    if (on) void emitTo("call", SHOWN, shown.current).catch(() => {});
  }, [on, call.state, call.hearing, waiting, only, focus?.project, focus?.mode, lit]);
  useEffect(() => {
    if (on) void emitTo("call", MAP, map).catch(() => {});
  }, [on, map]);

  useEffect(() => {
    if (!on) return;
    const levels = setInterval(() => {
      const now = performance.now();
      const hers = now - herVoice.at < FRESH_MS ? herVoice.level : null;
      const mine = now - myVoice.at < FRESH_MS ? myVoice.level : null;
      if (hers !== null || mine !== null)
        void emitTo("call", LEVELS, { hers, mine } satisfies CallLevels).catch(() => {});
    }, 50);
    const heard = listen<string>(PRESSED, (event) => {
      if (event.payload === "ready") {
        void emitTo("call", SHOWN, shown.current).catch(() => {});
        void emitTo("call", MAP, mapNow.current).catch(() => {});
      } else if (event.payload === "end") end.current();
      else if (event.payload === "closed") setOn(false);
      else if (event.payload === "back") close();
      else if (event.payload === "mute") muteNow.current();
      else if (event.payload === "standby") standByNow.current();
      else if (event.payload.startsWith("deed:")) {
        try {
          const deed = JSON.parse(event.payload.slice("deed:".length)) as CallDeed;
          void deedAsked.current?.(deed).then(
            () => emitTo("call", FAILED, "").catch(() => {}),
            (e: unknown) =>
              emitTo("call", FAILED, e instanceof Error ? e.message : String(e)).catch(() => {}),
          );
        } catch {
          // Not a deed this version knows.
        }
      } else if (event.payload === "app" || event.payload.startsWith("open:")) {
        const main = getCurrentWindow();
        void main.unminimize().catch(() => {});
        void main.setFocus().catch(() => {});
        if (event.payload === "app") waitingAsked.current?.();
        else {
          const [project, order] = event.payload.slice("open:".length).split(" ");
          openAsked.current?.(project, order || undefined);
        }
      }
    });
    return () => {
      clearInterval(levels);
      void heard.then((stop) => stop());
    };
  }, [on, close]);

  return { can, on, open, close };
}
