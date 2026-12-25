import { useCallback, useEffect, useRef, useState } from "react";
import { askForCall } from "./voice/asked";
import { ReconnectingNotice } from "./views/ReconnectingNotice";
import { coordinatorReachable } from "./api/health";
import { useAttention } from "./attention/useAttention";
import { useNotifier } from "./attention/useNotifier";
import { useCallAnnouncer } from "./voice/useCallAnnouncer";
import { usePush } from "./attention/usePush";
import { useDesktopSettings } from "./settings/useDesktopSettings";
import { useBoot } from "./boot/useBoot";
import { BootScreen } from "./views/BootScreen";
import {
  backupUnderway,
  exitPromptShown,
  onExitConfirmationRequested,
  restartApp,
  syncServerName,
  type PushTap,
  type BackupUnderway,
  type ExitConfirmationRequested,
} from "./ipc";
import { AppSettings } from "./views/AppSettings";
import { ExitConfirm } from "./views/ExitConfirm";
import { Inbox } from "./views/Inbox";
import { AssistantDrawer, OPEN_ORDER, OPEN_PROJECT } from "./views/AssistantDrawer";
import { useWorkLayout } from "./views/useWorkLayout";
import { RailFoot } from "./views/RailFoot";
import { RailHandle } from "./views/RailHandle";
import { SIDEBAR_FOLDS_BELOW, SIDEBAR_HIDDEN_KEY, useRail } from "./views/useRail";
import { AutopilotBanner, LaunchBanner } from "./views/AutopilotBanner";
import { AppsView } from "./views/AppsView";
import { MarketplaceView } from "./views/MarketplaceView";
import { CoordinatorBanner } from "./views/CoordinatorBanner";
import { ServerBanner, ServerQuestion } from "./views/ServerSection";
import { ServerCompatBanner, useServerCompat } from "./views/ServerCompat";
import { connectedServer, onPhone } from "./connection";
import { PLACES_CHANGED } from "./confirm";
import { CallButton } from "./voice/CallButton";
import { MAYKA_CHAT, TOP_LEVEL, type AutopilotGoal, type LaunchStage } from "./api/assistant";
import { ChatView } from "./views/ChatView";
import { Launcher } from "./views/Launcher";
import { Projects } from "./views/Projects";
import { ProjectWorkspace } from "./views/ProjectWorkspace";
import { DevShell } from "./views/DevShell";
import { Agents } from "./views/Agents";
import { ForgejoViewer } from "./views/ForgejoViewer";
import { UpdateModal } from "./views/UpdateModal";
import { PlaceSwitch, usePlaceName } from "./views/PlaceSwitch";
import { useDesktopUpdate } from "./update/useDesktopUpdate";
import { markOffered, offeredVersion, shouldOffer } from "./update/offer";
import { DEV_MODE_KEY } from "./devMode";
import "./App.css";
import { BrandMark } from "./views/BrandMark";
import { useKeyboardUp, usePhone } from "./usePhone";
import { PhoneTabs, type PhoneTab } from "./views/PhoneTabs";
import { PHONE_TITLE } from "./views/phoneTitle";
import { useEdgeSwipe, useSwipeToClose } from "./swipe";

const AREA_KEY = "commitarium.area";

function readFlag(key: string): boolean {
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

type Area = "apps" | "marketplace" | "projects";

const AREA_LABELS: Record<Area, string> = {
  apps: "Apps",
  marketplace: "Marketplace",
  projects: "Projects",
};

function readArea(): Area {
  try {
    const stored = localStorage.getItem(AREA_KEY);
    return stored === "projects" || stored === "marketplace" ? stored : "apps";
  } catch {
    return "apps";
  }
}

/** How long a switch may show the plain background before the splash. */
const QUIET_BOOT_MS = 1500;

function App() {
  const boot = useBoot();
  const [quietOver, setQuietOver] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setQuietOver(true), QUIET_BOOT_MS);
    return () => clearTimeout(timer);
  }, []);
  const placeName = usePlaceName();
  const [dismissedWarning, setDismissedWarning] = useState<string | null>(null);
  const [reachable, setReachable] = useState(false);
  // A server's backup or restore stops its stack for a while: said as such,
  // not as a server the app cannot reach.
  const [underway, setUnderway] = useState<BackupUnderway>(null);
  const [entered, setEntered] = useState(false);
  const [autoEntered, setAutoEntered] = useState(false);
  const [projectId, setProjectId] = useState<string | null>(null);
  const [projectName, setProjectName] = useState<string | null>(null);
  const [showAgents, setShowAgents] = useState(false);
  const [showViewer, setShowViewer] = useState(false);
  const [showInbox, setShowInbox] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [showUpdate, setShowUpdate] = useState(false);
  // The phone's sidebar: the server, Developer mode's lists, and the rest of
  // the app's own controls (MOBILE_APP_PLAN.md, M4).
  const [drawer, setDrawer] = useState(false);
  const [drawerSlot, setDrawerSlot] = useState<HTMLElement | null>(null);
  // Set while the native layer holds a quit, waiting for this answer.
  const [exitPrompt, setExitPrompt] = useState<ExitConfirmationRequested | null>(null);
  // A work order to open once the workspace for `projectId` is mounted, or in
  // Developer mode the chat shell. The nonce lets the same item be re-opened
  // after the user navigates away.
  const [orderTarget, setOrderTarget] = useState<{
    projectId: string;
    featureId: string;
    nonce: number;
  } | null>(null);

  // The work order on screen, if any — notifications skip what is already
  // visible. Stable setter, so it doesn't re-fire the workspace's report.
  const [foreground, setForeground] = useState<string | null>(null);
  // How the rail and the open assistant share the window.
  const phone = usePhone();
  const keyboardUp = useKeyboardUp(phone);
  // Outside a project: the Apps area (the default way in, APPS_PLAN.md) or
  // the project list; the last one chosen is remembered.
  const [chosenArea, setAreaState] = useState<Area>(readArea);
  // Developer mode shows the projects, the audit viewer, and the system's
  // status; without it Commitarium is the apps (the default for people).
  const [devMode, setDevModeState] = useState(() => readFlag(DEV_MODE_KEY));
  // The left rail folds away the same in every mode; only an app's own rail,
  // outside Developer mode, collapses to a strip instead.
  const sidebar = useRail(SIDEBAR_HIDDEN_KEY, SIDEBAR_FOLDS_BELOW);
  // A computer always has a rail beside the page now.
  const layout = useWorkLayout(
    projectId !== null || !phone,
    devMode || projectId === null ? sidebar : undefined,
  );
  const setDevMode = (on: boolean) => {
    setDevModeState(on);
    if (!on) setProjectId(null);
    // Turned on inside a project, it keeps showing that project.
    else if (projectId) setAreaState("projects");
    try {
      localStorage.setItem(DEV_MODE_KEY, on ? "1" : "0");
    } catch {
      // The choice lasts until the window closes.
    }
  };
  // The marketplace is for everyone; projects only in developer mode.
  const area: Area = devMode || chosenArea !== "projects" ? chosenArea : "apps";
  const setArea = (next: Area) => {
    setAreaState(next);
    try {
      localStorage.setItem(AREA_KEY, next);
    } catch {
      // The choice lasts until the window closes.
    }
  };
  const orderFromCall = useRef<(project: string, order: string) => void>(() => {});
  // A project the assistant created to plan opens, among the projects.
  useEffect(() => {
    const open = (event: Event) => {
      const id = (event as CustomEvent<string>).detail;
      if (!id) return;
      setAreaState("projects");
      setProjectName(null);
      setProjectId(id);
    };
    // A work order picked in the call's picture opens as one from the Inbox.
    const openOrder = (event: Event) => {
      const { project, order } = (event as CustomEvent<{ project: string; order: string }>).detail;
      if (!project || !order) return;
      setAreaState("projects");
      orderFromCall.current(project, order);
    };
    window.addEventListener(OPEN_PROJECT, open);
    window.addEventListener(OPEN_ORDER, openOrder);
    return () => {
      window.removeEventListener(OPEN_PROJECT, open);
      window.removeEventListener(OPEN_ORDER, openOrder);
    };
  }, []);
  // The open project's autopilot goal while it is on, as the assistant reports it.
  const [goal, setGoal] = useState<AutopilotGoal | null>(null);
  const [launch, setLaunch] = useState<LaunchStage | null>(null);

  // Only poll from inside the workspace: the launcher has nowhere to show it.
  const attention = useAttention(entered && reachable);
  // Whether this app can work with the server it shows.
  const compat = useServerCompat(boot.phase === "ready" || reachable);
  // Signed desktop updates: check once the stack is usable, or at once when
  // the server needs a newer app; the install flow uses the live `running`
  // count to know when a restart is safe.
  // A phone updates through its app store, never through this.
  const update = useDesktopUpdate(
    !onPhone() && ((entered && reachable) || compat.problem?.update === "app"),
    attention.running.length,
  );
  // An install in progress or a held once-safe retry must stay visible.
  const updateActive =
    update.status === "installing" || (update.status === "blocked" && update.armedOnceSafe);
  // Keep the flow on screen while it's actively installing or waiting to.
  useEffect(() => {
    if (updateActive) setShowUpdate(true);
  }, [updateActive]);
  // A new version is offered once, on its own, when nothing is running.
  const foundVersion = update.update?.version;
  const runningCount = attention.running.length;
  useEffect(() => {
    if (!shouldOffer(update.status, foundVersion, runningCount, offeredVersion())) return;
    markOffered(foundVersion!);
    setShowUpdate(true);
  }, [update.status, foundVersion, runningCount]);
  const updateNotice =
    update.status === "available" || update.status === "blocked" || update.status === "installing";
  const compatBanner = (
    <ServerCompatBanner
      compat={compat}
      appUpdate={update.status === "available" || update.status === "blocked"}
      onUpdateApp={() => setShowUpdate(true)}
    />
  );
  const desktop = useDesktopSettings();
  // A phone asks for notifications the first time it shows a server's work,
  // the way phone apps do; a computer waits for the user to turn them on in
  // Settings (MOBILE_APP_PLAN.md, M6).
  const asked = useRef(false);
  const { loaded: settingsLoaded, error: settingsError, enableNotifications } = desktop;
  const configured = desktop.settings.notifications_configured;
  useEffect(() => {
    // Settings that failed to load read as defaults; asking would save those
    // over the user's own.
    if (!onPhone() || asked.current || !settingsLoaded || settingsError) return;
    if (configured || !attention.loaded) return;
    asked.current = true;
    void enableNotifications().catch(() => undefined);
  }, [settingsLoaded, settingsError, configured, attention.loaded, enableNotifications]);
  // A swipe in from the left edge opens the phone's sidebar.
  useEdgeSwipe("left", phone && !drawer, () => setDrawer(true));
  const drawerSwipe = useSwipeToClose(() => setDrawer(false));
  const followPush = useRef<(tap: PushTap) => void>(() => {});
  // The chat a tapped notification asked for: Developer mode's shell opens
  // it, and elsewhere Mayka's drawer shows it.
  const [chatTarget, setChatTarget] = useState<{
    scope: string;
    chat?: string;
    nonce: number;
  } | null>(null);
  const [chatShown, setChatShown] = useState<string | null>(null);
  const clearChatTarget = useCallback(() => setChatTarget(null), []);
  // Outside Developer mode the drawer shows the asked-for chat until it is
  // closed; after that a project shows its most recently used chat again.
  const drawerOpen = layout.assistantOpen;
  useEffect(() => {
    if (!drawerOpen) setChatTarget((target) => (target && !devMode ? null : target));
  }, [drawerOpen, devMode]);
  const pushed = usePush({
    phone,
    enabled: desktop.settings.notifications_enabled,
    ready: desktop.loaded && boot.phase === "ready",
    kinds: [
      desktop.settings.notify_attention,
      desktop.settings.notify_failures,
      desktop.settings.notify_auto_merges,
    ].join(),
    shown: [foreground, chatShown].filter((shown): shown is string => shown !== null),
    onTap: (tap) => followPush.current(tap),
  });
  useCallAnnouncer({ items: attention.items, loaded: attention.loaded, foreground });
  useNotifier({
    items: attention.items,
    loaded: attention.loaded,
    foreground,
    // A phone its server notifies makes none of its own.
    enabled: desktop.settings.notifications_enabled && !pushed,
  });

  // One missed answer is a blip (a busy server, a moment on the network): the
  // app counts as unreachable only after two in a row, so it does not flicker
  // and reload every view. A check still in flight is not stacked on.
  const missed = useRef(0);
  const checking = useRef(false);
  const checkHealth = useCallback(async () => {
    if (checking.current) return;
    checking.current = true;
    try {
      if (await coordinatorReachable()) {
        missed.current = 0;
        setReachable(true);
        setUnderway(null);
        return;
      }
      missed.current += 1;
      setUnderway(await backupUnderway().catch(() => null));
      if (missed.current >= 2) setReachable(false);
    } finally {
      checking.current = false;
    }
  }, []);

  useEffect(() => {
    void checkHealth();
    const id = setInterval(() => void checkHealth(), 3000);
    return () => clearInterval(id);
  }, [checkHealth]);

  // Registered regardless of which screen is showing: a quit can arrive at any
  // point, including while the stack is still coming up. The app asks only
  // when agents work on this computer, and sends that list itself, read on
  // the spot from this computer's coordinator even while a server is shown.

  useEffect(() => {
    const listener = onExitConfirmationRequested((payload) => {
      setExitPrompt(payload);
      void exitPromptShown();
    });
    return () => void listener.then((unlisten) => unlisten());
  }, []);

  // Boot only reaches "ready" once the coordinator answers, so go straight into
  // the workspace — seeding `reachable` to avoid a transient "unreachable" flash
  // before the first poll. One-shot: going back via the status pill sticks.
  // A server names itself: the name someone gave it shows here too.
  const opened = boot.phase === "ready";
  useEffect(() => {
    if (!opened || !connectedServer()) return;
    void syncServerName()
      .then((changed) => changed && window.dispatchEvent(new Event(PLACES_CHANGED)))
      .catch(() => {});
  }, [opened]);
  useEffect(() => {
    if (boot.phase === "ready" && !autoEntered) {
      setAutoEntered(true);
      setReachable(true);
      setEntered(true);
    }
  }, [boot.phase, autoEntered]);

  const exitDialog = exitPrompt && (
    <ExitConfirm
      running={exitPrompt.running}
      serverShown={exitPrompt.server_shown}
      timeoutMs={exitPrompt.timeout_ms}
      onResolved={() => setExitPrompt(null)}
    />
  );

  const pillState = reachable ? "ok" : underway ? "warn" : "bad";
  const pillClass = `pill pill--${pillState}`;
  const pillInner = (
    <>
      <span className={`dot dot--${pillState}`} />
      {placeName} ·{" "}
      {reachable
        ? "reachable"
        : underway === "restore"
          ? "restoring a backup"
          : underway === "backup"
            ? "backing up"
            : "unreachable"}
    </>
  );
  // On the system screen the pill is a plain status badge. In the workspace it
  // doubles as the way back to the system screen (to stop/update the stack, or
  // when the coordinator has dropped) — the only affordance the workspace needs,
  // and one that draws attention only when it turns "unreachable".
  const statusPill = <span className={pillClass}>{pillInner}</span>;

  const startupNotice = boot.warning && boot.warning !== dismissedWarning && (
    <div className="banner banner--warn startup-notice" role="alert">
      <span>{boot.warning}</span>
      <button className="ghost" onClick={() => void restartApp()}>
        Restart
      </button>
      <button className="ghost" onClick={() => setDismissedWarning(boot.warning)}>
        Dismiss
      </button>
    </div>
  );

  // Startup gate: hold the loading screen until Docker + the coordinator are up.
  // A down/missing Docker daemon drops it early into an actionable status view.
  if (boot.phase !== "ready") {
    // Just after a switch the first check usually opens the side at once, so
    // the splash would only flash: the plain background stands in for it.
    // Only for a moment: a server that does not answer (Tailscale off) would
    // otherwise leave a blank window with nothing to press.
    if (boot.switched && boot.phase === "probing" && !quietOver) {
      return <div className="boot-quiet" />;
    }
    return (
      <>
        {compatBanner}
        <BootScreen
          phase={boot.phase}
          detail={boot.detail}
          probe={boot.probe}
          progress={boot.progress}
          onRetry={boot.retry}
          onLaunchDocker={boot.launchDocker}
        />
        {showUpdate && <UpdateModal u={update} onClose={() => setShowUpdate(false)} />}
        {exitDialog}
      </>
    );
  }

  if (!entered) {
    return (
      <main className="app">
        <header className="app__header">
          <h1 className="app__brand">
            <BrandMark size={22} />
            Commitarium
          </h1>
          <span className="app__subtitle">Local workspace launcher</span>
          <button className="ghost" onClick={() => setShowAgents(true)}>
            Agents
          </button>
          <button className="ghost" onClick={() => setShowViewer(true)}>
            Audit viewer
          </button>
          {statusPill}
        </header>

        {compatBanner}
        <section className="panel launch">
          <button className="primary" disabled={!reachable} onClick={() => setEntered(true)}>
            Launch Commitarium →
          </button>
          {!reachable && (
            <span className="muted">
              Connect your agents, then start the stack below and wait for the coordinator.
            </span>
          )}
        </section>

        <Launcher onStackChanged={() => void checkHealth()} />

        {showAgents && <Agents onClose={() => setShowAgents(false)} />}
        {showViewer && <ForgejoViewer onClose={() => setShowViewer(false)} />}
        {exitDialog}
        {startupNotice}
      </main>
    );
  }

  // In Developer mode, Projects and a project's chats are the chat shell
  // (ADR-038); a project's pages open in its centre.
  // On a computer it is the shell of every page there, so one rail stays
  // put: Apps and Marketplace open in its middle.
  const chatShell = devMode && (!phone || area === "projects" || projectId !== null);
  const areaShown = chatShell && !phone && area !== "projects";
  // Mayka's drawer, where no chat of the shell's own is on screen.
  const drawerHere = !chatShell || areaShown;
  // Her open drawer may fold the rail to dock beside the page.
  const rail = drawerHere ? { hidden: layout.railCollapsed, toggle: layout.toggleRail } : sidebar;
  const areaPage =
    area === "marketplace" ? (
      <MarketplaceView reachable={reachable} />
    ) : area === "apps" ? (
      <AppsView
        reachable={reachable}
        attention={attention.items}
        running={attention.running}
        onShowWork={
          devMode
            ? (id) => {
                setArea("projects");
                setProjectId(id);
              }
            : undefined
        }
      />
    ) : (
      <Projects reachable={reachable} onSelect={setProjectId} />
    );
  // Apps and Marketplace, the first rows of the rail in every mode.
  const areaRows = (["apps", "marketplace"] as const).map((value) => {
    const on = (!chatShell || areaShown) && area === value;
    return (
      <button
        key={value}
        className={`chat-side__item ${on ? "chat-side__item--on" : ""}`}
        aria-current={on ? "page" : undefined}
        onClick={() => {
          // On a phone the area is a screen of its own, outside the chat
          // shell; on a computer the chat stays under it.
          if (phone && chatShell) setProjectId(null);
          setArea(value);
        }}
      >
        <span className="chat-side__name">{AREA_LABELS[value]}</span>
      </button>
    );
  });
  // Over Apps and Marketplace it is her own chat, whatever chat lies under.
  const drawerProject = areaShown ? null : projectId;
  // On a phone the areas are bottom tabs, Mayka is a tab of her own, and the
  // inbox is a full-screen sheet (MOBILE_APP_PLAN.md, M4).
  const tab: PhoneTab = showInbox
    ? "inbox"
    : layout.assistantOpen && !chatShell
      ? "mayka"
      : area === "projects" || (devMode && projectId !== null)
        ? "projects"
        : "apps";
  // A tab or a sheet opened on a phone replaces whatever sheet was up: they
  // all fill the same space.
  const closeSheets = () => {
    setShowInbox(false);
    setShowSettings(false);
    setShowAgents(false);
    setShowViewer(false);
    setShowUpdate(false);
    setDrawer(false);
  };
  const openSheet = (open: () => void) => () => {
    if (phone) closeSheets();
    open();
  };
  const chooseTab = (next: PhoneTab) => {
    closeSheets();
    setShowInbox(next === "inbox");
    layout.setAssistantOpen(next === "mayka");
    if (next === "apps" || next === "projects") {
      setProjectId(null);
      setArea(next);
    } else if (next === "mayka" && chatShell) {
      // In Developer mode Mayka's chat is the projects' own screen.
      setProjectId(null);
      setArea("apps");
    }
  };
  const exitProject = () => {
    setOrderTarget(null);
    setProjectId(null);
    setProjectName(null);
  };

  // Inbox items carry navigation identifiers, not routes — resolve them here.
  const openFromInbox = (targetProject: string, featureId: string) => {
    if (targetProject !== projectId) {
      setProjectId(targetProject);
      setProjectName(null);
    }
    setOrderTarget({ projectId: targetProject, featureId, nonce: Date.now() });
    setShowInbox(false);
  };
  orderFromCall.current = openFromInbox;

  // A tapped notification leads where its line in the inbox would.
  followPush.current = (tap) => {
    closeSheets();
    const chat = tap.chat_id || undefined;
    if (devMode) {
      setArea("projects");
      setChatTarget({ scope: tap.chat_scope || tap.project_id, chat, nonce: Date.now() });
      if (tap.call) askForCall(tap.chat_scope || tap.project_id);
      return;
    }
    // Outside Developer mode a project's chat is Mayka's drawer over it; a
    // workspace's chat has no place there, so the project's own shows.
    if (tap.project_id !== projectId) {
      setProjectId(tap.project_id);
      setProjectName(null);
    }
    setChatTarget({
      scope: tap.project_id,
      chat: tap.chat_scope === tap.project_id ? chat : undefined,
      nonce: Date.now(),
    });
    layout.setAssistantOpen(true);
    if (tap.call) askForCall(tap.project_id);
  };

  // The app's own controls. With a project open they sit at the bottom of the
  // project's rail, so the work gets the window's full height; the project
  // list keeps them in a top bar.
  const systemNav = (
    <>
      <CallButton className="ghost system-nav__item" />
      {attention.supported && (
        <button className="ghost topbar__inbox system-nav__item" onClick={() => setShowInbox(true)}>
          Inbox
          {attention.actionable.length > 0 && (
            <span className="topbar__badge">{attention.actionable.length}</span>
          )}
        </button>
      )}
      {updateNotice && (
        <button
          className="ghost topbar__update system-nav__item"
          onClick={() => setShowUpdate(true)}
          title={
            update.status === "installing"
              ? "Update in progress"
              : `Update available${update.update ? ` — ${update.update.version}` : ""}`
          }
        >
          {update.status === "installing" ? "Updating…" : "Update"}
          <span className="topbar__update-dot" aria-hidden />
        </button>
      )}
      <button className="ghost topbar__update system-nav__item" onClick={() => setShowAgents(true)}>
        Agents
      </button>
      {devMode && (
        <button className="ghost system-nav__item" onClick={() => setShowViewer(true)}>
          Audit viewer
        </button>
      )}
      <button className="ghost system-nav__item" onClick={() => setShowSettings(true)}>
        Settings
      </button>
      {(devMode || !reachable) && (
        <button
          className={`${pillClass} pill--button`}
          onClick={() => setEntered(false)}
          title="Back to the system screen"
        >
          {pillInner}
        </button>
      )}
    </>
  );
  // What of the app's own controls the collapsed rail keeps: the inbox.
  const railStrip = attention.supported && (
    <button
      className="ghost rail__icon"
      onClick={() => setShowInbox(true)}
      data-tip="Inbox"
      aria-label="Inbox"
    >
      <svg
        viewBox="0 0 24 24"
        width="18"
        height="18"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden
      >
        <path d="M4 13l2.5-7.5h11L20 13v5a1.5 1.5 0 01-1.5 1.5h-13A1.5 1.5 0 014 18v-5z" />
        <path d="M4 13h4.5l1 2h5l1-2H20" />
      </svg>
      {attention.actionable.length > 0 && (
        <span className="rail__icon-badge">{attention.actionable.length}</span>
      )}
    </button>
  );
  // Leaving a project is an explicit way back to where the user came from.
  const backLabel = area === "projects" ? "Projects" : "Apps";
  const projectSwitch = projectId && (
    <div className="rail__switch rail__switch--static">
      <button className="rail__back" onClick={exitProject}>
        ← {backLabel}
      </button>
      <span className="rail__project">{projectName ?? "…"}</span>
    </div>
  );

  // What the desktop's top bar holds beyond the tabs and Settings.
  const phoneMenuItems = [
    {
      label: AREA_LABELS.marketplace,
      act: () => {
        closeSheets();
        layout.setAssistantOpen(false);
        setProjectId(null);
        setArea("marketplace");
      },
    },
    { label: "Agents", act: openSheet(() => setShowAgents(true)) },
    ...(devMode ? [{ label: "Audit viewer", act: openSheet(() => setShowViewer(true)) }] : []),
    ...(devMode || !reachable
      ? [
          {
            label: "System status",
            act: () => {
              closeSheets();
              setEntered(false);
            },
          },
        ]
      : []),
  ];
  const phoneBar = phone && (
    <header className="phonebar">
      <button
        className="ghost phonebar__button"
        onClick={() => setDrawer(true)}
        aria-label="Menu"
        aria-expanded={drawer}
      >
        <svg
          viewBox="0 0 24 24"
          width="22"
          height="22"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.6"
          strokeLinecap="round"
          aria-hidden
        >
          <path d="M4 7h16M4 12h16M4 17h16" />
        </svg>
      </button>
      {/* The open chat writes its title here (ChatView). */}
      <span className="phonebar__title" id={PHONE_TITLE} />
      {attention.supported && (
        <button
          className={`ghost phonebar__button ${showInbox ? "phonebar__button--on" : ""}`}
          onClick={() => (showInbox ? setShowInbox(false) : chooseTab("inbox"))}
          aria-label="Inbox"
          aria-pressed={showInbox}
        >
          <svg
            viewBox="0 0 24 24"
            width="22"
            height="22"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden
          >
            <path d="M6 16V11a6 6 0 0112 0v5l1.5 2h-15z" />
            <path d="M10 20a2 2 0 004 0" />
          </svg>
          {attention.actionable.length > 0 && (
            <span className="phonetabs__badge">{attention.actionable.length}</span>
          )}
        </button>
      )}
    </header>
  );
  const phoneDrawer = phone && (
    <>
      {drawer && (
        <button
          className="phonedrawer__scrim"
          aria-label="Close the menu"
          onClick={() => setDrawer(false)}
        />
      )}
      <nav
        className={`phonedrawer ${drawer ? "phonedrawer--open" : ""}`}
        aria-label="Menu"
        aria-hidden={!drawer}
        ref={drawerSwipe}
      >
        <div className="phonedrawer__head">
          <BrandMark size={20} />
          <PlaceSwitch />
        </div>
        {/* Developer mode's workspaces, projects and chats come here. */}
        <div className="phonedrawer__lists" ref={setDrawerSlot} />
        <div className="phonedrawer__foot">
          <CallButton className="ghost phonedrawer__item" onAct={() => setDrawer(false)} />
          {phoneMenuItems.map((item) => (
            <button
              key={item.label}
              className="ghost phonedrawer__item"
              onClick={() => {
                setDrawer(false);
                item.act();
              }}
            >
              {item.label}
            </button>
          ))}
          <button
            className="ghost phonedrawer__item"
            onClick={openSheet(() => setShowSettings(true))}
          >
            Settings
          </button>
        </div>
      </nav>
    </>
  );

  return (
    <div
      className={`shell ${phone ? "shell--phone" : ""} ${keyboardUp ? "shell--keyboard" : ""} ${layout.docked && drawerHere ? "shell--docked" : ""}`}
      style={{ "--assistant-width": `${layout.assistantWidth}px` } as React.CSSProperties}
    >
      {phoneBar}
      {phoneDrawer}
      <CoordinatorBanner />
      {compatBanner}
      {!compat.problem && <ServerBanner onOpen={() => setShowSettings(true)} />}
      <ServerQuestion
        key={connectedServer() ?? "local"}
        onOpenSettings={() => setShowSettings(true)}
      />

      {exitDialog}
      {startupNotice}
      <ReconnectingNotice />
      {showAgents && <Agents onClose={() => setShowAgents(false)} />}
      {showViewer && <ForgejoViewer onClose={() => setShowViewer(false)} />}
      {showUpdate && <UpdateModal u={update} onClose={() => setShowUpdate(false)} />}
      {showSettings && (
        <AppSettings
          desktop={desktop}
          running={attention.running}
          update={update}
          onOpenUpdate={() => {
            setShowSettings(false);
            setShowUpdate(true);
          }}
          onClose={() => setShowSettings(false)}
          devMode={devMode}
          onDevModeChange={setDevMode}
        />
      )}
      {showInbox && (
        <Inbox
          items={attention.items}
          loaded={attention.loaded}
          onOpen={openFromInbox}
          onClose={() => setShowInbox(false)}
        />
      )}

      {/* The assistant follows where the user is: the open project's
          conversation, or the top-level one. The chat shell is its own. */}
      {/* One call with Mayka stands above every page, in her own chat
          (MAYKA_EVERYWHERE_PLAN.md), on a phone as on a computer: this view
          holds it. */}
      <ChatView
        variant="drawer"
        scope={TOP_LEVEL}
        chat={MAYKA_CHAT}
        title="Mayka"
        standing={{ viewing: drawerProject }}
      />
      {drawerHere && (
        <AssistantDrawer
          scope={drawerProject ?? "commitarium"}
          chat={chatTarget && chatTarget.scope === drawerProject ? chatTarget.chat : undefined}
          scopeLabel={drawerProject ? (projectName ?? "") : "Mayka"}
          onOpenOrder={
            drawerProject ? (featureId) => openFromInbox(drawerProject, featureId) : undefined
          }
          open={layout.assistantOpen}
          onOpenChange={layout.setAssistantOpen}
          docked={layout.docked}
          onGoalChange={setGoal}
          onLaunchChange={setLaunch}
        />
      )}

      <div className="shell__body">
        {chatShell ? (
          <DevShell
            reachable={reachable}
            attention={attention}
            focusProject={projectId}
            onProjectChange={setProjectId}
            openOrder={orderTarget}
            onOrderOpened={() => setOrderTarget(null)}
            openChat={chatTarget}
            onChatOpened={clearChatTarget}
            onChatShown={setChatShown}
            onForeground={setForeground}
            areaNav={areaRows}
            sidebar={rail}
            areaPage={areaShown ? <div className="main__inner">{areaPage}</div> : null}
            onLeaveArea={areaShown ? () => setArea("projects") : undefined}
            systemNav={systemNav}
            drawerSlot={phone ? drawerSlot : null}
            drawerOpen={phone && drawer}
            onCloseDrawer={() => setDrawer(false)}
          />
        ) : projectId ? (
          <ProjectWorkspace
            id={projectId}
            onLoaded={setProjectName}
            attention={attention.items.filter((i) => i.project_id === projectId)}
            openOrder={orderTarget}
            onForeground={setForeground}
            railHeader={projectSwitch}
            systemNav={systemNav}
            railStrip={railStrip}
            onExit={exitProject}
            exitLabel={backLabel}
            autopilot={
              goal ? (
                <AutopilotBanner scope={projectId} goal={goal} />
              ) : launch ? (
                <LaunchBanner stage={launch} />
              ) : null
            }
            railCollapsed={layout.railCollapsed}
            onToggleRail={layout.toggleRail}
          />
        ) : (
          <>
            {!phone && (
              <nav
                className={`chat-side ${rail.hidden ? "chat-side--folded" : ""}`}
                aria-label="Commitarium"
              >
                <div className="chat-side__brand">
                  <BrandMark size={16} />
                  <span>Commitarium</span>
                </div>
                <div className="chat-side__place">
                  <PlaceSwitch />
                </div>
                <div className="chat-side__areas">{areaRows}</div>
                <span className="chat-side__gap" />
                <RailFoot systemNav={systemNav} waiting={attention.actionable.length} />
              </nav>
            )}
            <div className="main-frame">
              {!phone && (
                <RailHandle
                  side="left"
                  name="sidebar"
                  hidden={rail.hidden}
                  onToggle={rail.toggle}
                />
              )}
              <main className="main">
                <div className="main__inner">{areaPage}</div>
              </main>
            </div>
          </>
        )}
      </div>
      {phone && <PhoneTabs tab={tab} projects={devMode} onChoose={chooseTab} />}
    </div>
  );
}

export default App;
