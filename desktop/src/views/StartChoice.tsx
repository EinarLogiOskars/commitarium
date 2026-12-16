import { useEffect, useState } from "react";
import { getCurrent, onOpenUrl } from "@tauri-apps/plugin-deep-link";
import { connectToServer, chooseThisComputer } from "../ipc";
import "./BootScreen.css";
import { BrandMark } from "./BrandMark";

export const INSTALL_COMMAND =
  "curl -fsSL https://github.com/EinarLogiOskars/commitarium/releases/latest/download/install-host.sh | sudo sh";

/** Pairs with a server from the line its install or `pair` command printed. */
/** `phone` asks for the device's name and fills the line from a scanned
 * commitarium:// link (MOBILE_APP_PLAN.md, M2). */
const SCHEME = "commitarium://";
const SCHEME_PREFIX = /^commitarium:\/\//i;

// A first name for the phone, which the user can change before pairing.
const PHONE_NAME = /Android/i.test(navigator.userAgent) ? "Android phone" : "iPhone";

export function ConnectForm({ phone = false }: { phone?: boolean } = {}) {
  const [line, setLine] = useState("");
  const [name, setName] = useState(PHONE_NAME);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const connect = async () => {
    setBusy(true);
    setError(null);
    try {
      await connectToServer(line, phone ? name : undefined);
      // The app keeps the link that opened it until it quits; once used, a
      // later pairing screen must not fill it in again.
      sessionStorage.setItem(USED_LINE, line.trim());
      window.location.reload();
    } catch (e) {
      setError(String(e));
      setBusy(false);
    }
  };

  useEffect(() => {
    if (!phone) return;
    // The Camera opens the app with the line; it may have opened it cold.
    let stop: (() => void) | undefined;
    let gone = false;
    void getCurrent()
      .then((urls) => {
        const found = urls?.find(isPairingLine);
        if (found && !gone && found !== sessionStorage.getItem(USED_LINE)) setLine(found);
      })
      .catch(() => {});
    void onOpenUrl((urls) => {
      const found = urls.find(isPairingLine);
      if (found) setLine(found);
    }).then((unlisten) => {
      if (gone) unlisten();
      else stop = unlisten;
    });
    return () => {
      gone = true;
      stop?.();
    };
  }, [phone]);

  return (
    <>
      <p className="boot__message">
        {phone
          ? "Scan the code your server shows with the Camera, or paste its line."
          : "Paste the line your server printed."}
      </p>
      {/* The scheme is always the same, so it is shown, not typed; a pasted
          whole line loses its own, in any case a keyboard gave it. */}
      <label className="pairline">
        <span className="pairline__scheme">{SCHEME}</span>
        <input
          aria-label="Pairing line"
          placeholder="address#code"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          value={line.trim().replace(SCHEME_PREFIX, "")}
          onChange={(e) => {
            const rest = e.target.value.trim().replace(SCHEME_PREFIX, "");
            setLine(rest ? SCHEME + rest : "");
          }}
        />
      </label>
      {phone && (
        <input
          aria-label="This phone's name"
          placeholder={PHONE_NAME}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      )}
      {error && <p className="boot__detail boot__detail--error">{error}</p>}
      <div className="boot__actions">
        <button className="primary" disabled={busy || !line.trim()} onClick={() => void connect()}>
          {busy ? "Connecting…" : "Connect"}
        </button>
      </div>
      <p className="boot__detail">No server set up yet? Run this on it:</p>
      <code className="boot__detail boot__command">{INSTALL_COMMAND}</code>
    </>
  );
}

/** A first launch: where Commitarium runs. */
export function StartChoice({ onLocal }: { onLocal: () => void }) {
  const [connecting, setConnecting] = useState(false);

  return (
    <main className="boot">
      <div className="boot__band">
        <div className="boot__inner">
          <BrandMark size={34} className="boot__mark" />
          <h1 className="boot__title">Commitarium</h1>
          <div className="boot__status">
            {connecting ? (
              <ConnectForm />
            ) : (
              <>
                <p className="boot__message">Where should Commitarium run?</p>
                <div className="boot__actions">
                  <button
                    className="primary"
                    onClick={() => void chooseThisComputer().then(onLocal)}
                  >
                    Run on this computer
                  </button>
                  <button onClick={() => setConnecting(true)}>Connect to a server</button>
                </div>
              </>
            )}
          </div>
        </div>
      </div>
    </main>
  );
}

/** The phone app with no server yet: it can only pair (MOBILE_APP_PLAN.md). */
export function PhonePairing() {
  return (
    <main className="boot">
      <div className="boot__band">
        <div className="boot__inner">
          <BrandMark size={34} className="boot__mark" />
          <h1 className="boot__title">Commitarium</h1>
          <div className="boot__status">
            <ConnectForm phone />
          </div>
        </div>
      </div>
    </main>
  );
}

const isPairingLine = (url: string) => url.startsWith("commitarium://");
const USED_LINE = "commitarium.usedPairingLine";
