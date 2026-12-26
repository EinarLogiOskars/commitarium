import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { getAgentsAtWork, getProject } from "../api/projects";
import { listFeatures, setUpPreview } from "../api/features";
import {
  getPreviewStatus,
  getRealAppStatus,
  leaveAppPage,
  onPreviewStatusChanged,
  appChatHidden,
  appChatShown,
  onAppChatAsked,
  onAppChatBack,
  openAppWindow,
  realApp as readRealApp,
  startPreview,
  startRealApp,
  type PreviewStatus,
} from "../ipc";
import { hasNoPage, isStopped, NO_PAGE, primaryUrl } from "./usePreview";
import { AssistantDrawer, SignInNotice } from "./AssistantDrawer";
import { RippleField } from "./RippleField";
import { shownTheme } from "../settings/theme";
import { useKeyboardUp } from "../usePhone";
import { agentName, useAgents } from "./useAgents";
import { getConversation, type AutopilotGoal, type Conversation } from "../api/assistant";
import type { AgentAtWork, Feature, Project } from "../api/types";
import { buildItemState } from "./projectCardData";
import { ContainerEvidence } from "./ContainerEvidence";
import { plainFailure } from "./previewEvidence";
import { isPreviewWork } from "./usePreviewSetup";
import { RealAppButtons } from "./RealAppButtons";
import "../App.css";

// How often the window looks for newly merged work to reload.
const MERGE_POLL_MS = 15_000;
// How often a window waiting for the real app looks whether it is live.
const LIVE_POLL_MS = 5_000;

// An app's own window (APPS_PLAN.md): the running app, full size, in a frame
// from its own local address, so its code never reaches Commitarium; the
// assistant's round button floats over it.
//
// The real app's window (the Apps page, Marketplace, Mayka's new app) runs
// the project's deployment on this computer: a stack apart from the preview,
// with data of its own and no test accounts (HELPERS_PLAN.md H7). It follows
// the default branch: moved to the head when the window opens and when work
// merges, keeping its data.
//
// On a server the real app is the deployment, which opens at its published
// address as a page of its own (apps.rs), never in this window.
//
// A window opened as a preview (the Preview card's Open) runs
// the default branch's preview, a test copy with test data, and shows a bar
// along its top saying so, with the ways to the real app (H5). The bar is
// this page's, outside the frame, so the app cannot cover or hide it. A
// Developer-mode project that is not an app opens its preview here too: it
// has no launch, so the window never says it is being built, and merged
// work is not rebuilt on its own; the project's Restart does that.
//
// On a phone the page fills the main window instead (MOBILE_APP_PLAN.md, M5),
// with a bar to go back to the apps.
//
// An app on a server that is not live yet opens waiting for it: the window
// shows how far along it is, never runs the test copy in its place, and
// opens the real app once it is deployed, so nobody takes test data for
// the real thing.
export function AppWindow({
  projectId,
  preview = false,
  waiting = false,
  onPhone = false,
}: {
  projectId: string;
  preview?: boolean;
  waiting?: boolean;
  onPhone?: boolean;
}) {
  const [project, setProject] = useState<Project | null>(null);
  const [status, setStatus] = useState<PreviewStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [assistantOpen, setAssistantOpen] = useState(false);

  const start = useCallback(async () => {
    setError(null);
    setStarting(true);
    try {
      setStatus(await (preview ? startPreview(projectId) : startRealApp(projectId)));
    } catch (e) {
      setError(String(e));
    } finally {
      setStarting(false);
    }
  }, [projectId, preview]);

  useEffect(() => {
    getProject(projectId)
      .then((p) => {
        setProject(p);
        document.title = preview && !waiting ? `${p.name} · Test copy` : p.name;
      })
      .catch(() => undefined);
  }, [projectId, preview, waiting]);

  // Waiting for the real app: once it is deployed at an address, it opens
  // in this window's place.
  useEffect(() => {
    if (!waiting) return;
    let live = true;
    let opening = false;
    const look = async () => {
      if (opening) return;
      try {
        const real = await readRealApp(projectId);
        // An API is deployed with nothing to open: the window says so.
        if (live && real.deployed && hasNoPage(real)) setNothingToOpen(true);
        if (!live || !real.deployed || !real.address || hasNoPage(real)) return;
        opening = true;
        const name = (await getProject(projectId).catch(() => null))?.name ?? "";
        await openAppWindow(projectId, name);
        // A computer's waiting window gives way to the app's own; on a
        // phone the page has gone to the app already.
        if (live && !onPhone) await leaveAppPage();
      } catch {
        // The next look tries again.
        opening = false;
      }
    };
    void look();
    const timer = setInterval(() => void look(), LIVE_POLL_MS);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [projectId, waiting, onPhone]);

  // Follow the stack, starting it when the app isn't running. The real app
  // is also brought up to the default branch's head, which leaves one
  // already there running as it is.
  useEffect(() => {
    if (waiting) return;
    let live = true;
    const kind = preview ? "canonical" : "deployment";
    (preview ? getPreviewStatus(projectId) : getRealAppStatus(projectId))
      .then((s) => {
        if (!live) return;
        setStatus(s);
        if (!s || s.state === "stopped" || (!preview && s.state !== "failed")) void start();
      })
      .catch(() => live && void start());
    const unlisten = onPreviewStatusChanged((s) => {
      if (live && s.projectId === projectId && s.target.kind === kind) setStatus(s);
    });
    return () => {
      live = false;
      void unlisten.then((u) => u());
    };
  }, [projectId, preview, waiting, start]);

  // The host moves the real app to work that merges while it is up, with or
  // without this window. A preview window rebuilds its preview from the new
  // head itself, keeping its data, except after the app's setup work, whose
  // preview the host starts. That work is followed too. An app stopped by the user stays stopped; its next run
  // builds the new head.
  const app = !!project?.app;
  const stopped = isStopped(status, starting, error);
  const merged = useRef<Set<string> | null>(null);
  const [fixingWork, setFixingWork] = useState<Feature | null>(null);
  const [orders, setOrders] = useState<Map<string, Feature>>(new Map());
  useEffect(() => {
    const look = async () => {
      try {
        const features = await listFeatures(projectId);
        setOrders(new Map(features.map((f) => [f.id, f])));
        setFixingWork(
          features.find(
            (f) => isPreviewWork(f) && f.state !== "completed" && f.state !== "cancelled",
          ) ?? null,
        );
        // Setup work that merges is left to the host, which starts the
        // preview itself and reports a failure where the setup merged.
        const done = new Set(
          features.filter((f) => f.state === "completed" && !isPreviewWork(f)).map((f) => f.id),
        );
        const seen = merged.current;
        merged.current = done;
        if (
          preview &&
          !waiting &&
          app &&
          !stopped &&
          seen &&
          [...done].some((id) => !seen.has(id))
        ) {
          void start();
        }
      } catch {
        // The next look tries again.
      }
    };
    void look();
    const timer = setInterval(() => void look(), MERGE_POLL_MS);
    return () => clearInterval(timer);
  }, [projectId, start, app, stopped, preview, waiting]);

  // While the app is still being built, the window says how far along it is:
  // on the waiting screen until its P0 items are done, then in a corner over
  // the app.
  const [conversation, setConversation] = useState<Conversation | null>(null);
  const [atWork, setAtWork] = useState<AgentAtWork[]>([]);
  useEffect(() => {
    const look = () => {
      void getConversation(projectId)
        .then(setConversation)
        .catch(() => undefined);
      void getAgentsAtWork(projectId)
        .then((r) => setAtWork(r.agents ?? []))
        .catch(() => undefined);
    };
    void look();
    const timer = setInterval(() => void look(), 10_000);
    return () => clearInterval(timer);
  }, [projectId]);
  const launch = conversation?.launch?.stage;
  const goal = conversation?.goal?.status === "active" ? conversation.goal : null;
  const building = launch === "vision" || launch === "setup" || (launch === "building" && !!goal);

  // The app comes in once its page has loaded: the waiting screen fades
  // out over it, so it never blinks in, nor flashes white half-loaded.
  const [loadedUrl, setLoadedUrl] = useState<string | null>(null);
  // A waiting window whose app turned out to be an API.
  const [nothingToOpen, setNothingToOpen] = useState(false);
  const [faded, setFaded] = useState<string | null>(null);
  const [showProgress, setShowProgress] = useState(false);

  const name = project?.name ?? "App";
  const agents = useAgents();
  const url = status?.state === "running" ? primaryUrl(status) : null;
  // A start that threw is the latest attempt, so its reason comes first.
  const failure = error ?? (status?.state === "failed" ? status.error : null);
  // What each container did, when the app stopped after its containers ran.
  const services = !error && status?.state === "failed" ? status.services : undefined;

  // The host tells the assistant of each failure once, with what each
  // container did, so it can fix the app's setup itself (ADR-028).

  // "Let Mayka fix it": a checked fix of the app's setup.
  const [fixError, setFixError] = useState<string | null>(null);
  const fix = async () => {
    setFixError(null);
    try {
      const setup = await setUpPreview(projectId, failure ?? "", services);
      if (setup.work_order) setFixingWork(setup.work_order);
    } catch (e) {
      setFixError(String(e));
    }
  };

  // The app shows once its P0 items, what it needs to be usable at all, are
  // done: before that it would be an empty shell. Later work goes on in the
  // corner card.
  const coreOpen =
    launch === "vision" ||
    launch === "setup" ||
    (building && !!goal?.items.some((item) => !item.done && item.label.startsWith("P0.")));
  const revealed = !!url && loadedUrl === url && !coreOpen;
  // Once per address: a theme changed later must not reload the app.
  const address = useMemo(() => (url ? withTheme(url) : null), [url]);
  const nextItem = goal?.items.find((item) => !item.done);
  // The waiting screen, over the app while it loads, then fading out.
  const cover =
    url && faded === url ? null : (
      <div
        className={`app-window__cover ${revealed ? "app-window__cover--leaving" : ""}`}
        onTransitionEnd={(e) => revealed && e.target === e.currentTarget && setFaded(url)}
      >
        <div className="app-window__state">
          {/* While it is being made or started, not when it needs the user. */}
          {(building || waiting || !(status?.state === "failed" || error || stopped)) && (
            <RippleField />
          )}
          <h1>{name}</h1>
          {building ? (
            <>
              <p className="muted app-window__starting">
                {launch === "vision"
                  ? "Planning what to build…"
                  : launch === "setup"
                    ? "Setting it up…"
                    : `Building · ${goal?.items.filter((i) => i.done).length ?? 0} of ${goal?.items.length ?? 0}`}
              </p>
              {launch === "setup" && (
                <p className="muted note">
                  First the project&apos;s skeleton: a minimal app on its stack that starts, the
                  base everything is built on. This takes a few minutes.
                </p>
              )}
              {goal && <BuildChecklist goal={goal} orders={orders} agents={atWork} />}
              {conversation?.sign_in?.needs_user && (
                <SignInNotice
                  agentId={conversation.sign_in.agent}
                  agentName={agentName(agents, conversation.sign_in.agent)}
                />
              )}
              <p className="muted note">
                {waiting
                  ? "It opens here as soon as it's live. Mayka asks if anything needs you."
                  : "It opens here as soon as it can be used. Mayka asks if anything needs you."}
              </p>
            </>
          ) : waiting && nothingToOpen ? (
            <p className="muted">{NO_PAGE}</p>
          ) : waiting ? (
            <>
              <p className="muted app-window__starting">Getting it ready to go live…</p>
              <p className="muted note">
                It opens here as soon as it&apos;s live, with its own data.
              </p>
            </>
          ) : status?.state === "failed" || error ? (
            <>
              <p className="muted">
                {name} could not start
                {plainFailure(services)
                  ? `. ${plainFailure(services)}`
                  : failure
                    ? `: ${failure.split("\n")[0]}`
                    : "."}
              </p>
              {services && services.length > 0 && <ContainerEvidence services={services} />}
              {fixingWork ? (
                <p className="muted app-window__starting">
                  Fixing the app&apos;s setup… It opens here once it runs.
                </p>
              ) : (
                <div className="row">
                  <button className="primary" onClick={() => void fix()}>
                    Let Mayka fix it
                  </button>
                  <button className="ghost" onClick={() => void start()}>
                    Try again
                  </button>
                </div>
              )}
              {fixError && <p className="muted">{fixError}</p>}
            </>
          ) : stopped ? (
            // Stopped from the main window while this one is open: it stays
            // stopped until asked to run again.
            <>
              <p className="muted">The {app ? "app" : "preview"} isn&apos;t running.</p>
              <div className="row">
                <button className="primary" onClick={() => void start()}>
                  Run
                </button>
              </div>
            </>
          ) : status?.state === "running" && hasNoPage(status) ? (
            <p className="muted">{NO_PAGE}</p>
          ) : (
            <p className="muted app-window__starting">Starting {name}…</p>
          )}
        </div>
      </div>
    );

  return (
    <div className={`app-window ${onPhone ? "app-window--phone" : ""}`}>
      {((preview && !waiting) || onPhone) && (
        <div className="preview-bar" role="note">
          {onPhone && (
            <button
              className="preview-bar__back ghost"
              onClick={() => void leaveAppPage().catch((e) => setError(String(e)))}
            >
              ← Apps
            </button>
          )}
          {preview && !waiting && <span className="preview-bar__label">Test copy</span>}
          {preview && !waiting && (
            <span className="preview-bar__text">Test data, may be wiped</span>
          )}
          {project && !waiting && (
            <RealAppButtons
              projectId={projectId}
              name={name}
              isApp={app}
              className="preview-bar__real"
            />
          )}
        </div>
      )}
      <div className="app-window__body">
        {url && (
          <iframe
            key={url}
            className={`app-window__frame ${loadedUrl === url ? "" : "app-window__frame--loading"}`}
            src={address ?? url}
            title={name}
            onLoad={() => setLoadedUrl(url)}
            // Same-site with this page (ADR-029), so it may not navigate it
            // away: everything but top navigation.
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock"
            allow="clipboard-read; clipboard-write; fullscreen"
          />
        )}
        {cover}
        {revealed && building && goal && (
          <div className="app-window__progress">
            <button className="ghost" onClick={() => setShowProgress((was) => !was)}>
              Building · {goal.items.filter((i) => i.done).length} of {goal.items.length}
              {nextItem && <span className="muted"> · {nextItem.title}</span>}
            </button>
            {showProgress && <BuildChecklist goal={goal} orders={orders} agents={atWork} />}
          </div>
        )}
      </div>
      <AssistantDrawer
        scope={projectId}
        scopeLabel={name}
        open={assistantOpen}
        onOpenChange={setAssistantOpen}
        docked={false}
        screenshot
      />
    </div>
  );
}

/** Mayka's chat about an app, filling the phone's window: where her button
 * in the bar over the deployed app leads (apps.rs).
 *
 * On a phone it is drawn by Commitarium's own page, which then slides in
 * over the app's layer (`layered`): closing the chat slides it away, and the
 * app under it is as the user left it. Elsewhere it is a page of its own,
 * and closing the chat opens the app again. */
export function AppChat({
  projectId,
  layered,
}: {
  projectId: string;
  /** Called once the chat has slid away, or the app was left. */
  layered?: { onClosed: () => void };
}) {
  const [name, setName] = useState("");
  useEffect(() => {
    getProject(projectId)
      .then((p) => {
        setName(p.name);
        document.title = p.name;
      })
      .catch(() => undefined);
  }, [projectId]);
  // Drawn before it slides in, so the page under it is never seen moving.
  // Not on an animation frame: a page covered by the app gets none.
  const slides = !!layered;
  useEffect(() => {
    if (slides) void appChatShown();
  }, [slides]);
  // An app that cannot open again (taken down meanwhile) leaves for the apps.
  const backToApp = () =>
    layered
      ? void closeKeyboard().then(appChatHidden).finally(layered.onClosed)
      : void openAppWindow(projectId, name).catch(() => leaveAppPage());
  // The phone's own back closes the chat as the row's way back does.
  const closeOnBack = useRef(backToApp);
  useEffect(() => {
    closeOnBack.current = backToApp;
  });
  useEffect(() => {
    if (!slides) return;
    const listener = onAppChatBack(() => closeOnBack.current());
    return () => void listener.then((unlisten) => unlisten());
  }, [slides]);
  const toApps = () => void leaveAppPage().finally(() => layered?.onClosed());
  // The phone's own look and keyboard handling, as in the main window; the
  // row above the chat is the way back, since there are no tabs here.
  const keyboardUp = useKeyboardUp(true);
  return (
    <div
      className={`app-window app-window--phone app-chat ${layered ? "app-chat--layered" : ""} shell--phone ${keyboardUp ? "shell--keyboard" : ""}`}
    >
      <div className="preview-bar" role="note">
        <button className="preview-bar__back ghost" onClick={backToApp}>
          ← {name || "Back"}
        </button>
        {/* The way out when the app cannot be opened again. */}
        <button className="preview-bar__back ghost" onClick={toApps}>
          Apps
        </button>
      </div>
      <AssistantDrawer
        scope={projectId}
        scopeLabel={name}
        open
        onOpenChange={(open) => !open && backToApp()}
        docked={false}
        // Of the app under the chat, as the user left it.
        screenshot={slides}
      />
    </div>
  );
}

/** Lets go of the box being typed in, so the keyboard is down before the
 * chat slides away and never hangs over the app. */
async function closeKeyboard() {
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
}

/** Mayka's chat about the app in the layer over Commitarium's own page
 * (a phone), drawn when her button in the layer's bar asks for it. Each
 * asking counts, so a chat asked for again is drawn and slid in again even
 * for the same app. */
export function AppChatLayer() {
  const [chat, setChat] = useState<{ project: string; asked: number } | null>(null);
  useEffect(() => {
    // No project: the app was left, and a chat still drawn goes with it.
    const listener = onAppChatAsked((project) =>
      setChat((was) => (project ? { project, asked: (was?.asked ?? 0) + 1 } : null)),
    );
    return () => void listener.then((unlisten) => unlisten());
  }, []);
  if (!chat) return null;
  return (
    <AppChat
      key={chat.asked}
      projectId={chat.project}
      layered={{ onClosed: () => setChat(null) }}
    />
  );
}

/** The app's address with Commitarium's theme as a hint: an app built here
 * starts from it, then keeps a setting of its own. */
function withTheme(url: string): string {
  try {
    const address = new URL(url);
    address.searchParams.set("theme", shownTheme());
    return address.toString();
  } catch {
    return url;
  }
}

/** The build's items: P0, what the app needs to be usable, then a line where
 * it opens, then the rest. The first is the foundation the plan builds the
 * features on (WidePlan), so it takes longest. */
function BuildChecklist({
  goal,
  orders,
  agents,
}: {
  goal: AutopilotGoal;
  orders: Map<string, Feature>;
  agents: AgentAtWork[];
}) {
  const core = goal.items.filter((item) => item.label.startsWith("P0."));
  const later = goal.items.filter((item) => !item.label.startsWith("P0."));
  const row = (item: AutopilotGoal["items"][number], first: boolean) => {
    const order = item.work_order_id ? orders.get(item.work_order_id) : undefined;
    const state = item.done
      ? { tone: "done" as const, label: "Done" }
      : buildItemState(order, agents);
    return (
      <li key={item.id} className={`app-window__item app-window__item--${state.tone}`}>
        <span className="app-window__item-mark" aria-hidden>
          {state.tone === "done" ? (
            "✓"
          ) : state.tone === "working" ? (
            <span className="assistant__pulse" />
          ) : (
            "·"
          )}
        </span>
        <span>
          {item.title}
          {state.tone !== "done" && (
            <span className="muted app-window__item-state"> · {state.label}</span>
          )}
          {first && state.tone !== "done" && (
            <span className="muted app-window__item-note">
              The foundation the features build on, so it takes longest.
            </span>
          )}
        </span>
      </li>
    );
  };
  return (
    <ul className="app-window__items">
      {core.map((item, index) => row(item, index === 0))}
      {core.length > 0 && later.length > 0 && (
        <li className="app-window__usable">
          Usable from here. Changes keep arriving after that, and the app may restart now and then
          while they do.
        </li>
      )}
      {later.map((item, index) => row(item, core.length === 0 && index === 0))}
    </ul>
  );
}
