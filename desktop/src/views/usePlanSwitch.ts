import { useState } from "react";
import type { Vision } from "../api/types";
import { discardPlanning, pausePlanning, startPlanning } from "../api/vision";
import { ASSISTANT_CHANGED, WORK_CHANGED } from "./chatEvents";
import type { ChatPlanning } from "./planMode";

// Dropping an open plan and picking one up again (ADR-043), shared by the
// plan pinned above the message box and the Plan card. Opening a plan is
// Mayka's, when the user asks for one or the work needs it.

/** Picks the plan up in chat (planning resumes or moves there, with goal
 * seeding a project without a vision) or sets it aside, kept as it is. The
 * project's cards and chats reload. */
export async function switchPlanMode(
  projectId: string,
  goal: string,
  chat: string | undefined,
  on: boolean,
): Promise<Vision> {
  const vision = on ? await startPlanning(projectId, goal, chat) : await pausePlanning(projectId);
  window.dispatchEvent(new Event(WORK_CHANGED));
  window.dispatchEvent(new Event(ASSISTANT_CHANGED));
  return vision;
}

/** Drops the open plan without keeping it: the session's draft,
 * notes, and unbuilt plan changes go, and the vision is as it was before it
 * (null when the session had made it). */
export async function discardPlanMode(projectId: string): Promise<Vision | null> {
  const { vision } = await discardPlanning(projectId);
  window.dispatchEvent(new Event(WORK_CHANGED));
  window.dispatchEvent(new Event(ASSISTANT_CHANGED));
  return vision;
}

/** A chat's hold on its project's plan: toggle picks a plan up here that is
 * set aside or open in another chat, or, while it is open here, asks how to
 * drop it (stopping: set it aside, discard it, or cancel; StopPlanDialog
 * asks it). Each answers whether it worked; an error shows through onError,
 * or in error without one. */
export function usePlanSwitch(
  projectId: string,
  goal: string,
  chat: string | undefined,
  planning: ChatPlanning,
  options: {
    onChanged?: (vision: Vision | null) => void;
    onError?: (message: string) => void;
  } = {},
) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Turning it off asks first how to stop.
  const [stopping, setStopping] = useState(false);
  const on = planning.kind === "here";
  const run = async (change: () => Promise<Vision | null>): Promise<boolean> => {
    setBusy(true);
    setError(null);
    try {
      options.onChanged?.(await change());
      return true;
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      if (options.onError) options.onError(message);
      else setError(message);
      return false;
    } finally {
      setBusy(false);
    }
  };
  const turnOn = () => run(() => switchPlanMode(projectId, goal, chat, true));
  const stop = async (change: () => Promise<Vision | null>) => {
    const done = await run(change);
    if (done) setStopping(false);
    return done;
  };
  return {
    on,
    busy,
    error,
    stopping,
    toggle: (): Promise<boolean> => {
      if (!on) return turnOn();
      setError(null);
      setStopping(true);
      return Promise.resolve(true);
    },
    /** Stop, with the plan kept as it is for next time (paused). */
    keep: () => stop(() => switchPlanMode(projectId, goal, chat, false)),
    /** Stop, dropping this session's unbuilt plan. */
    discard: () => stop(() => discardPlanMode(projectId)),
    cancel: () => setStopping(false),
  };
}
