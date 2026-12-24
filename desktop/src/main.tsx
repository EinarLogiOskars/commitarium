import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import { AppChat, AppChatLayer, AppWindow } from "./views/AppWindow";
import { CallWindow } from "./voice/CallWindow";
import { PhonePairing, StartChoice } from "./views/StartChoice";
import { askCoordinatorToken, connectBridge } from "./api/client";
import { setPhone, setServer } from "./connection";
import { bridgeConnection, connectionMode, coordinatorConnection } from "./ipc";
import { applyTheme, readTheme, saveTheme } from "./settings/theme";

// A phone's app page is served from another origin than Commitarium's own,
// with a storage of its own: the theme comes in its address and is kept
// there, for the page to open the next one with.
const askedTheme = new URLSearchParams(window.location.search).get("theme");
if (
  window.location.hostname === "127.0.0.1" &&
  (askedTheme === "light" || askedTheme === "dark" || askedTheme === "system")
) {
  saveTheme(askedTheme);
} else {
  applyTheme(readTheme());
}

// An app's own window (APPS_PLAN.md) is told which app it shows, and whether
// it shows the app's preview rather than the real app (HELPERS_PLAN.md H5).
// On a phone the main window itself shows the app page (MOBILE_APP_PLAN.md,
// M5), told which app by its query, and has a way back.
// An app not live yet on a server opens waiting for it instead.
const told = window as {
  __COMMITARIUM_CALL__?: boolean;
  __COMMITARIUM_APP__?: string;
  __COMMITARIUM_PREVIEW__?: boolean;
  __COMMITARIUM_WAITING__?: boolean;
};
const query = new URLSearchParams(window.location.search);
const fromQuery = window.location.hostname === "127.0.0.1" ? query.get("app") : null;
const appProject = told.__COMMITARIUM_APP__ ?? fromQuery ?? undefined;
const appWaiting = fromQuery
  ? query.get("preview") === "wait"
  : told.__COMMITARIUM_WAITING__ === true;
const appPreview =
  !appWaiting && (fromQuery ? query.get("preview") === "1" : told.__COMMITARIUM_PREVIEW__ === true);
const appOnPhone = !told.__COMMITARIUM_APP__ && !!fromQuery;
// Mayka's chat about the app, from the phone's bar over the deployed app.
const appChat = !!fromQuery && query.get("preview") === "chat";

const root = ReactDOM.createRoot(document.getElementById("root") as HTMLElement);
const show = (page: React.ReactNode) => root.render(<React.StrictMode>{page}</React.StrictMode>);

// Beside the app rather than in it, so Mayka's button over an app's layer is
// answered whatever screen the app itself is on.
const main = (
  <>
    <App />
    <AppChatLayer />
  </>
);

async function start() {
  // A call's own window shows the call the main window holds, and nothing
  // else (voice/ownWindow.ts).
  if (told.__COMMITARIUM_CALL__) {
    // A call is always dark (App.css), and here the call is the whole window.
    applyTheme("dark");
    show(<CallWindow />);
    return;
  }
  // On this computer the coordinator's token is read once the stack has made
  // it; on a server the bridge's token is set below.
  const localToken = () => coordinatorConnection().then((connection) => connection?.token ?? null);
  if (appProject) {
    const connection = await coordinatorConnection().catch(() => null);
    if (connection) connectBridge(connection.coordinator_url, connection.token);
    else askCoordinatorToken(localToken);
    if (appOnPhone) setPhone(true);
    if (appChat) {
      show(<AppChat projectId={appProject} />);
      return;
    }
    show(
      <AppWindow
        projectId={appProject}
        preview={appPreview}
        waiting={appWaiting}
        onPhone={appOnPhone}
      />,
    );
    return;
  }
  const { mode, server, phone } = await connectionMode().catch(() => ({
    mode: "local" as const,
    server: null,
    phone: false,
  }));
  setPhone(phone === true);
  if (phone && (mode !== "remote" || !server)) {
    show(<PhonePairing />);
    return;
  }
  if (mode === null) {
    askCoordinatorToken(localToken);
    show(<StartChoice onLocal={() => show(main)} />);
    return;
  }
  if (mode === "remote") {
    setServer(server);
    await bridgeConnection()
      .then(({ coordinator_url, token }) => {
        if (coordinator_url) connectBridge(coordinator_url, token);
      })
      .catch(() => {}); // The boot screen says so and offers a way out.
  } else {
    askCoordinatorToken(localToken);
  }
  show(main);
}

void start();
