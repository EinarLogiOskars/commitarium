import { useCallback, useEffect, useState } from "react";
import {
  dockerProbe,
  launchDockerDesktop,
  onStackProgress,
  stackStart,
  stackState,
  stackStatus,
  type DockerProbe,
  type ServiceStatus,
} from "../ipc";
import { connectedServer, onPhone } from "../connection";

export type BootPhase =
  "probing" | "launching-docker" | "starting" | "finishing" | "docker-down" | "failed" | "ready";

// Minimum time the loading screen stays up on a healthy start, so a fast boot
// doesn't flash the detailed splash. Measured from boot start, so a slow start
// (pulling images / waiting for the coordinator) simply overruns it.
const MIN_VISIBLE_MS = 6000;
// After everything is up, hold the full bar this long so the snap-to-100% is
// actually seen before we hand off to the workspace.
const FINISH_HOLD_MS = 1000;
// How often we re-check Docker while Docker Desktop is coming up.
const POLL_MS = 1500;
const DOCKER_START_TIMEOUT_MS = 120_000;
const PROGRESS_TICK_MS = 80;
const FINISH_MESSAGE = "Ready — opening Commitarium…";
const CHECKING = () => (connectedServer() ? "Connecting to your server…" : "Checking Docker…");

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

const CORE_SERVICES = ["coordinator", "forgejo", "simulated-codex-worker"];

export function coreServicesUp(statuses: ServiceStatus[]): boolean {
  return CORE_SERVICES.every((name) =>
    statuses.some((status) => status.service === name && status.state === "running"),
  );
}

// Set just before the window reloads for a switch (PlaceSwitch.tsx). The side
// switched to is usually up already, so its checks pass at once and the splash
// is not held: a switch should feel like one.
const SWITCHED_KEY = "commitarium.switched";

export function markSwitched() {
  try {
    sessionStorage.setItem(SWITCHED_KEY, "1");
  } catch {
    // Without storage a switch shows the full splash.
  }
}

function takeSwitched(): boolean {
  try {
    const switched = sessionStorage.getItem(SWITCHED_KEY) === "1";
    sessionStorage.removeItem(SWITCHED_KEY);
    return switched;
  } catch {
    return false;
  }
}

/**
 * Startup gate: probe Docker, bring the stack up if needed, and hold a loading
 * screen until every core service is ready. Missing Docker and failed stack
 * startup each become an actionable status view rather than an endless wait.
 */
export function useBoot() {
  const [phase, setPhase] = useState<BootPhase>("probing");
  const [detail, setDetail] = useState(CHECKING());
  const [probe, setProbe] = useState<DockerProbe | null>(null);
  const [progress, setProgress] = useState(0);
  const [warning, setWarning] = useState<string | null>(null);
  const [request, setRequest] = useState({ id: 0, launchDocker: false });

  // Re-run the whole sequence (used by the docker-down "Re-check" button).
  const retry = useCallback(() => {
    setRequest((current) => ({ id: current.id + 1, launchDocker: false }));
  }, []);

  const launchDocker = useCallback(() => {
    setPhase("launching-docker");
    setDetail("Opening Docker Desktop…");
    setRequest((current) => ({ id: current.id + 1, launchDocker: true }));
  }, []);

  const [switched] = useState(takeSwitched);

  useEffect(() => {
    let cancelled = false;
    const startedAt = Date.now();
    // A phone opens straight in, like its other apps: no held splash.
    const quick = switched || onPhone();
    const minVisible = quick ? 0 : MIN_VISIBLE_MS;
    const finishHold = quick ? 0 : FINISH_HOLD_MS;
    let progressCap = 8;
    setProgress(0);

    // Each real startup stage advances the floor and raises a bounded cap. The
    // bar eases toward that cap while the underlying operation is in flight,
    // then the next observed milestone moves it forward without ever resetting.
    const advanceProgress = (floor: number, cap: number) => {
      progressCap = cap;
      setProgress((current) => Math.max(current, floor));
    };
    const creep = setInterval(() => {
      if (cancelled) return;
      setProgress((current) => {
        if (current >= progressCap) return current;
        return Math.min(progressCap, current + Math.max(0.08, (progressCap - current) * 0.025));
      });
    }, PROGRESS_TICK_MS);

    const holdMinVisible = async () => {
      const remaining = minVisible - (Date.now() - startedAt);
      if (remaining > 0) await wait(remaining);
    };

    const run = async () => {
      // A side switched to is usually running already: if its services are
      // up, there is nothing to start or show.
      if (switched && request.id === 0) {
        const up = await stackStatus()
          .then(coreServicesUp)
          .catch(() => false);
        if (cancelled) return;
        if (up) {
          clearInterval(creep);
          setPhase("ready");
          return;
        }
      }
      if (request.launchDocker) {
        setPhase("launching-docker");
        setDetail("Opening Docker Desktop…");
        advanceProgress(2, 28);
      } else {
        setPhase("probing");
        setDetail(CHECKING());
        advanceProgress(1, 8);
      }

      let p: DockerProbe;
      try {
        p = await dockerProbe();
      } catch (e) {
        if (cancelled) return;
        clearInterval(creep);
        setProbe(null);
        setDetail(String(e));
        setPhase("docker-down");
        return;
      }
      if (cancelled) return;
      setProbe(p);

      if (request.launchDocker && (!p.docker_running || !p.compose_available)) {
        setPhase("launching-docker");
        setDetail("Opening Docker Desktop…");
        advanceProgress(8, 28);
        try {
          await launchDockerDesktop();
        } catch (e) {
          if (cancelled) return;
          clearInterval(creep);
          setDetail(String(e));
          setPhase("docker-down");
          return;
        }

        setDetail("Waiting for Docker Desktop to finish starting…");
        const dockerDeadline = Date.now() + DOCKER_START_TIMEOUT_MS;
        while (!cancelled && Date.now() < dockerDeadline) {
          await wait(POLL_MS);
          p = await dockerProbe();
          setProbe(p);
          if (p.docker_running && p.compose_available) break;
        }
        if (cancelled) return;
        if (!p.docker_running || !p.compose_available) {
          clearInterval(creep);
          setDetail("Docker Desktop did not become ready in time. Check Docker, then re-check.");
          setPhase("docker-down");
          return;
        }
      }

      if (!p.docker_running || !p.compose_available) {
        clearInterval(creep);
        setDetail(""); // not an error, just not up — the view explains it
        setPhase("docker-down");
        return;
      }

      // Docker is up. A server starts its own stack, and keeps trying: the app
      // waits for it, or shows the server's own error.
      setPhase("starting");
      advanceProgress(30, 96);
      if (connectedServer()) {
        setDetail("Your server is starting…");
        for (;;) {
          let state: Awaited<ReturnType<typeof stackState>> | null = null;
          try {
            state = await stackState();
          } catch {
            // The server's host may be restarting: look again.
          }
          if (cancelled) return;
          if (state?.state === "ready") break;
          if (state?.state === "failed") {
            clearInterval(creep);
            setDetail(state.error);
            setPhase("failed");
            return;
          }
          await wait(POLL_MS);
          if (cancelled) return;
        }
      } else {
        // On this computer, reconcile every core service and provider worker
        // on each launch; this is idempotent. The host reports its steps and
        // answers once the stack is ready.
        setDetail("Pulling images and starting local services…");
        const stopListening = onStackProgress((step) => {
          if (!cancelled) setDetail(step);
        });
        try {
          setWarning(await stackStart());
        } catch (e) {
          if (cancelled) return;
          clearInterval(creep);
          setDetail(String(e));
          setPhase("failed");
          return;
        } finally {
          void stopListening.then((stop) => stop());
        }
      }
      if (cancelled) return;

      await holdMinVisible();
      if (cancelled) return;

      // Snap the bar full and hold it briefly so the completion is seen before
      // the workspace takes over.
      clearInterval(creep);
      setProgress(100);
      setDetail(FINISH_MESSAGE);
      setPhase("finishing");
      await wait(finishHold);
      if (cancelled) return;
      setPhase("ready");
    };

    void run();
    return () => {
      cancelled = true;
      clearInterval(creep);
    };
  }, [request, switched]);

  return { phase, detail, probe, progress, warning, retry, launchDocker, switched };
}
