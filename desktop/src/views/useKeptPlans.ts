import { useCallback, useEffect, useState } from "react";
import type { KeptPlans } from "../api/types";
import { listPlans } from "../api/vision";
import { ASSISTANT_CHANGED, WORK_CHANGED } from "./chatEvents";

const POLL_MS = 10_000;

/** The plans and research a project keeps (ADR-043), which it may have
 * before it has a vision; undefined until read. They are read again every
 * few seconds and whenever Mayka or the work changes something: she writes
 * a plan in a reply, and research lands when its helper finishes. */
export function useKeptPlans(projectId: string): {
  kept: KeptPlans | undefined;
  reload: () => void;
} {
  const [read, setRead] = useState<{ projectId: string; kept: KeptPlans } | null>(null);
  const reload = useCallback(() => {
    listPlans(projectId)
      .then((kept) => setRead({ projectId, kept }))
      .catch(() => undefined);
  }, [projectId]);
  useEffect(() => {
    reload();
    const timer = setInterval(reload, POLL_MS);
    window.addEventListener(WORK_CHANGED, reload);
    window.addEventListener(ASSISTANT_CHANGED, reload);
    return () => {
      clearInterval(timer);
      window.removeEventListener(WORK_CHANGED, reload);
      window.removeEventListener(ASSISTANT_CHANGED, reload);
    };
  }, [reload]);
  return { kept: read?.projectId === projectId ? read.kept : undefined, reload };
}
