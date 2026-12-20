import type { BootPhase } from "../boot/useBoot";
import type { DockerProbe } from "../ipc";
import { moveServer, openExternal, places, type PairedServer } from "../ipc";
import { connectedServer, onPhone, TAILSCALE_HINT, throughTailscale } from "../connection";
import "./BootScreen.css";
import { BrandMark } from "./BrandMark";
import { useEffect, useState } from "react";
import { ConnectForm } from "./StartChoice";
import { showPlace, usePlaceName } from "./PlaceSwitch";

/** How long connecting to a server may take before the ways out show. */
const SLOW_CONNECT_MS = 5000;

/** The other places to open when a server does not answer: the other paired
 * servers, and on a computer, the computer itself. */
function WaysOut() {
  const [others, setOthers] = useState<PairedServer[]>([]);
  const [shown, setShown] = useState<PairedServer | null>(null);
  const [problem, setProblem] = useState("");
  const [trying, setTrying] = useState(false);
  useEffect(() => {
    void places()
      .then((known) => {
        setOthers(known.servers.filter((server) => server.fingerprint !== known.active));
        setShown(known.servers.find((server) => server.fingerprint === known.active) ?? null);
      })
      .catch(() => {});
  }, []);
  const before = shown && shown.previous_address !== shown.address ? shown.previous_address : null;
  return (
    <>
      {/* The address it had before it moved, such as the one at home when
          Tailscale is off: used from now on if the server answers there. */}
      {shown && before && (
        <button
          disabled={trying}
          onClick={() => {
            setTrying(true);
            setProblem("");
            void moveServer(shown.fingerprint, before)
              .then(() => window.location.reload())
              .catch(() => {
                setTrying(false);
                setProblem(`It does not answer at ${before} either.`);
              });
          }}
        >
          {trying ? "Trying…" : `Try its earlier address (${before})`}
        </button>
      )}
      {others.map((server) => (
        <button key={server.fingerprint} onClick={() => void showPlace(server.fingerprint)}>
          Open {server.name}
        </button>
      ))}
      {!onPhone() && (
        <button onClick={() => void showPlace(null)}>Use this computer instead</button>
      )}
      {problem && <p className="boot__detail boot__ways-problem">{problem}</p>}
    </>
  );
}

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
  // A server that takes its time (asleep, or Tailscale off on either end)
  // must not hold the user on a splash with nothing to press.
  // Only while it has not answered at all: once it has, the splash is its
  // services starting, or the held welcome of a healthy start.
  const waiting = phase === "probing";
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!waiting) return;
    const timer = setTimeout(() => setSlow(true), SLOW_CONNECT_MS);
    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [waiting]);
  const name = usePlaceName();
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
                {server && <WaysOut />}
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
              {server && waiting && slow && (
                <>
                  <p className="boot__detail">
                    {name} is taking a while to answer.
                    {throughTailscale(server) ? ` ${TAILSCALE_HINT}` : ""}
                  </p>
                  <div className="boot__actions">
                    <WaysOut />
                  </div>
                </>
              )}
            </div>
          )}
        </div>
      </div>
    </main>
  );
}
