import type { BootPhase } from "../boot/useBoot";
import type { DockerProbe } from "../ipc";
import { openExternal, chooseThisComputer } from "../ipc";
import { connectedServer, onPhone, TAILSCALE_HINT, throughTailscale } from "../connection";
import "./BootScreen.css";
import { BrandMark } from "./BrandMark";
import { useState } from "react";
import { ConnectForm } from "./StartChoice";

/**
 * Full-screen startup splash in the app's Geist look: a centred mark and
 * wordmark over a thin progress bar. Docker and stack failures swap the
 * progress for an actionable retry.
 */
export function BootScreen({
  phase,
  detail,
  probe,
  progress,
  onRetry,
  onLaunchDocker,
}: {
  phase: BootPhase;
  detail: string;
  probe: DockerProbe | null;
  progress: number;
  onRetry: () => void;
  onLaunchDocker: () => void;
}) {
  // A phone has no computer to fall back to; it can pair again, as with a
  // new device key or a server set up anew.
  const [pairing, setPairing] = useState(false);
  const dockerDown = phase === "docker-down";
  const failed = phase === "failed";
  const needsAction = dockerDown || failed;

  const server = connectedServer();
  const actionMessage = (() => {
    if (server) {
      if (!probe)
        return `Commitarium can't reach your server at ${server}.${
          // Said once: the error below may carry it already.
          throughTailscale(server) && !detail.includes(TAILSCALE_HINT) ? ` ${TAILSCALE_HINT}` : ""
        }`;
      return failed
        ? "Your server couldn't start its services."
        : "Docker isn't running on your server. Start it there, then re-check.";
    }
    if (failed) return "Commitarium couldn't start its local services.";
    if (probe && !probe.docker_installed) {
      return "Docker isn't installed. Install Docker Desktop to run Commitarium.";
    }
    if (probe && !probe.docker_running) {
      return "Docker isn't running. Start Docker Desktop, then re-check.";
    }
    return "Docker Compose isn't available. Update Docker Desktop, then re-check.";
  })();

  return (
    <main className="boot">
      <div className="boot__band">
        <div className="boot__inner">
          <BrandMark size={34} className="boot__mark" />
          <h1 className="boot__title">Commitarium</h1>

          {needsAction ? (
            <div className="boot__status">
              <p className="boot__message">{actionMessage}</p>
              {detail && (
                <p className={`boot__detail${needsAction ? " boot__detail--error" : ""}`}>
                  {detail}
                </p>
              )}
              {pairing && <ConnectForm phone />}
              <div className="boot__actions">
                {server && onPhone() && !pairing && (
                  <button onClick={() => setPairing(true)}>Pair again</button>
                )}
                {server && !onPhone() && (
                  <button
                    onClick={() => void chooseThisComputer().then(() => window.location.reload())}
                  >
                    Use this computer instead
                  </button>
                )}
                {!server && probe?.docker_launchable && !probe.docker_running && (
                  <button className="primary" onClick={onLaunchDocker}>
                    Launch Docker
                  </button>
                )}
                <button
                  className={
                    !server && probe?.docker_launchable && !probe.docker_running
                      ? undefined
                      : "primary"
                  }
                  onClick={onRetry}
                >
                  Re-check
                </button>
                {!server && probe && !probe.docker_installed && (
                  <button onClick={() => void openExternal(probe.install_url)}>
                    Install Docker
                  </button>
                )}
              </div>
            </div>
          ) : (
            <div className="boot__status">
              <div
                className="boot__bar"
                role="progressbar"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={Math.round(progress)}
              >
                <div className="boot__bar-fill" style={{ width: `${progress}%` }} />
              </div>
              <p className="boot__detail">{detail}</p>
            </div>
          )}
        </div>
      </div>
    </main>
  );
}
