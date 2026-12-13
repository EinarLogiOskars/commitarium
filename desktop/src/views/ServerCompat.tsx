import { useCallback, useEffect, useRef, useState } from "react";
import { connectedServer } from "../connection";
import {
  compatProblem,
  SERVER_UPDATED,
  serverUpdateSettled,
  type CompatProblem,
  type ServerUpdateStarted,
} from "../compat";
import { listAttention } from "../api/attention";
import { hostUpdate, hostVersion, installHostUpdate } from "../ipc";

/** How often the app asks again after a failed check, or while the server
 * updates itself. */
const RECHECK_MS = 15_000;

const WORK_RUNNING = "Work orders are running on the server. Update it once they finish.";

/**
 * Whether this app can work with the server it shows. Checked when the
 * window opens on a server, which is what connecting, pairing and switching
 * do (each reloads the window), again when the server becomes reachable, and
 * every 15 seconds while a check fails or the server updates.
 */
export function useServerCompat(reachable: boolean) {
  const [problem, setProblem] = useState<CompatProblem | null>(null);
  const [failed, setFailed] = useState(false);
  // When the server update started, and from which version.
  const [started, setStarted] = useState<ServerUpdateStarted | null>(null);
  const [serverUpdate, setServerUpdate] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The last version the server answered with, for when an update starts.
  const version = useRef<string | null>(null);

  const check = useCallback(() => {
    if (!connectedServer()) return;
    void hostVersion()
      .then(async (answer) => {
        setFailed(false);
        version.current = answer.version;
        const found = compatProblem(answer);
        setProblem(found);
        setStarted((s) => (s && !serverUpdateSettled(s, answer.version, Date.now()) ? s : null));
        if (found?.update === "server") {
          setServerUpdate(
            await hostUpdate().then(
              (update) => update.available,
              () => false,
            ),
          );
        }
      })
      // A server that does not answer is the boot screen's to say; ask again.
      .catch(() => setFailed(true));
  }, []);

  useEffect(check, [check]);
  // A server that was not reachable at first (Tailscale after waking) is
  // asked again once it is.
  useEffect(() => {
    if (reachable) check();
  }, [reachable, check]);

  useEffect(() => {
    const begun = () => setStarted({ version: version.current, at: Date.now() });
    window.addEventListener(SERVER_UPDATED, begun);
    return () => window.removeEventListener(SERVER_UPDATED, begun);
  }, []);

  const retrying = failed || started !== null;
  useEffect(() => {
    if (!retrying) return;
    const id = setInterval(check, RECHECK_MS);
    return () => clearInterval(id);
  }, [retrying, check]);

  /** Installs the server's update, unless work orders are running there. */
  const install = useCallback(async () => {
    setInstalling(true);
    setError(null);
    try {
      // The coordinator may be the part that does not work with this app:
      // then the host's own check decides.
      const running = await listAttention().then(
        (attention) => attention.running.length,
        () => 0,
      );
      if (running > 0) {
        setError(WORK_RUNNING);
      } else {
        await installHostUpdate();
        window.dispatchEvent(new Event(SERVER_UPDATED));
      }
    } catch (e) {
      setError(String(e));
    }
    setInstalling(false);
  }, []);

  return {
    problem,
    updating: started !== null,
    serverUpdate,
    installing,
    error,
    install,
  };
}

export type ServerCompat = ReturnType<typeof useServerCompat>;

/**
 * Says which side needs an update, with the one thing to do about it: update
 * the server when it has an update, or the app when one is out.
 */
export function ServerCompatBanner({
  compat,
  appUpdate = false,
  onUpdateApp,
}: {
  compat: ServerCompat;
  /** Whether an update for this app is out. */
  appUpdate?: boolean;
  onUpdateApp?: () => void;
}) {
  const { problem, updating, serverUpdate, installing, error, install } = compat;
  if (!problem) return null;

  let action = null;
  if (updating) {
    action = <span className="muted">Updating the server…</span>;
  } else if (problem.update === "server" && serverUpdate) {
    action = (
      <button className="ghost" disabled={installing} onClick={() => void install()}>
        {installing ? "Starting…" : "Update server"}
      </button>
    );
  } else if (problem.update === "app" && appUpdate && onUpdateApp) {
    action = (
      <button className="ghost" onClick={onUpdateApp}>
        Update app
      </button>
    );
  }

  return (
    <div className="banner banner--error coordinator-banner" role="alert">
      <span>{error ?? problem.message}</span>
      {action}
    </div>
  );
}
