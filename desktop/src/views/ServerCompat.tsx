import { useCallback, useEffect, useState } from "react";
import { connectedServer } from "../connection";
import { compatProblem, SERVER_UPDATED, type CompatProblem } from "../compat";
import { hostUpdate, hostVersion, installHostUpdate } from "../ipc";

/** How often the app asks again while the server updates itself. */
const RECHECK_MS = 15_000;

/**
 * Whether this app can work with the server it shows. Checked when the
 * window opens on a server, which is what connecting, pairing and switching
 * do (each reloads the window), and again while the server updates.
 */
export function useServerCompat() {
  const [problem, setProblem] = useState<CompatProblem | null>(null);
  const [updating, setUpdating] = useState(false);
  // Whether the server has an update to offer, when it is the one to update.
  const [serverUpdate, setServerUpdate] = useState(false);

  const check = useCallback(() => {
    if (!connectedServer()) return;
    void hostVersion()
      .then(async (answer) => {
        const found = compatProblem(answer);
        setProblem(found);
        if (!found) setUpdating(false);
        if (found?.update === "server") {
          setServerUpdate(
            await hostUpdate().then(
              (update) => update.available,
              () => false,
            ),
          );
        }
      })
      // A server that does not answer is the boot screen's to say.
      .catch(() => {});
  }, []);

  useEffect(check, [check]);

  useEffect(() => {
    const started = () => setUpdating(true);
    window.addEventListener(SERVER_UPDATED, started);
    return () => window.removeEventListener(SERVER_UPDATED, started);
  }, []);

  useEffect(() => {
    if (!updating) return;
    const id = setInterval(check, RECHECK_MS);
    return () => clearInterval(id);
  }, [updating, check]);

  return { problem, updating, serverUpdate };
}

/**
 * Says which side needs an update, with the one thing to do about it: update
 * the server when it has an update, or the app when one is out.
 */
export function ServerCompatBanner({
  problem,
  updating,
  serverUpdate,
  running = 0,
  appUpdate = false,
  onUpdateApp,
}: {
  problem: CompatProblem | null;
  updating: boolean;
  /** Whether the server has an update to install. */
  serverUpdate: boolean;
  /** Work orders running now: a server update waits for them. */
  running?: number;
  /** Whether an update for this app is out. */
  appUpdate?: boolean;
  onUpdateApp?: () => void;
}) {
  const [error, setError] = useState<string | null>(null);

  if (!problem) return null;

  const install = async () => {
    setError(null);
    try {
      await installHostUpdate();
      window.dispatchEvent(new Event(SERVER_UPDATED));
    } catch (e) {
      setError(String(e));
    }
  };

  let action = null;
  if (updating) {
    action = <span className="muted">Updating the server…</span>;
  } else if (problem.update === "server" && serverUpdate) {
    action = (
      <button
        className="ghost"
        disabled={running > 0}
        title={running > 0 ? "Waits until work orders finish." : undefined}
        onClick={() => void install()}
      >
        Update server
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
