import { useCallback, useEffect, useRef, useState } from "react";
import { listFeatures, setUpPreview, startPreviewSetup } from "../api/features";
import { ApiError } from "../api/client";
import type { Feature, ServiceEvidence } from "../api/types";

const POLL_MS = 5000;

/** The project's preview setup: the work order setting the preview up, if one
 * runs (Commitarium's background setup or fix, or the project's own setup).
 * Each merges only once Commitarium's preview check showed the app runs
 * (ADR-028). The host does the rest with or without this page: it starts the
 * preview once a setup merges, and reports every failure, which gets an
 * automatic fix until they are used up, and reaches the project's assistant.
 * "Set up preview" (fix) always starts one. */
export function usePreviewSetup(projectId: string) {
  const [active, setActive] = useState<Feature | null>(null);
  const [error, setError] = useState<string | null>(null);
  const previous = useRef<Feature | null>(null);

  const load = useCallback(async () => {
    try {
      const features = await listFeatures(projectId);
      const running = features.find((f) => isPreviewWork(f) && !isDone(f)) ?? null;
      previous.current = running;
      setActive(running);
    } catch {
      /* keep the last state */
    }
  }, [projectId]);

  useEffect(() => {
    previous.current = null;
    setActive(null);
    void load();
    const id = setInterval(() => void load(), POLL_MS);
    return () => clearInterval(id);
  }, [load]);

  const start = useCallback(async () => {
    setError(null);
    try {
      const setup = await startPreviewSetup(projectId);
      if (setup.work_order) {
        previous.current = setup.work_order;
        setActive(setup.work_order);
      }
    } catch (e) {
      setError(e instanceof ApiError ? e.message : String(e));
    }
  }, [projectId]);

  // "Set up preview" on a preview that fails: a checked fix, whatever the
  // automatic fixes did.
  const fix = useCallback(
    async (failed: string, evidence?: ServiceEvidence[]) => {
      setError(null);
      try {
        const setup = await setUpPreview(projectId, failed, evidence);
        if (setup.work_order) {
          previous.current = setup.work_order;
          setActive(setup.work_order);
        }
      } catch (e) {
        setError(e instanceof ApiError ? e.message : String(e));
      }
    },
    [projectId],
  );

  return { active, error, start, fix };
}

export type PreviewSetupHandle = ReturnType<typeof usePreviewSetup>;

function isDone(f: Feature): boolean {
  return f.state === "completed" || f.state === "cancelled";
}

/** Work that sets the preview up: Commitarium's own, or checked (ADR-028). */
export function isPreviewWork(f: Feature): boolean {
  return !!f.background || !!f.preview_check;
}
