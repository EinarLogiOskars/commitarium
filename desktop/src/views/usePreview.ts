import { useCallback, useEffect, useRef, useState } from "react";
import {
  getPreviewStatus,
  onPreviewStatusChanged,
  openAppWindow,
  openExternal,
  resetPreviewData,
  startPreview,
  stopPreview,
  type PreviewState,
  type PreviewStatus,
} from "../ipc";

export const PREVIEW_STATE: Record<
  PreviewState,
  { label: string; tone: "ok" | "warn" | "bad" | "muted"; pulse?: boolean }
> = {
  starting: { label: "Starting…", tone: "warn", pulse: true },
  running: { label: "Running", tone: "ok" },
  failed: { label: "Failed", tone: "bad" },
  stopped: { label: "Not running", tone: "muted" },
};

export type PreviewHandle = ReturnType<typeof usePreview>;

/** Whether a preview is at rest because it was stopped. Starting one reports
 * "stopped" too, on the way (the window's first start, or the old preview
 * going down), and a start that threw has its own failure to show. */
export const isStopped = (s: PreviewStatus | null, starting: boolean, error: string | null) =>
  s?.state === "stopped" && !starting && !error;

/** Whether the project is an API: it runs and other projects call it, but it
 * has no page to open (WORKSPACE_NETWORK_PLAN.md, step 2). */
export const hasNoPage = (s: { page?: boolean } | null | undefined) => s?.page === false;

/** What stands where "Open" would be, for an API that runs. */
export const NO_PAGE = "Running. Nothing to open: this project is an API.";

/** The URL a preview opens in the browser: the `open` process, else the
 * first; none for an API. */
export const primaryUrl = (s: PreviewStatus | null) =>
  hasNoPage(s) ? null : (s?.urls.find((u) => u.open)?.url ?? s?.urls[0]?.url ?? null);

/** One project's preview: live status from the backend, plus start/stop. A
 * user-started preview opens once it's running (the port changes on every
 * start, so restarts open again too): an app in its own preview window, any other
 * project in the browser. */
export function usePreview(projectId: string, featureId?: string, appName?: string) {
  const [status, setStatus] = useState<PreviewStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const openWhenRunning = useRef(false);

  useEffect(() => {
    let live = true;
    setStatus(null);
    setError(null);
    openWhenRunning.current = false;
    getPreviewStatus(projectId, featureId).then(
      (s) => live && setStatus(s),
      () => {
        /* no preview backend yet — show as not running */
      },
    );
    const unlisten = onPreviewStatusChanged((s) => {
      // A deployment shares the event, not the preview.
      if (s.target.kind === "deployment") return;
      const sessionId = s.target.kind === "session" ? s.target.feature_id : undefined;
      if (live && s.projectId === projectId && sessionId === featureId) setStatus(s);
    });
    return () => {
      live = false;
      void unlisten.then((u) => u());
    };
  }, [projectId, featureId]);

  useEffect(() => {
    if (status?.state === "running" && openWhenRunning.current) {
      openWhenRunning.current = false;
      const url = primaryUrl(status);
      if (hasNoPage(status)) return;
      if (appName && !featureId)
        void openAppWindow(projectId, appName, { preview: true }).catch(() => {});
      else if (url) void openExternal(url);
    } else if (status?.state === "failed") {
      // Not "stopped": starting again first stops the old preview, and that
      // event must not cancel opening the new one. stop() clears it itself.
      openWhenRunning.current = false;
    }
  }, [status, appName, featureId, projectId]);

  const start = useCallback(async () => {
    setError(null);
    openWhenRunning.current = true;
    try {
      setStatus(
        await startPreview(
          projectId,
          featureId ? { kind: "session", feature_id: featureId } : { kind: "canonical" },
        ),
      );
    } catch (e) {
      openWhenRunning.current = false;
      setError(String(e));
    }
  }, [projectId, featureId]);

  const stop = useCallback(async () => {
    setError(null);
    openWhenRunning.current = false;
    try {
      await stopPreview(projectId, featureId);
    } catch (e) {
      setError(String(e));
    }
  }, [projectId, featureId]);

  const resetData = useCallback(async () => {
    setError(null);
    openWhenRunning.current = false;
    try {
      await resetPreviewData(projectId);
    } catch (e) {
      setError(String(e));
    }
  }, [projectId]);

  return { status, error, start, stop, resetData };
}
