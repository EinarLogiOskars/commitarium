import { SCREENSHOT_PROMPT, captureScreenshot, nextPaint } from "./screenshot";
import { createPortal } from "react-dom";
import { usePhone } from "../usePhone";
import { onPhone } from "../connection";
import { PHONE_TITLE } from "./phoneTitle";
import { WorkingList } from "./WorkingList";
import { workingOn } from "./workingOn";
import { BuildEverythingCard, FIRST_LOOK_NOTE } from "./BuildEverythingCard";
import {
  AttachmentChips,
  forgetKeptFiles,
  uploadProgress,
  SentAttachments,
  useAttachments,
} from "./Attachments";
import { OutputChips } from "./Outputs";
import {
  OPEN_OUTPUT,
  OUTPUTS_CHANGED,
  type HelperFile,
  type OpenOutputDetail,
  listHelperFiles,
  OUTPUT_PANEL,
} from "../api/outputs";
import { OutputPanel } from "./OutputPanel";
import { type PanelTarget, autoOpenTarget } from "./panelTargets";
import { ComposerBox } from "./Composer";
import { useCall } from "../voice/useCall";
import { useDictation } from "../voice/useDictation";
import { MicButton } from "../voice/MicButton";
import { DictationWave } from "../voice/DictationWave";
import { useReadAloud } from "../voice/useReadAloud";
import { MessageTools } from "../voice/MessageTools";
import { CallBar } from "../voice/CallBar";
import { CallDecision, CallScreen } from "../voice/CallScreen";
import { useCallWindow } from "../voice/ownWindow";
import { useCallMap } from "../voice/useCallMap";
import {
  callFocus,
  callNamed,
  CARD_IN_APP,
  type CallDeed,
  type MapAsk,
  type MapQuestion,
} from "../voice/callMap";
import { settleWait } from "../voice/callDeeds";
import {
  ANNOUNCED,
  STANDING_ASKED,
  STANDING_SHOWN,
  askStandingCall,
  holdStanding,
  setStandingCan,
  setStandingOn,
  useStanding,
} from "../voice/standing";
import { CALL_ASKED, takeCallAsked } from "../voice/asked";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from "react";
import {
  approveAssistantAction,
  answerAssistantQuestions,
  isDeletedWorkspace,
  type DeletedWorkspace,
  WORKSPACE_DELETED,
  dismissAssistantAction,
  getAssistantSettings,
  type AssistantSettings,
  getConversation,
  retryAssistantTurn,
  saveAssistantNotes,
  sendToAssistant,
  setAssistantFocus,
  type AssistantFocus,
  type AssistantAction,
  type AutopilotGoal,
  type ChatTarget,
  type LaunchStage,
  type Conversation,
} from "../api/assistant";
import { ApiError } from "../api/client";
import { openAppWindow, webviewSnapshot, webviewSnapshotSupported } from "../ipc";
import { finishPlanning, getVision } from "../api/vision";
import { developerModeOn } from "../devMode";
import { getProject } from "../api/projects";
import { getGroup, isGroupScope } from "../api/groups";
import { listFeatures } from "../api/features";
import type {
  AssistantMode,
  Feature,
  Vision,
  VisionItem,
  VisionPlanning,
  VisionPriority,
} from "../api/types";
import { appliesItself, sayLevel, sayLevelInWords, saysApplied } from "./maykaSay";
import { Markdown } from "./Markdown";
import { useCatalogModels, useModelName, useSuggestedModel } from "./useModelName";
import { agentName, reloadAgents, useAgentList, useAgents } from "./useAgents";
import type { AgentRole } from "../api/types";
import { Agents } from "./Agents";
import { AgentLogin } from "./AgentLogin";
import { assistantGuidance, GUIDANCE } from "./setupGuidance";
import { appliedWhat, chooseAgent, choiceOverrides, type RoleChoice } from "./actionCard";
import {
  AssistantActivityLine,
  ChatLiveLine,
  liveLabel,
  TurnFailureControls,
} from "./AssistantActivity";
import { AppliedGroup } from "./AppliedGroup";
import {
  appsPageQuestion,
  deployAddress,
  SERVER_CARDS,
  ProjectPill,
  ServerCard,
  serverCardQuestion,
} from "./serverCards";
import { foldedEvent, groupHelpers, groupTurn } from "./appliedSummary";
import {
  appliedLine,
  dropRepeats,
  eventLine,
  settledLine,
  foldQuiet,
  groupLine,
  orderLine,
  type QuietEntry,
  type QuietLine,
} from "./quietLines";
import { QuietRow, QuietRun, QuietText } from "./QuietRow";
import { RunningStrip, type RunningItem } from "./RunningStrip";
import { ASSISTANT_CHANGED, OPEN_PLAN, WORK_CHANGED, WRITE_PLAN } from "./chatEvents";
import {
  chatPlanning,
  planChanges,
  planChangeShows,
  passedOverQuestions,
  heldCards,
  pinnedCard,
  planPhase,
  WRITE_THE_PLAN,
  someOf,
  type PlanChange,
} from "./planMode";
import { usePlanSwitch } from "./usePlanSwitch";
import { StopPlanDialog } from "./StopPlanDialog";
import { QuestionCards } from "./QuestionCards";
import {
  isLiveOrder,
  liveOrderProjects,
  ORDER_STATE_LABEL,
  workspaceOrders,
  type WorkSignals,
} from "./chatActivity";

const IDLE_POLL_MS = 20_000;
const POLL_MS = 2000;
const CALL_POLL_MS = 350;
// How long the call's picture stays on the project she chose for a reply.
const SHOW_MS = 12000;

export { ASSISTANT_CHANGED, WORK_CHANGED };
/** Asks the open project to show its Vision page. */
export const OPEN_VISION = "commitarium:open-vision";
/** Opens the assistant, optionally with a message started in its composer. */
export const OPEN_ASSISTANT = "commitarium:open-assistant";
/** Opens a project (detail: its ID), as one the assistant created to plan. */
export const OPEN_PROJECT = "commitarium:open-project";
/** Opens a work order in its project (detail: both IDs), as the Inbox does. */
export const OPEN_ORDER = "commitarium:open-order";

const STEPS_LABEL: Record<string, string> = {
  full: "Full (plan, review)",
  planned: "Planned (no reviewer)",
  quick: "Quick change",
};

// A conversation with the assistant (ASSISTANT_PLAN.md): its messages, event
// lines, cards, live activity, and the composer. The window's drawer shows a
// scope's most recently used chat in it; Developer mode's chat shell
// (ADR-038) shows the chat the user picked as its main view.
/** Text of drafts the user left, by chat. */
const keptDrafts = new Map<string, string>();

function keepDraft(key: string, text: string) {
  if (text.trim()) keptDrafts.set(key, text);
  else keptDrafts.delete(key);
}

export function ChatView({
  scope,
  chat,
  title,
  variant = "page",
  open = true,
  onOpenChange,
  docked = false,
  onOpenOrder,
  projectNameOf,
  onGoalChange,
  onLaunchChange,
  onConversation,
  onMoved,
  onOpenChat,
  chatName,
  projectName,
  onCapturingChange,
  screenshot = false,
  chips,
  deaf = false,
  actions,
  onScreen = true,
  work,
  reveal,
  onRevealed,
  standing,
}: {
  scope: string;
  /** The chat to show; without one, the scope's most recently used chat. */
  chat?: string;
  /** This view holds the app's standing call (voice/standing.ts) and shows
   * only the call: `viewing` is the project on screen, told to her. */
  standing?: { viewing: string | null };
  /** A message to scroll to, as one a search found. */
  reveal?: string;
  onRevealed?: () => void;
  /** The drawer's title; a page shows the chat's own title. */
  title: string;
  /** In the window's drawer, or the main view of the chat shell. */
  variant?: "drawer" | "page";
  /** The drawer is open; it keeps loading while closed. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Beside the page rather than over it. */
  docked?: boolean;
  /** Opens a work order; in a workspace's chat, in the project its card
   * names. */
  onOpenOrder?: (featureId: string, projectId?: string) => void;
  /** A project's name, for a workspace chat's cards, which name theirs. */
  projectNameOf?: (projectId: string) => string | undefined;
  /** The conversation's autopilot goal while it is on, else null. */
  onGoalChange?: (goal: AutopilotGoal | null) => void;
  /** A new app's launch stage while it is planned or set up, else null. */
  onLaunchChange?: (stage: LaunchStage | null) => void;
  /** Each conversation as it loads. */
  onConversation?: (conversation: Conversation | null) => void;
  /** The chat moved into the app or project an approved card created
   * (ADR-038): the shell follows it there. */
  onMoved?: (scope: string, chat: string) => void;
  /** Opens another chat of the scope, as the one the project is planned in. */
  onOpenChat?: (chat: string) => void;
  /** Another chat's title, by its ID. */
  chatName?: (chat: string) => string | undefined;
  /** The project's name. */
  projectName?: string;
  /** While a screenshot is taken, so the drawer's button hides too. */
  onCapturingChange?: (capturing: boolean) => void;
  /** Offers "Take a screenshot and describe what to change": over an app's
   * own window, a capture of the app as the user sees it. */
  screenshot?: boolean;
  /** Whether the chat is on screen; a phone's top bar shows only its title. */
  onScreen?: boolean;
  /** A page's header: what goes before the mode, and the buttons at its end. */
  chips?: ReactNode;
  /** Another chat is the one on screen: requests to open the assistant
   * with a draft or a question are for that one. */
  deaf?: boolean;
  actions?: ReactNode;
  /** The work running and waiting on the user, for live work order cards. */
  work?: WorkSignals;
}) {
  const target: ChatTarget = useMemo(() => (chat ? { scope, chat } : scope), [scope, chat]);
  // A workspace's chat (grp_…) has no project of its own: each of its cards
  // names the project it acts on.
  const inGroup = isGroupScope(scope);
  const inProject = scope !== "commitarium" && !inGroup;
  const projectOf = (action: AssistantAction) =>
    inGroup && action.project_id
      ? (projectNameOf?.(action.project_id) ?? action.project_id)
      : undefined;
  const page = variant === "page";
  const holder = standing !== undefined;
  const viewing = useRef(standing?.viewing ?? null);
  viewing.current = standing?.viewing ?? null;
  // A slow answer for a chat the user has since left is dropped.
  const targetKey = chat ? `${scope}/${chat}` : scope;
  const shown = useRef(targetKey);
  shown.current = targetKey;
  const [conversation, setConversationState] = useState<Conversation | null>(null);
  // A helper's files just came back: the Outputs card reads again.
  const handedBack = conversation?.messages.filter((m) => m.outputs?.length).length ?? 0;
  useEffect(() => {
    if (handedBack > 0) window.dispatchEvent(new Event(OUTPUTS_CHANGED));
  }, [handedBack]);
  // The file beside the chat (H8): opened from a chip or the Outputs card,
  // or by itself once a helper this chat briefed makes its first file. Only
  // the chat page has it; the drawer opens files over the page.
  // It belongs to the chat it was opened in.
  const [panelOf, setPanelOf] = useState<{ chat: string; target: PanelTarget } | null>(null);
  const panel = panelOf?.chat === targetKey ? panelOf.target : null;
  const panelShown = page && panel !== null;
  // The cards fold while the file is beside the chat, and come back after.
  useEffect(() => {
    if (!panelShown) return;
    window.dispatchEvent(new CustomEvent(OUTPUT_PANEL, { detail: { open: true } }));
    return () => {
      window.dispatchEvent(new CustomEvent(OUTPUT_PANEL, { detail: { open: false } }));
    };
  }, [panelShown]);
  const setPanel = useCallback(
    (next: PanelTarget | null) => setPanelOf(next ? { chat: shown.current, target: next } : null),
    [],
  );
  const sectionRef = useRef<HTMLElement | null>(null);
  // Helpers the panel opened on by itself, or the user closed it on.
  const panelSeen = useRef<Set<string>>(new Set());
  const atWorkIds = (conversation?.helpers_at_work ?? []).map((helper) => helper.id).join(",");
  const atWork = useMemo(() => new Set(atWorkIds ? atWorkIds.split(",") : []), [atWorkIds]);
  useEffect(() => {
    if (!page) return;
    const onOpen = (event: Event) => {
      const detail = (event as CustomEvent<OpenOutputDetail>).detail;
      // Only a chat that is showing takes it; else the card opens it itself.
      if (detail.owner !== scope || !sectionRef.current?.getClientRects().length) return;
      event.preventDefault();
      setPanel(detail.images?.length ? { images: detail.images } : { name: detail.name });
    };
    window.addEventListener(OPEN_OUTPUT, onOpen);
    return () => window.removeEventListener(OPEN_OUTPUT, onOpen);
  }, [page, scope, setPanel]);
  const panelOpen = panel !== null;
  useEffect(() => {
    if (!page || panelOpen || !atWorkIds) return;
    let gone = false;
    const look = async () => {
      const ids = atWorkIds.split(",").filter((id) => !panelSeen.current.has(id));
      if (ids.length === 0) return;
      const filesOf = new Map<string, HelperFile[]>();
      await Promise.all(
        ids.map((id) =>
          listHelperFiles(scope, id)
            .then((r) => filesOf.set(id, r.files ?? []))
            .catch(() => undefined),
        ),
      );
      const next = autoOpenTarget(ids, panelSeen.current, filesOf);
      if (gone || !next?.helper) return;
      panelSeen.current.add(next.helper);
      setPanel(next);
    };
    void look();
    const timer = setInterval(() => void look(), 4_000);
    return () => {
      gone = true;
      clearInterval(timer);
    };
  }, [page, panelOpen, atWorkIds, scope, setPanel]);
  const closePanel = useCallback(() => {
    setPanelOf((was) => {
      if (was?.target.helper) panelSeen.current.add(was.target.helper);
      return null;
    });
  }, []);
  // Work autopilot changed reloads the project's lists, as the user's own
  // approvals do.
  const autoApplied = useRef<number | null>(null);
  const setConversation = useCallback(
    (next: Conversation | null) => {
      setConversationState(next);
      onConversation?.(next);
      onGoalChange?.(next?.goal?.status === "active" ? next.goal : null);
      const stage = next?.launch?.stage;
      onLaunchChange?.(stage === "vision" || stage === "setup" ? stage : null);
      const applied =
        next?.actions.filter((a) => a.auto_tried && a.status === "applied").length ?? null;
      if (applied !== null && autoApplied.current !== null && applied > autoApplied.current) {
        window.dispatchEvent(new Event(WORK_CHANGED));
      }
      autoApplied.current = applied;
    },
    [onConversation, onGoalChange, onLaunchChange],
  );
  const [error, setError] = useState<string | null>(null);
  // A draft waits per chat while the user is in another chat or another
  // part of the app (until the app quits).
  // The call's holder keeps none of its own beside the chat on screen.
  const draftKey = `${standing ? "call" : variant}:${targetKey}`;
  const [draft, setDraft] = useState(() => keptDrafts.get(draftKey) ?? "");
  const draftNow = useRef(draft);
  draftNow.current = draft;
  const draftKeyNow = useRef(draftKey);
  useEffect(() => {
    if (draftKeyNow.current === draftKey) return;
    keepDraft(draftKeyNow.current, draftNow.current);
    draftKeyNow.current = draftKey;
    setDraft(keptDrafts.get(draftKey) ?? "");
  }, [draftKey]);
  const composerMounted = useRef(true);
  useEffect(() => {
    composerMounted.current = true;
    return () => {
      composerMounted.current = false;
      keepDraft(draftKeyNow.current, draftNow.current);
    };
  }, []);
  // The top-level conversation's files are its own; a project's are the
  // project's documents.
  const attachments = useAttachments(scope, draftKey);
  const [sending, setSending] = useState(false);
  // The screenshot button shows where the window can be captured; while it
  // is, the assistant hides, so the image is only the app.
  const [captureSupported, setCaptureSupported] = useState(false);
  const canCapture = screenshot && captureSupported;
  const [capturing, setCapturing] = useState(false);
  useEffect(() => onCapturingChange?.(capturing), [capturing, onCapturingChange]);
  const [askChange, setAskChange] = useState(false);
  useEffect(() => {
    webviewSnapshotSupported()
      .then(setCaptureSupported)
      .catch(() => setCaptureSupported(false));
  }, []);
  const phoneShot = onPhone();
  const takeScreenshot = async () => {
    setError(null);
    try {
      const shot = await captureScreenshot({
        // On a phone the picture is of the app under the chat: nothing of
        // the chat is in it, so nothing needs to step aside.
        hide: phoneShot ? () => undefined : setCapturing,
        painted: nextPaint,
        snapshot: webviewSnapshot,
      });
      attachments.add([shot]);
      setAskChange(true);
      composerRef.current?.focus();
    } catch (e) {
      setError(`The screenshot could not be taken: ${describe(e)}`);
    }
  };
  const [notesOpen, setNotesOpen] = useState(false);
  // On a phone the chat's title sits in the app's top bar (PHONE_TITLE), and
  // its project, level and Notes move to the line under the composer.
  const phone = usePhone();
  const [titleSlot, setTitleSlot] = useState<HTMLElement | null>(null);
  useEffect(() => {
    setTitleSlot(phone && onScreen ? document.getElementById(PHONE_TITLE) : null);
  }, [phone, onScreen]);
  const chatRef = useRef<HTMLDivElement | null>(null);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  // Set when the drawer is opened with a started message ("I'd like a new
  // app: "), so the cursor lands after it, ready to type.
  const caretToEnd = useRef(false);

  // What the user must set up before the assistant can answer (ADR-027): an
  // agent, then the assistant's choice of one. The Agents page opens over the
  // drawer, so it works in an app's own window too.
  const agents = useAgentList();
  const [settings, setSettings] = useState<AssistantSettings | null>(null);
  const guidance = assistantGuidance(agents, settings);
  const [setUp, setSetUp] = useState<null | "agents" | "assistant">(null);

  // The level of Mayka's say in the project (ADR-041): under Build
  // everything a card is only what needs the user, asked plainly. Read when
  // the scope changes and when the assistant reloads.
  const [level, setLevel] = useState<AssistantMode | null>(null);
  const loadLevel = useCallback(() => {
    if (scope === "commitarium") {
      setLevel(null);
      return;
    }
    if (isGroupScope(scope)) {
      getGroup(scope)
        .then((group) => setLevel(group.assistant_mode))
        .catch(() => undefined);
      return;
    }
    getProject(scope)
      .then((project) => setLevel(sayLevel(project)))
      .catch(() => undefined);
  }, [scope]);
  useEffect(() => {
    setLevel(null);
    loadLevel();
    window.addEventListener(ASSISTANT_CHANGED, loadLevel);
    return () => window.removeEventListener(ASSISTANT_CHANGED, loadLevel);
  }, [loadLevel]);
  // Her say may change the level as she records what the user told her.
  const said = saysApplied(conversation?.actions ?? []);
  useEffect(() => {
    if (said) loadLevel();
  }, [said, loadLevel]);
  const buildsEverything = level === "builds";

  // Vision items by ID, labelled "P0.2 Title", for the cards.
  const [visionItems, setVisionItems] = useState<Map<string, string>>(new Map());
  // How the project's vision is planned (planning mode, ADR-039): null
  // without a vision.
  const [planned, setPlanned] = useState<{ planning?: VisionPlanning } | null>(null);
  const showVision = useCallback((vision: Vision) => {
    setVisionItems(visionLabels(vision.plan.priorities));
    setPlanned({ planning: vision.planning });
  }, []);
  // The project's work orders by ID, for the live cards of the work the
  // assistant created or started.
  const live = work !== undefined;
  const [orders, setOrders] = useState<Map<string, Feature>>(new Map());
  const load = useCallback(async () => {
    getAssistantSettings()
      .then(setSettings)
      .catch(() => undefined);
    let next: Conversation | null = null;
    try {
      next = await getConversation(target);
      if (shown.current !== targetKey) return;
      setConversation(next);
      setError(null);
    } catch (e) {
      if (shown.current === targetKey) setError(describe(e));
    }
    if (inGroup && live && next) {
      // A workspace's chat follows work orders in several projects: each
      // project's list is read for the cards that name it.
      const actions = next.actions;
      const lists = await Promise.all(
        liveOrderProjects(actions).map((projectId) =>
          listFeatures(projectId)
            .then((features) => [projectId, features] as const)
            .catch(() => null),
        ),
      );
      if (shown.current === targetKey) {
        const byProject = new Map(lists.filter((entry) => entry !== null));
        setOrders(workspaceOrders(actions, byProject));
      }
    }
    if (inProject) {
      getVision(scope)
        .then(showVision)
        .catch(() => {
          setVisionItems(new Map());
          setPlanned(null);
        });
      if (live) {
        listFeatures(scope)
          .then((features) => {
            if (shown.current === targetKey) setOrders(new Map(features.map((f) => [f.id, f])));
          })
          .catch(() => undefined);
      }
    } else {
      setPlanned(null);
    }
  }, [scope, inProject, inGroup, target, targetKey, live, setConversation, showVision]);

  // A plan is Mayka's to open (ADR-043); the chat it is open in pins it
  // above the message box, with the ways to build it or drop it.
  const chatId = chat ?? conversation?.chat;
  const planning = chatPlanning(planned, chatId);
  const plan = usePlanSwitch(scope, projectName ?? "", chatId, planning, {
    onChanged: (vision) => (vision ? showVision(vision) : setPlanned(null)),
    onError: setError,
  });
  // Shown whatever the mode: an open plan holds her work either way.
  const planHere = inProject && planning.kind === "here";
  // The project's cards beside the chat follow a plan she opened, or built
  // on the user's spoken yes: each such step that lands reloads them.
  const planSteps = (conversation?.actions ?? []).filter(
    (action) =>
      (action.type === "start_planning" || action.type === "build_plan") &&
      action.status === "applied",
  ).length;
  const planStepsSeen = useRef<{ chat: string; steps: number } | null>(null);
  useEffect(() => {
    if (!conversation) return;
    const seen = planStepsSeen.current;
    planStepsSeen.current = { chat: targetKey, steps: planSteps };
    if (seen && seen.chat === targetKey && planSteps > seen.steps) {
      window.dispatchEvent(new Event(WORK_CHANGED));
    }
  }, [conversation, targetKey, planSteps]);

  useEffect(() => {
    const reload = () => void load();
    window.addEventListener(ASSISTANT_CHANGED, reload);
    // Live work order cards follow the work as it changes.
    if (live) window.addEventListener(WORK_CHANGED, reload);
    return () => {
      window.removeEventListener(ASSISTANT_CHANGED, reload);
      window.removeEventListener(WORK_CHANGED, reload);
    };
  }, [load, live]);

  // Opened on an item (ADR-035): the conversation is focused on it and the
  // message that starts it is sent. One for a project the app is about to
  // open waits until the drawer follows it there.
  const pendingFocus = useRef<{ focus: AssistantFocus; send?: string; scope?: string } | null>(
    null,
  );
  const focusOn = useCallback(
    async (focus: AssistantFocus, send?: string) => {
      setError(null);
      try {
        setConversation(await setAssistantFocus(target, focus));
        if (send) setConversation(await sendToAssistant(target, send, crypto.randomUUID()));
      } catch (e) {
        setError(describe(e));
      }
    },
    [target, setConversation],
  );
  useEffect(() => {
    const pending = pendingFocus.current;
    if (!pending || (pending.scope && pending.scope !== scope)) return;
    pendingFocus.current = null;
    void focusOn(pending.focus, pending.send);
  }, [scope, focusOn]);

  useEffect(() => {
    // The call's holder shows no chat: the chat on screen answers. So does
    // Mayka's drawer, over a chat that lies under Apps or Marketplace.
    if (holder || deaf) return;
    const openWith = (event: Event) => {
      const detail = (
        event as CustomEvent<{
          draft?: string;
          focus?: AssistantFocus;
          send?: string;
          scope?: string;
        }>
      ).detail;
      if (detail?.draft) {
        setDraft(detail.draft);
        caretToEnd.current = true;
      }
      if (detail?.focus) {
        if (detail.scope && detail.scope !== scope) {
          pendingFocus.current = { focus: detail.focus, send: detail.send, scope: detail.scope };
        } else {
          void focusOn(detail.focus, detail.send);
        }
      }
      onOpenChange?.(true);
    };
    window.addEventListener(OPEN_ASSISTANT, openWith);
    return () => window.removeEventListener(OPEN_ASSISTANT, openWith);
  }, [onOpenChange, scope, focusOn, holder, deaf]);

  useEffect(() => {
    const composer = composerRef.current;
    if (!caretToEnd.current || !open || !composer) return;
    caretToEnd.current = false;
    composer.focus();
    composer.setSelectionRange(draft.length, draft.length);
  }, [draft, open]);

  useEffect(() => {
    setConversation(null);
    setNotesOpen(false);
    setOrders(new Map());
    void load();
  }, [load, setConversation]);

  const running = conversation?.status === "running";
  // On a call what the user says is sent as it is heard, and her reply is
  // said as it is written (src/voice).
  const call = useCall(
    targetKey,
    conversation,
    useCallback(
      async (text: string) => {
        const key = crypto.randomUUID();
        // A server from before a mark refuses it: the words still reach
        // her, without where the user is, and at worst as written ones.
        const tries = [
          () => sendToAssistant(target, text, key, [], true, viewing.current),
          () => sendToAssistant(target, text, key, [], true),
          () => sendToAssistant(target, text, key),
        ].slice(viewing.current ? 0 : 1);
        for (const [index, send] of tries.entries()) {
          try {
            setConversation(await send());
            break;
          } catch (e) {
            const last = index === tries.length - 1;
            if (last || !(e instanceof ApiError) || e.status !== 400) throw e;
          }
        }
        // The same chat on screen shows it without waiting for its look.
        if (holder) window.dispatchEvent(new Event(ASSISTANT_CHANGED));
      },
      [target, setConversation, holder],
    ),
    useCallback(
      async (cards: string[]) => {
        // A spoken yes is the approve button's tap; what may be approved
        // this way is the server's to say (conversations/voice.go).
        for (const card of cards) {
          // Deleting a workspace is never approved aloud, so a conversation.
          setConversation(
            (await approveAssistantAction(target, card, { start: true })) as Conversation,
          );
        }
        window.dispatchEvent(new Event(WORK_CHANGED));
      },
      [target, setConversation],
    ),
    // The app's standing call stays on while the user works: on a computer
    // it stands by after a silence. A phone's call always listens.
    holder && !onPhone(),
  );
  const calling = call.state !== "off";
  // Where the app holds one call for every page, this chat has none of its
  // own: its Call Mayka asks for that one.
  const app = useStanding();
  const elsewhere = app.held && !holder;
  useEffect(() => {
    if (!holder) return;
    holdStanding(true);
    return () => holdStanding(false);
  }, [holder]);
  useEffect(() => {
    if (holder) setStandingOn(calling);
  }, [holder, calling]);
  const callable = call.available;
  useEffect(() => {
    if (holder) setStandingCan(callable);
  }, [holder, callable]);
  // A call anywhere has the microphone and her voice.
  const onCall = calling || (elsewhere && app.on);
  // Saying a message: each remark joins the draft, to read over and send.
  const callingNow = useRef(calling);
  callingNow.current = onCall;
  // The chat a message is being said in. Words that land after another chat
  // took its place (the last remark is made out a moment after the stop) go
  // to the draft kept for their own chat.
  const dictatedIn = useRef(draftKey);
  const dictation = useDictation(
    useCallback((text: string) => {
      const add = (draft: string) => (draft.trim() ? `${draft.trimEnd()} ${text}` : text);
      if (dictatedIn.current === draftKeyNow.current) setDraft(add);
      else keepDraft(dictatedIn.current, add(keptDrafts.get(dictatedIn.current) ?? ""));
    }, []),
    // A call that begins takes the microphone over as it is.
    useCallback(() => callingNow.current, []),
  );
  const stopDictation = dictation.stop;
  const dictationOn = dictation.on;
  useEffect(() => {
    if (dictationOn) dictatedIn.current = draftKeyNow.current;
  }, [dictationOn]);
  useEffect(() => {
    if (onCall || !open) stopDictation();
  }, [onCall, open, stopDictation]);
  // A message being said belongs to its chat: another chat shown in its
  // place ends it, so its words do not land in the wrong draft.
  useEffect(() => () => stopDictation(), [draftKey, stopDictation]);
  const dictated = dictation.on && dictation.hearing;
  // Reading a reply aloud, when no call or dictation has the phone's voice.
  const readAloud = useReadAloud();
  const stopReading = readAloud.stop;
  const isReading = readAloud.reading !== null;
  const dictating = dictation.on;
  useEffect(() => {
    if (isReading && (onCall || dictating)) stopReading();
  }, [isReading, onCall, dictating, stopReading]);
  const aloud = readAloud.available && !onCall && !dictating ? readAloud : null;
  // A notification's Call Mayka button opens this chat on a call.
  const startCall = call.start;
  const canCall = call.available && !calling && open && conversation !== null;
  // What lands while the call is on is said on it (useCallAnnouncer).
  const announce = call.announce;
  useEffect(() => {
    if (!holder) return;
    const said = (event: Event) => announce((event as CustomEvent<string>).detail);
    window.addEventListener(ANNOUNCED, said);
    return () => window.removeEventListener(ANNOUNCED, said);
  }, [holder, announce]);
  // Asked for before her chat has loaded, the call starts once it has.
  const [standingAsked, setStandingAsked] = useState(false);
  useEffect(() => {
    if (!holder) return;
    const asked = () => setStandingAsked(true);
    window.addEventListener(STANDING_ASKED, asked);
    return () => window.removeEventListener(STANDING_ASKED, asked);
  }, [holder]);
  useEffect(() => {
    if (!standingAsked || !canCall) return;
    setStandingAsked(false);
    startCall();
  }, [standingAsked, canCall, startCall]);
  useEffect(() => {
    // Where the app holds the call, a call asked for here is that one.
    if (holder || (!canCall && !elsewhere)) return;
    const take = () => {
      if (!takeCallAsked(scope)) return;
      if (elsewhere) askStandingCall();
      else startCall();
    };
    take();
    window.addEventListener(CALL_ASKED, take);
    return () => window.removeEventListener(CALL_ASKED, take);
  }, [canCall, scope, startCall, holder, elsewhere]);
  // Quickly while it answers; slowly otherwise, for the turns that project
  // events start on their own. A call reads her reply as it grows, so it
  // looks more often still.
  useEffect(() => {
    const every = calling ? (running ? CALL_POLL_MS : POLL_MS) : running ? POLL_MS : IDLE_POLL_MS;
    const timer = setInterval(() => void load(), every);
    return () => clearInterval(timer);
  }, [running, calling, load]);

  const count = (conversation?.messages.length ?? 0) + (conversation?.queued?.length ?? 0);
  // The chat stays at its end while what it shows grows (cards and work
  // orders fill in after the messages) or its box shrinks, until the user
  // scrolls up to read. Only the user's own scrolling unpins it: layout
  // shifts scroll too, and WebKit has no scroll anchoring.
  const pinned = useRef(true);
  useEffect(() => {
    pinned.current = true;
  }, [targetKey]);
  useEffect(() => {
    const el = chatRef.current;
    if (!el) return;
    pinned.current = true;
    el.scrollTop = el.scrollHeight;
  }, [count, running, open, notesOpen]);
  const loaded = conversation !== null;
  const goal = conversation?.goal;
  const modelName = useModelName();
  useEffect(() => {
    const message = reveal
      ? chatRef.current?.querySelector(`[data-message="${CSS.escape(reveal)}"]`)
      : null;
    if (!message) return;
    pinned.current = false;
    message.scrollIntoView({ block: "center" });
    message.classList.add("msg--found");
    onRevealed?.();
  }, [reveal, conversation, onRevealed]);
  useEffect(() => {
    const el = chatRef.current;
    if (!el || !loaded) return;
    const stick = () => {
      if (pinned.current) el.scrollTop = el.scrollHeight;
    };
    const resized = new ResizeObserver(stick);
    const watch = () => {
      resized.disconnect();
      resized.observe(el);
      for (const child of el.children) resized.observe(child);
      stick();
    };
    const added = new MutationObserver(watch);
    added.observe(el, { childList: true });
    watch();
    const atEnd = () => el.scrollHeight - el.scrollTop - el.clientHeight < 48;
    // Dragging the scrollbar: its scrolls are the user's.
    let dragging = false;
    const onScroll = () => {
      if (dragging) pinned.current = atEnd();
      else if (atEnd()) pinned.current = true;
    };
    const onWheel = (e: WheelEvent) => {
      if (e.deltaY < 0) pinned.current = false;
      else if (atEnd()) pinned.current = true;
    };
    const onKey = (e: KeyboardEvent) => {
      if (["ArrowUp", "PageUp", "Home"].includes(e.key)) pinned.current = false;
    };
    const onDown = () => {
      dragging = true;
    };
    const onUp = () => {
      dragging = false;
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    el.addEventListener("wheel", onWheel, { passive: true });
    el.addEventListener("keydown", onKey);
    el.addEventListener("pointerdown", onDown);
    window.addEventListener("pointerup", onUp);
    return () => {
      resized.disconnect();
      added.disconnect();
      el.removeEventListener("scroll", onScroll);
      el.removeEventListener("wheel", onWheel);
      el.removeEventListener("keydown", onKey);
      el.removeEventListener("pointerdown", onDown);
      window.removeEventListener("pointerup", onUp);
    };
  }, [loaded]);

  // Not while a message is being said: its last words are not in yet. The
  // microphone is stopped first, and what was said then lands to be sent.
  const canSend =
    (!!draft.trim() || attachments.items.length > 0) && !dictation.on && !dictation.landing;
  // A message from a control rather than the composer (Write the plan)
  // leaves the user's draft as it is.
  // A sent draft is cleared where it was written, even when the user went
  // to another chat or part of the app while it was sending.
  const clearDraft = (key: string, files: boolean) => {
    if (composerMounted.current && draftKeyNow.current === key) {
      setDraft("");
      if (files) attachments.clear();
      return;
    }
    keptDrafts.delete(key);
    if (files) forgetKeptFiles(key);
  };
  const send = async (fixed?: string) => {
    const sentFrom = draftKey;
    const text = fixed ?? draft.trim();
    if (!fixed && !canSend) return;
    setSending(true);
    setError(null);
    try {
      const names = fixed ? [] : await attachments.upload();
      setConversation(await sendToAssistant(target, text, crypto.randomUUID(), names));
      if (!fixed) clearDraft(sentFrom, true);
      setAskChange(false);
    } catch (e) {
      if (e instanceof ApiError && (e.code === "no_agents" || e.code === "assistant_not_set_up")) {
        // The guidance shows what to set up; the message waits in the box.
        void reloadAgents().catch(() => undefined);
        void load();
      } else {
        setError(describe(e));
      }
    } finally {
      setSending(false);
    }
  };

  // The Plan card's and the Plan page's Write the plan send here, in the
  // chat that plans.
  const writePlan = useRef<() => void>(() => undefined);
  useEffect(() => {
    writePlan.current = () => {
      if (planning.kind === "here" && !sending) void send(WRITE_THE_PLAN);
    };
  });
  useEffect(() => {
    const write = () => writePlan.current();
    window.addEventListener(WRITE_PLAN, write);
    return () => window.removeEventListener(WRITE_PLAN, write);
  }, []);

  // What each plan update settled and changed, said in its line; one that
  // only moved the open questions or the step is not said.
  const changes = planChanges(conversation?.actions ?? []);
  const byMessage = new Map<string, AssistantAction[]>();
  for (const action of conversation?.actions ?? []) {
    if (action.type === "update_plan" && !planChangeShows(changes.get(action.id))) continue;
    byMessage.set(action.message_id, [...(byMessage.get(action.message_id) ?? []), action]);
  }

  // Questions the user has since written past fade, still answerable.
  const passedOver = passedOverQuestions(conversation?.messages ?? []);
  // Cards a newer one replaced, or that wait for Mayka's answer to a
  // message written after them, cannot be acted on.
  // What runs right now, pinned above the chat box: the project's work
  // orders under way, the helpers Mayka briefed and what she is looking up.
  // A work order counts from the project's list and from the chat's own
  // cards, so one runs here even before, or without, the list.
  const runningOrders = new Map<string, { title: string; state?: string; projectId?: string }>();
  if (work) {
    for (const action of conversation?.actions ?? []) {
      const id = action.work_order_id;
      if (id && work.running.has(id) && !orders.has(id)) {
        runningOrders.set(id, {
          title: appliedWhat(action.title) || action.title || id,
          projectId: action.project_id || undefined,
        });
      }
    }
    for (const order of orders.values()) {
      if (work.running.has(order.id)) {
        runningOrders.set(order.id, {
          title: order.title,
          state: ORDER_STATE_LABEL[order.state],
          projectId: order.project_id || undefined,
        });
      }
    }
  }
  // What waits for the user, for the call's picture: her cards not yet
  // approved, and the questions of her latest reply.
  const lastOfHers = conversation?.messages.filter((message) => message.role === "assistant").pop();
  const waitingCard = conversation?.actions?.find(
    (action) => action.status === "proposed" && !action.queued,
  );
  // A call has its own screen; the chat shows under a bar when asked for.
  const [callInChat, setCallInChat] = useState(false);
  const waitingForUser =
    (conversation?.actions?.filter((action) => action.status === "proposed" && !action.queued)
      .length ?? 0) + (lastOfHers?.questions?.some((question) => !question.answer) ? 1 : 0);
  const runningNow: RunningItem[] = [
    ...[...runningOrders].map(([id, order]) => ({
      key: id,
      text: order.title,
      // In a workspace's chat, the project it runs in.
      state: [order.state, inGroup && order.projectId && projectNameOf?.(order.projectId)]
        .filter(Boolean)
        .join(" · "),
      onOpen: onOpenOrder && (() => onOpenOrder(id, order.projectId)),
    })),
    ...(conversation?.helping ?? []).map((title, index) => ({
      key: `helper:${index}:${title}`,
      text: `Helper: ${title}`,
    })),
    ...(conversation?.researching ?? []).map((title, index) => ({
      key: `research:${index}:${title}`,
      text: `Looking up: ${title}`,
    })),
  ];
  // On a computer the call can move to a window of its own, with the chat
  // and the rest of the app free under it.
  // What waits, asked for from that window, shows over the app.
  const [decidingHere, setDecidingHere] = useState(false);
  // What the call's picture draws: the whole system around her, or the one
  // project the call is about; and the project she names or works in.
  const { map: systemMap, reload: reloadCallMap } = useCallMap(
    calling,
    inProject ? scope : undefined,
  );
  // Her cards that wait for a yes, by the project each acts on: that
  // project is amber in the picture, and its card can be settled there.
  const proposed = (conversation?.actions ?? []).filter(
    // Not one she takes herself: the chat gives that no card either.
    (action) => action.status === "proposed" && !action.queued && !appliesItself(action),
  );
  const askedIn = (action: AssistantAction) => action.project_id || (inProject ? scope : "");
  const asked = [...new Set(proposed.map(askedIn).filter(Boolean))].sort().join(" ");
  const held = heldCards(conversation?.messages ?? [], conversation?.actions ?? [], running);
  // In short, for the call's own window, which draws them itself.
  const asksNow = JSON.stringify(
    proposed.map((action): MapAsk => ({
      id: action.id,
      title: action.title,
      detail: action.description || undefined,
      project: askedIn(action) || undefined,
      inApp:
        Boolean(held.get(action.id)) ||
        (action.premium ?? []).length > 0 ||
        CARD_IN_APP.has(action.type) ||
        !action.title ||
        undefined,
    })),
  );
  const openQuestions = lastOfHers?.questions?.filter((question) => !question.answer) ?? [];
  const questionsNow = JSON.stringify(
    openQuestions.map((question): MapQuestion => ({
      message: lastOfHers?.id ?? "",
      id: question.id,
      text: question.text,
      options: question.options,
      suggested: question.suggested,
    })),
  );
  const callMap = useMemo(() => {
    const ids = new Set(asked.split(" ").filter(Boolean));
    return {
      ...systemMap,
      projects: systemMap.projects.map((project) =>
        ids.has(project.id) ? { ...project, asked: true } : project,
      ),
      asks: JSON.parse(asksNow) as MapAsk[],
      questions: JSON.parse(questionsNow) as MapQuestion[],
    };
  }, [systemMap, asked, asksNow, questionsNow]);
  const activity = conversation?.status === "running" ? conversation.activity : undefined;
  const working = activity?.detail ?? "";
  // In the order she said it: her remarks while working, then her answer.
  const saying = [
    ...(activity?.said ?? []),
    activity?.reply,
    call.state === "speaking" && !activity ? lastOfHers?.text : "",
  ]
    .filter(Boolean)
    .join(" ");
  // Hers to choose (show): the picture turns when a reply of this call
  // lands, and stays for a while. Her words are mostly said by then, so it
  // does not wait on the call still speaking; a reply from before is not
  // shown again.
  const [chosen, setChosen] = useState<{ show: string; inside: boolean } | null>(null);
  const seenReply = useRef<{ key: string; id: string | null } | null>(null);
  const herLast = lastOfHers?.id ?? null;
  const herShow = lastOfHers?.show ?? "";
  const herShowInside = lastOfHers?.show_inside ?? false;
  useEffect(() => {
    if (!conversation) return;
    const before = seenReply.current;
    seenReply.current = { key: targetKey, id: herLast };
    if (!before || before.key !== targetKey || before.id === herLast) return;
    setChosen(calling && herShow ? { show: herShow, inside: herShowInside } : null);
  }, [conversation, targetKey, herLast, herShow, herShowInside, calling]);
  useEffect(() => {
    if (!chosen) return;
    if (!calling) {
      setChosen(null);
      return;
    }
    const timer = setTimeout(() => setChosen(null), SHOW_MS);
    return () => clearTimeout(timer);
  }, [chosen, calling]);
  const show = chosen?.show ?? "";
  const showInside = chosen?.inside ?? false;
  const focusNow = useMemo(
    () => (inProject ? null : callFocus(callMap.projects, working, show, showInside)),
    [inProject, callMap, working, show, showInside],
  );
  // The projects her words name light up where they are.
  const namedNow = inProject ? "" : callNamed(callMap.projects, saying).join(" ");
  const pictureLit = useMemo(() => namedNow.split(" ").filter(Boolean), [namedNow]);
  const callFocusProject = focusNow?.project;
  const callFocusMode = focusNow?.mode;
  const pictureFocus = useMemo(
    () =>
      callFocusProject && callFocusMode ? { project: callFocusProject, mode: callFocusMode } : null,
    [callFocusProject, callFocusMode],
  );
  // What the user pressed in the call's picture, here or in its own window.
  const doDeed = useRef<(deed: CallDeed) => Promise<void>>(async () => {});
  doDeed.current = async (deed) => {
    const chat = chatId ? { scope, chat: chatId } : null;
    if (deed.do === "wait") {
      await settleWait(deed.wait, deed.how);
      window.dispatchEvent(new Event(WORK_CHANGED));
      reloadCallMap();
    } else if (deed.do === "card") {
      const settled = deed.yes
        ? // As the chat's own button: a new work order starts.
          await approveAssistantAction(target, deed.id, { start: true, confirm_premium: false })
        : await dismissAssistantAction(target, deed.id);
      if (!isDeletedWorkspace(settled)) setConversation(settled);
      window.dispatchEvent(new Event(WORK_CHANGED));
      reloadCallMap();
    } else if (chat) {
      setConversation(await answerAssistantQuestions(chat, deed.message, deed.answers));
    }
  };
  const openFromCall = useCallback((project: string, order?: string) => {
    setCallInChat(true);
    window.dispatchEvent(
      order
        ? new CustomEvent(OPEN_ORDER, { detail: { project, order } })
        : new CustomEvent(OPEN_PROJECT, { detail: project }),
    );
  }, []);
  const callWindow = useCallWindow(
    call,
    callMap,
    pictureFocus,
    pictureLit,
    inProject ? scope : undefined,
    waitingForUser,
    () =>
      // Asked for a moment after it was settled, there is nothing to show.
      setDecidingHere(waitingForUser > 0),
    openFromCall,
    (deed) => doDeed.current(deed),
  );
  const liveNow = conversation ? liveLabel(conversation, runningOrders.size) : "";

  // What Mayka took is a line from the moment she proposes it, with no card
  // to approve in the gap before it is applied; what she asked for, or what a
  // hard limit left for the user, is a card. The backend's fields decide it
  // (appliesItself); a created app or project that did not start keeps its
  // card, with Try again.
  const asLine = appliesItself;
  // The helpers Mayka briefed that are still at work, by their task.
  const helping = new Set(conversation?.helping ?? []);
  const helperWorking = (action: AssistantAction) =>
    action.type === "delegate" && helping.has(action.title);
  // A turn's work actions fold into one summary line, and so do its helpers
  // at work; the autopilot lines that repeat them are not shown again.
  const turnPieces = new Map(
    [...byMessage].map(([messageId, actions]) => [
      messageId,
      groupHelpers(groupTurn(actions, asLine), (action) => asLine(action) && helperWorking(action)),
    ]),
  );
  const groupedTitles = new Set(
    [...turnPieces.values()].flatMap((pieces) =>
      pieces.flatMap((piece) =>
        piece.kind === "group" ? piece.items.map((item) => item.title.toLowerCase()) : [],
      ),
    ),
  );
  // The latest written plan's "Plan drafted · Open" stays in view.
  const latestPlanDocument = [...(conversation?.actions ?? [])]
    .reverse()
    .find(
      (action) =>
        action.type === "update_plan" &&
        action.status === "applied" &&
        !!changes.get(action.id)?.document,
    )?.id;
  // A work order created and then started has a card for each: its line
  // shows once, at its latest card, beside the latest news about it.
  const lastLiveCard = new Map<string, string>();
  for (const action of conversation?.actions ?? []) {
    if (isLiveOrder(action)) lastLiveCard.set(action.work_order_id, action.id);
  }
  const turnEntries = (messageId: string): QuietEntry<ReactElement>[] =>
    (turnPieces.get(messageId) ?? [])
      .map((piece): QuietEntry<ReactElement> | null => {
        if (piece.kind === "helpers") {
          // Still at work: the strip above the chat box says so.
          const line: QuietLine = {
            tone: "done",
            kind: "helper",
            count: piece.items.length,
            text: piece.summary,
          };
          return {
            quiet: line,
            node: (
              <AppliedGroup
                key={piece.actions[0].id}
                summary={piece.summary}
                items={piece.items}
                tone="done"
              />
            ),
          };
        }
        if (piece.kind === "group") {
          const line = groupLine(piece);
          return {
            quiet: line,
            node: (
              <AppliedGroup
                key={piece.actions[0].id}
                summary={piece.summary}
                items={piece.items}
                tone={line.tone}
                onOpenOrder={onOpenOrder}
                projectNameOf={inGroup ? projectNameOf : undefined}
              />
            ),
          };
        }
        const action = piece.action;
        if (work && isLiveOrder(action)) {
          const id = action.work_order_id;
          if (lastLiveCard.get(id) !== action.id) return null;
          const order = orders.get(id);
          const running = work.running.has(id);
          const waiting = !running && work.waiting.has(id);
          const title = order?.title ?? (appliedWhat(action.title) || action.title || id);
          const state = waiting ? "Waits for you" : order ? ORDER_STATE_LABEL[order.state] : "";
          const flagsOff = { running: false, waiting: false, done: false };
          // While it runs the line only marks where it started; the strip
          // above the chat box shows it running and where it stands.
          const line = running
            ? {
                ...orderLine(`Started: ${title}`, "", flagsOff),
                // Not folded away with what is done.
                pinned: true,
              }
            : orderLine(title, state, {
                running,
                waiting,
                done: order?.state === "completed" || order?.state === "cancelled",
              });
          return {
            quiet: line,
            node: (
              <QuietRow
                key={action.id}
                tone={line.tone}
                title={action.reason ? `Why: ${action.reason}` : undefined}
              >
                {onOpenOrder ? (
                  <button
                    className="quiet__order"
                    onClick={() => onOpenOrder(id, action.project_id || undefined)}
                  >
                    {line.text} ›
                  </button>
                ) : (
                  line.text
                )}
                <ProjectTag name={projectOf(action)} />
              </QuietRow>
            ),
          };
        }
        if (!asLine(action)) return { block: renderAction(action) };
        const running =
          (action.type === "research" &&
            (conversation?.researching ?? []).includes(action.title)) ||
          helperWorking(action);
        const change = changes.get(action.id);
        const line = appliedLine(action, change, running);
        if (action.id === latestPlanDocument) line.pinned = true;
        return {
          quiet: line,
          node: (
            <AppliedLine
              key={action.id}
              action={action}
              line={line}
              change={change}
              running={running}
              project={projectOf(action)}
            />
          ),
        };
      })
      .filter((entry): entry is QuietEntry<ReactElement> => entry !== null);

  // The oldest card that waits for the user stays above the message box
  // once the chat has moved past it, so it is not lost up the thread.
  const pinnedHere = pinnedCard(
    conversation?.messages ?? [],
    (conversation?.actions ?? []).filter(
      (action) => !action.queued && !asLine(action) && !held.has(action.id),
    ),
  );
  const showCard = (id: string) => {
    const card = chatRef.current?.querySelector(`[data-action="${CSS.escape(id)}"]`);
    if (!card) return;
    // Leaves the end of the chat, so new lines do not pull it back.
    pinned.current = false;
    (card.firstElementChild ?? card).scrollIntoView({ block: "center", behavior: "smooth" });
  };
  // A card for what is not a quiet line: an action card.
  const renderAction = (action: AssistantAction) => (
    // Named for "Show in the chat"; it adds no box of its own.
    <div key={action.id} data-action={action.id} style={{ display: "contents" }}>
      <ActionCard
        scope={target}
        action={action}
        onChanged={setConversation}
        onMoved={onMoved}
        onOpenOrder={onOpenOrder}
        visionLabel={visionItems.get(action.vision_item_id)}
        project={projectOf(action)}
        plain={buildsEverything}
        held={held.get(action.id)}
      />
    </div>
  );

  // The chat's rows in order: messages and cards as they are, and the quiet
  // lines between them deduplicated and folded into runs (quietLines.ts).
  const chatEntries: QuietEntry<ReactElement>[] = [];
  // The first look at an imported project ends with a card that offers to
  // let Mayka build everything, under her reply to it, while her say is Ask
  // first.
  let firstLookPending = false;
  const messages = conversation?.messages ?? [];
  // Notes two of Mayka's replies back are settled: the chat has moved on.
  // Two, not one: a note that lands while she writes a reply sits before
  // that reply, which never heard it; the next one has.
  const replies = messages.flatMap((message, at) => (message.role === "assistant" ? [at] : []));
  const settledBefore = replies.length > 1 ? replies[replies.length - 2] : -1;
  for (const [at, message] of messages.entries()) {
    if (message.role === "event" && message.text === FIRST_LOOK_NOTE) firstLookPending = true;
    const settle = (line: QuietLine) => (at < settledBefore ? settledLine(line) : line);
    if (message.role === "event") {
      if (foldedEvent(message.text, groupedTitles)) continue;
      if (conversation?.failure?.message_id === message.id) {
        chatEntries.push({
          block: (
            <div key={message.id}>
              <QuietRow tone="failed">{message.text}</QuietRow>
              {!running && (
                <TurnFailureControls
                  detail={conversation.failure.detail}
                  developer={developerModeOn()}
                  onRetry={() =>
                    retryAssistantTurn(target)
                      .then(setConversation)
                      .catch((e) => setError(describe(e)))
                  }
                />
              )}
            </div>
          ),
        });
      } else if (message.outputs?.length) {
        // A helper's files stay under its line, to open from the chat.
        chatEntries.push({
          block: (
            <div key={message.id}>
              <QuietText line={settle(eventLine(message.text))} />
              <OutputChips
                owner={scope}
                names={message.outputs}
                onOpen={page ? (name) => setPanel({ name }) : undefined}
                onOpenImages={page ? (images) => setPanel({ images }) : undefined}
              />
            </div>
          ),
        });
      } else {
        const line = settle(eventLine(message.text));
        chatEntries.push({ quiet: line, node: <QuietText key={message.id} line={line} /> });
      }
    } else {
      chatEntries.push({
        block: (
          <div
            key={message.id}
            data-message={message.id}
            className={`msg ${message.role === "user" ? "msg--user" : "msg--lead msg--plain"}`}
          >
            {message.role === "user" && <span className="msg__who">You</span>}
            <div className="msg__text">
              <Markdown text={message.text} />
              <SentAttachments owner={scope} names={message.attachments} />
            </div>
            {message.role === "assistant" && message.text.trim() && (
              <MessageTools id={message.id} text={message.text} aloud={aloud} />
            )}
          </div>
        ),
      });
      if (message.role === "assistant" && !!message.questions?.length) {
        chatEntries.push({
          block: (
            <QuestionCards
              key={`${message.id}:questions`}
              target={chatId ? { scope, chat: chatId } : null}
              messageId={message.id}
              questions={message.questions}
              passedOver={passedOver.has(message.id)}
              onChanged={setConversation}
            />
          ),
        });
      }
    }
    // A helper's result comes back as a card under its event line.
    chatEntries.push(...turnEntries(message.id));
    if (firstLookPending && message.role === "assistant") {
      firstLookPending = false;
      if (level === "assists" && inProject) {
        chatEntries.push({
          block: <BuildEverythingCard key={`${message.id}:build-everything`} projectId={scope} />,
        });
      }
    }
  }
  // Mayka has what she needs and the draft is still to write.
  const latest = conversation?.messages[conversation.messages.length - 1];
  const offerDraft =
    planning.kind === "here" &&
    !running &&
    !sending &&
    latest?.role === "assistant" &&
    planned?.planning?.step === "review" &&
    planned.planning.open_questions.length === 0 &&
    planPhase(planned.planning) === "talking";
  const chatRows: ReactNode[] = [];
  let quietStack: ReactElement[] = [];
  const flushQuiet = () => {
    if (quietStack.length > 0) {
      chatRows.push(
        <div key={`quiet:${quietStack[0].key}`} className="quiet-stack">
          {quietStack}
        </div>,
      );
    }
    quietStack = [];
  };
  for (const segment of foldQuiet(dropRepeats(chatEntries))) {
    if (segment.kind === "block") {
      flushQuiet();
      chatRows.push(segment.node);
    } else if (segment.kind === "line") {
      quietStack.push(segment.node);
    } else {
      quietStack.push(
        <QuietRun
          key={`run:${segment.lines[0].node.key}`}
          summary={segment.summary}
          tone={segment.tone}
        >
          {segment.lines.map((item) => item.node)}
        </QuietRun>,
      );
    }
  }
  flushQuiet();

  // Her say's level.
  const meta = (
    <>
      {level && (
        <span
          className="pill assistant-drawer__mode"
          title={`${sayLevelInWords(level).description} Change it in ${inGroup ? "Workspace" : "Project"} settings, or tell her.`}
        >
          {sayLevelInWords(level).label}
        </span>
      )}
    </>
  );
  const notesButton = (
    <button
      className={`ghost ${notesOpen ? "ghost--on" : ""}`}
      onClick={() => setNotesOpen((v) => !v)}
    >
      Notes
    </button>
  );

  const header =
    page && phone ? (
      <>
        {titleSlot &&
          createPortal(
            <>
              {projectName && <span className="phonebar__project">{projectName}</span>}
              <span className="phonebar__chat">{conversation?.title || title}</span>
            </>,
            titleSlot,
          )}
        <header className="chat-view__head chat-view__head--phone">
          {actions}
          {/* The line under the composer holds Notes; open, the composer is gone. */}
          {notesOpen && (
            <button className="ghost" onClick={() => setNotesOpen(false)}>
              ← Back to chat
            </button>
          )}
        </header>
      </>
    ) : page ? (
      <header className="chat-view__head">
        <div className="chat-view__names">
          {projectName && <span className="chat-view__project">{projectName}</span>}
          <h1 className="chat-view__title" title={conversation?.title || title}>
            {conversation?.title || title}
          </h1>
        </div>
        {chips}
        {meta}
        <span className="chat-view__spacer" />
        {notesButton}
        {actions}
      </header>
    ) : (
      <header className="assistant-drawer__head">
        {/* The project is the title: the drawer itself is the assistant. */}
        <div className="assistant-drawer__top">
          <strong className="assistant-drawer__title" title={title}>
            {title}
          </strong>
          {notesButton}
        </div>
        {level && <div className="assistant-drawer__meta">{meta}</div>}
      </header>
    );

  // The call's bar and its screen: in the composer of the chat the call is
  // in, or over the app for the standing call.
  const callBar = calling && (callInChat || callWindow.on) && (
    <CallBar
      call={call}
      map={callMap}
      only={inProject ? scope : undefined}
      waiting={waitingForUser}
      onOpen={() => {
        callWindow.close();
        setCallInChat(false);
      }}
    />
  );
  const decision = !calling ? null : waitingCard ? (
    renderAction(waitingCard)
  ) : lastOfHers?.questions?.some((question) => !question.answer) ? (
    <QuestionCards
      target={chatId ? { scope, chat: chatId } : null}
      messageId={lastOfHers.id}
      questions={lastOfHers.questions}
      onChanged={setConversation}
    />
  ) : null;
  // Settled, or the call back in the app: nothing is left to show here.
  const undecided = decision !== null;
  const inWindow = callWindow.on;
  useEffect(() => {
    if (!undecided || !inWindow) setDecidingHere(false);
  }, [undecided, inWindow]);
  // The app's Call Mayka button, pressed while the call is on: its window
  // comes forward, or its screen comes back over the app.
  const windowOn = callWindow.on;
  const windowOpen = callWindow.open;
  useEffect(() => {
    if (!holder) return;
    const shown = () => (windowOn ? windowOpen() : setCallInChat(false));
    window.addEventListener(STANDING_SHOWN, shown);
    return () => window.removeEventListener(STANDING_SHOWN, shown);
  }, [holder, windowOn, windowOpen]);
  const callDecision = callWindow.on && decidingHere && decision && (
    <CallDecision decision={decision} onClose={() => setDecidingHere(false)} />
  );
  const callScreen = calling && !callInChat && !callWindow.on && (
    <CallScreen
      call={call}
      map={callMap}
      focus={pictureFocus}
      lit={pictureLit}
      only={inProject ? scope : undefined}
      onOpenProject={inProject ? undefined : openFromCall}
      onDeed={(deed) => doDeed.current(deed)}
      decisionFor={(project) => {
        // The live one, where a newer proposal of hers replaced an older.
        const here = proposed.filter((action) => askedIn(action) === (project ?? ""));
        const card = here.find((action) => !held.get(action.id)) ?? here[0];
        // Her questions belong to no project: answered beside her.
        const asks = project === null && openQuestions.length > 0 && lastOfHers;
        if (!card && !asks) return null;
        return (
          <>
            {card && renderAction(card)}
            {asks && (
              <QuestionCards
                target={chatId ? { scope, chat: chatId } : null}
                messageId={lastOfHers.id}
                questions={lastOfHers.questions ?? []}
                onChanged={setConversation}
              />
            )}
          </>
        );
      }}
      waiting={waitingForUser}
      decision={decision}
      onChat={() => setCallInChat(true)}
      chatLabel={holder ? "Use the app" : undefined}
      onWindow={callWindow.can ? callWindow.open : undefined}
      onEnd={() => setCallInChat(false)}
    />
  );
  const body = !conversation ? (
    error ? (
      <div className="banner banner--error">{error}</div>
    ) : (
      <p className="muted">Loading…</p>
    )
  ) : notesOpen ? (
    <Notes scope={target} notes={conversation.notes} onSaved={setConversation} />
  ) : (
    <>
      <div className={`chat ${page ? "chat-view__chat" : "assistant-drawer__chat"}`} ref={chatRef}>
        {conversation.messages.length === 0 && (
          <p className="muted assistant__empty">
            {scope === "commitarium"
              ? page
                ? "Hi, I'm Mayka. Talk it through with me: research, sketch, or explain. When it turns into something to build, make it a project."
                : "Hi, I'm Mayka. Ask about your projects. Open a project to have me draft work there."
              : inGroup
                ? "Hi, I'm Mayka. Ask about this workspace's projects, or for a change in one of them. How much I do on my own is up to you: tell me, or change it in Workspace settings."
                : "Hi, I'm Mayka. Ask about the project or for a change. How much I do on my own is up to you: tell me, or change it in Project settings."}
          </p>
        )}
        {chatRows}
        {offerDraft && (
          <button className="assistant__suggest" onClick={() => void send(WRITE_THE_PLAN)}>
            Write the plan
          </button>
        )}
        {guidance && (
          <div className="banner banner--info assistant__setup">
            <span>{GUIDANCE[guidance].text}</span>
            <button
              className="primary"
              onClick={() => setSetUp(guidance === "add_agent" ? "agents" : "assistant")}
            >
              {GUIDANCE[guidance].action}
            </button>
          </div>
        )}
        {running ? (
          <AssistantActivityLine conversation={conversation} developer={developerModeOn()} />
        ) : (
          liveNow && <ChatLiveLine text={liveNow} />
        )}
        {!running && conversation.sign_in?.needs_user && (
          <SignInNotice
            agentId={conversation.sign_in.agent}
            agentName={agentName(agents ?? [], conversation.sign_in.agent)}
          />
        )}
        {(conversation.queued ?? []).map((message) => (
          <div key={message.id} className="assistant__turn assistant__turn--queued">
            <div className="msg msg--user">
              <span className="msg__who">You · queued</span>
              <div className="msg__text">
                <Markdown text={message.text} />
                <SentAttachments owner={scope} names={message.attachments} />
              </div>
            </div>
            <p className="muted note assistant__queued-note">Mayka answers when she's free.</p>
          </div>
        ))}
      </div>
      {error && <div className="banner banner--error">{error}</div>}
      {planning.kind === "elsewhere" && (
        <p className="muted assistant__planning-elsewhere">
          {"This project is being planned in "}
          {onOpenChat ? (
            <button className="linkish" onClick={() => onOpenChat(planning.chat)}>
              {chatName?.(planning.chat) || "another chat"}
            </button>
          ) : (
            chatName?.(planning.chat) || "another chat"
          )}
          . Nothing new is built from the plan until you press Build it there.
        </p>
      )}
      <RunningStrip items={runningNow} />
      {planHere && (
        <PlanBar
          projectId={scope}
          round={planning.kind === "here" && planning.round}
          drafted={planPhase(planned?.planning) === "drafted"}
          busy={sending || plan.busy}
          onWrite={() => void send(WRITE_THE_PLAN)}
          onDrop={() => void plan.toggle()}
          onError={setError}
        />
      )}
      {pinnedHere && (
        <div className="chat-pin">
          <p className="chat-pin__head muted note">
            {pinnedHere.count > 1 ? `Waits for you · 1 of ${pinnedHere.count}` : "Waits for you"}
            <button className="linkish" onClick={() => showCard(pinnedHere.action.id)}>
              Show in the chat
            </button>
          </p>
          {/* As in the chat, so nothing it lets the user choose is left out. */}
          <ActionCard
            key={pinnedHere.action.id}
            scope={target}
            action={pinnedHere.action}
            onChanged={setConversation}
            onMoved={onMoved}
            onOpenOrder={onOpenOrder}
            visionLabel={visionItems.get(pinnedHere.action.vision_item_id)}
            project={projectOf(pinnedHere.action)}
            plain={buildsEverything}
          />
        </div>
      )}
      <div
        className={`composer${attachments.dragging ? " composer--drop" : ""}`}
        {...attachments.dropProps}
      >
        {conversation.focus && (
          <div className="assistant__focus">
            <span className="pill" title="What this conversation is about">
              About: {conversation.focus.label}
            </span>
            <button
              className="ghost"
              aria-label="Clear what this conversation is about"
              onClick={() =>
                void setAssistantFocus(target, null)
                  .then(setConversation)
                  .catch((e) => setError(describe(e)))
              }
            >
              ×
            </button>
          </div>
        )}
        <WorkingList
          items={workingOn(conversation, SERVER_CARDS)}
          writing={conversation?.status === "running"}
        />
        {attachments.problem && <p className="note composer__problem">{attachments.problem}</p>}
        <AttachmentChips
          items={attachments.items}
          onRemove={attachments.remove}
          disabled={sending}
        />
        {sending && attachments.items.length > 0 && (
          <p className="muted note composer__hint" aria-live="polite">
            {uploadProgress(attachments.items)}
          </p>
        )}
        {call.problem && <p className="note composer__problem">{call.problem}</p>}
        {dictation.problem && <p className="note composer__problem">{dictation.problem}</p>}
        {!holder && callBar}
        {!holder && callScreen}
        {!holder && callDecision}
        <ComposerBox
          textareaRef={composerRef}
          // What is being said shows after the draft until it lands in it.
          value={dictated ? (draft.trim() ? `${draft.trimEnd()} ${dictated}` : dictated) : draft}
          backdrop={dictation.on ? <DictationWave /> : null}
          trailing={
            dictation.available && !onCall ? (
              <MicButton dictation={dictation} disabled={sending} />
            ) : null
          }
          // A phone's keyboard comes up with the focus, shifting the page:
          // there the user taps the box when they want to write.
          autoFocus={!phone}
          placeholder={
            askChange
              ? SCREENSHOT_PROMPT
              : running
                ? "Mayka is busy; write anyway, she answers next…"
                : page && scope === "commitarium"
                  ? "Talk it through…"
                  : "Ask Mayka…"
          }
          onChange={(text) => {
            if (!dictated) setDraft(text);
          }}
          onPaste={attachments.onPaste}
          onKeyDown={(e) => {
            if (e.key === "Escape") onOpenChange?.(false);
            if (e.key !== "Enter" || e.shiftKey) return;
            e.preventDefault();
            if (!sending && !plan.busy && !guidance && canSend) void send();
          }}
          disabled={sending}
          onFiles={attachments.add}
          options={[
            ...(call.available && !onCall
              ? [
                  {
                    label: "Call Mayka",
                    hint: elsewhere
                      ? "Talk to her about anything, on any page"
                      : "Talk instead of typing",
                    onSelect: elsewhere ? askStandingCall : call.start,
                  },
                ]
              : []),
            ...(canCapture
              ? [
                  {
                    label: "Screenshot the app",
                    hint: "Show Mayka what to change",
                    onSelect: () => void takeScreenshot(),
                  },
                ]
              : []),
            ...(planHere
              ? [
                  planPhase(planned?.planning) === "drafted"
                    ? {
                        label: "Open the plan",
                        hint: "Review the draft, then Build it",
                        onSelect: () => window.dispatchEvent(new Event(OPEN_PLAN)),
                      }
                    : {
                        label: "Write the plan",
                        hint: "Have Mayka write the first draft now",
                        onSelect: () => void send(WRITE_THE_PLAN),
                      },
                ]
              : []),
          ]}
          onSubmit={() => void send()}
          submitDisabled={sending || plan.busy || !!guidance || !canSend}
          submitLabel={sending ? "Sending…" : "Send"}
        />
        {page && conversation && (
          <div className="composer__status">
            <button
              className="composer__who"
              onClick={() => setSetUp("assistant")}
              title="Mayka's settings"
            >
              Mayka
            </button>
            {conversation.model && <span>{modelName(conversation.model)}</span>}
            {phone && meta}
            {phone && notesButton}
            {goal?.status === "active" && (
              <span className="pill composer__autopilot">
                Autopilot · {goal.title} · {goal.items.filter((item) => item.done).length}/
                {goal.items.length}
              </span>
            )}
          </div>
        )}
      </div>
    </>
  );

  const [problemSeen, setProblemSeen] = useState<string | null>(null);
  // A call that fails the same way again says so again.
  useEffect(() => {
    if (calling) setProblemSeen(null);
  }, [calling]);
  if (holder) {
    const problem = !calling && call.problem !== problemSeen ? call.problem : null;
    // In its own window the call needs no bar here.
    const bar = callWindow.on ? null : callBar;
    return (
      <>
        {callScreen}
        {callDecision}
        {(bar || problem) &&
          createPortal(
            <div className={`call-float ${onPhone() ? "call-float--phone" : ""}`}>
              {bar}
              {problem && (
                <p className="note call-float__problem" role="alert">
                  {problem}
                  <button className="ghost" onClick={() => setProblemSeen(problem)}>
                    Close
                  </button>
                </p>
              )}
            </div>,
            document.body,
          )}
      </>
    );
  }

  return (
    <>
      {page ? (
        <div className={`chat-view-split ${panel ? "chat-view-split--panel" : ""}`}>
          <section className="chat-view" aria-label="Chat" ref={sectionRef}>
            {header}
            <div className="chat-view__body">{body}</div>
          </section>
          {panel && (
            <OutputPanel
              key={JSON.stringify(panel)}
              owner={scope}
              target={panel}
              atWork={atWork}
              onClose={closePanel}
            />
          )}
        </div>
      ) : (
        open && (
          <aside
            className={`assistant-drawer ${docked ? "assistant-drawer--docked" : ""} ${capturing ? "assistant--capturing" : ""}`}
            aria-label="Mayka"
          >
            {header}
            {body}
          </aside>
        )
      )}
      <StopPlanDialog projectId={scope} plan={plan} />
      {setUp && (
        <Agents
          focus={setUp === "assistant" ? "assistant" : undefined}
          onClose={() => {
            setSetUp(null);
            void reloadAgents().catch(() => undefined);
            void load();
          }}
        />
      )}
    </>
  );
}

// A work order the assistant created or started, as it is now (ADR-038): it
// pulses while it runs, shows amber while it waits for the user, and opens
// the work order's page.
/** The open plan, pinned above the message box (ADR-043): a plan is open
 * until the user builds it or drops it, so it stays in sight and a
 * forgotten one cannot quietly hold the project's work. */
function PlanBar({
  projectId,
  round,
  drafted,
  busy,
  onWrite,
  onDrop,
  onError,
}: {
  projectId: string;
  round: boolean;
  /** The written plan exists, to open and build. */
  drafted: boolean;
  busy: boolean;
  onWrite: () => void;
  onDrop: () => void;
  onError: (message: string) => void;
}) {
  const [building, setBuilding] = useState(false);
  // Build it: the plan locks and its slices go to autopilot.
  const build = async () => {
    setBuilding(true);
    try {
      await finishPlanning(projectId, true);
      window.dispatchEvent(new Event(WORK_CHANGED));
      window.dispatchEvent(new Event(ASSISTANT_CHANGED));
    } catch (e) {
      onError(describe(e));
    } finally {
      setBuilding(false);
    }
  };
  return (
    <div
      className="plan-bar"
      title="Nothing new is built from the plan until you press Build it. Work Mayka would start on her own waits; what you ask for directly still starts."
    >
      <span className="plan-bar__what">
        <strong>{round ? "Planning the next round" : "Planning"}</strong>
        <span className="muted">{drafted ? "The plan is written" : "No written plan yet"}</span>
      </span>
      <span className="plan-bar__actions">
        {drafted ? (
          <>
            <button className="ghost" onClick={() => window.dispatchEvent(new Event(OPEN_PLAN))}>
              Open
            </button>
            <button className="primary" onClick={() => void build()} disabled={busy || building}>
              {building ? "Starting…" : "Build it"}
            </button>
          </>
        ) : (
          <button
            className="ghost"
            onClick={onWrite}
            disabled={busy}
            title="Have Mayka write the plan's first draft now"
          >
            Write the plan
          </button>
        )}
        <button
          className="ghost"
          onClick={onDrop}
          disabled={busy || building}
          title="Set the plan aside for later, or discard it. Nothing is built."
        >
          Drop
        </button>
      </span>
    </div>
  );
}

function ActionCard({
  scope,
  action,
  onChanged,
  onMoved,
  onOpenOrder,
  visionLabel,
  project,
  plain,
  held,
}: {
  scope: ChatTarget;
  action: AssistantAction;
  /** In a workspace's chat, the name of the project the card acts on. */
  project?: string;
  /** Why it cannot be acted on now, in place of its buttons. */
  held?: string;
  /** "P0.2 Title" for the vision item a new work order delivers. */
  visionLabel?: string;
  /** Where Mayka's say is Build everything, a card is only what needs the
   * user: one plain question with one action, its details on hover. */
  plain?: boolean;
  onChanged: (conversation: Conversation) => void;
  onMoved?: (scope: string, chat: string) => void;
  onOpenOrder?: (featureId: string, projectId?: string) => void;
}) {
  const modelName = useModelName();
  // In a workspace's chat a work order opens in the project the card names.
  const openOrder = onOpenOrder
    ? (id: string) => onOpenOrder(id, action.project_id || undefined)
    : undefined;
  const agents = useAgents();
  const modelsFor = useCatalogModels();
  const suggestedFor = useSuggestedModel();
  const askBefore = useAskBefore();
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState<null | "approve" | "start" | "dismiss">(null);
  const [error, setError] = useState<string | null>(null);
  const pending = action.status === "proposed";
  const actionable = pending && !held;
  // A new or started work order's agents and models are the user's to
  // change before approving (ADR-027); another agent moves its model to one
  // its provider offers. Premium is judged on what they choose.
  const choosable =
    pending && (action.type === "create_work_order" || action.type === "start_work_order");
  const proposed: Record<AgentRole, RoleChoice> = {
    lead: { agent: action.lead_agent, model: action.lead_model },
    reviewer: { agent: action.reviewer_agent, model: action.reviewer_model },
  };
  const [chosen, setChosen] = useState(proposed);
  const roles = (["lead", "reviewer"] as const).filter((role) => action[`${role}_model`]);
  const premium = choosable
    ? roles.map((role) => chosen[role].model).filter((model) => isPremium(model, askBefore))
    : (action.premium ?? []);
  // An agent whose models are not known yet leaves its model to choose.
  const unchosen = choosable && roles.some((role) => !chosen[role].model);

  const run = async (
    kind: NonNullable<typeof busy>,
    fn: () => Promise<Conversation | DeletedWorkspace>,
  ) => {
    setBusy(kind);
    setError(null);
    try {
      const conversation = await fn();
      const from = typeof scope === "string" ? scope : scope.scope;
      if (isDeletedWorkspace(conversation)) {
        // The workspace went, and this chat with it: the shell leaves it.
        window.dispatchEvent(new Event(WORK_CHANGED));
        window.dispatchEvent(
          new CustomEvent(WORKSPACE_DELETED, { detail: conversation.deleted_workspace }),
        );
        return;
      }
      if (onMoved && conversation.chat && conversation.scope !== from) {
        // The chat now lives in what the card created, and shows its work
        // there: the shell opens it rather than another window.
        window.dispatchEvent(new Event(WORK_CHANGED));
        onMoved(conversation.scope, conversation.chat);
        return;
      }
      onChanged(conversation);
      if (kind !== "dismiss") {
        // An approved action may have created or started work: the open
        // project's lists reload, and the app goes to what changed.
        window.dispatchEvent(new Event(WORK_CHANGED));
        const applied = conversation.actions?.find((a) => a.id === action.id);
        if (applied?.start_failed) {
          // It stays here, showing why, with Try again.
        } else if (applied?.type === "create_app" && applied.project_id) {
          void openAppWindow(applied.project_id, applied.title);
        } else if (applied?.type === "plan_project" && applied.project_id) {
          window.dispatchEvent(new CustomEvent(OPEN_PROJECT, { detail: applied.project_id }));
        } else if (applied?.type === "start_planning") {
          // A plan is open in this chat: the cards and the chat show it.
          window.dispatchEvent(new Event(ASSISTANT_CHANGED));
        } else if (applied?.type === "add_vision_item") {
          // From a workspace's chat, the vision is the named project's.
          window.dispatchEvent(
            applied.project_id && isGroupScope(from)
              ? new CustomEvent(OPEN_PROJECT, { detail: applied.project_id })
              : new Event(OPEN_VISION),
          );
        } else if (applied?.work_order_id) {
          onOpenOrder?.(applied.work_order_id, applied.project_id || undefined);
        }
      }
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(null);
    }
  };
  const approve = (start: boolean) =>
    run(start ? "start" : "approve", () =>
      approveAssistantAction(scope, action.id, {
        start,
        confirm_premium: confirmed,
        ...(choosable ? choiceOverrides(proposed, chosen) : {}),
      }),
    );

  const heading =
    action.type === "create_workspace"
      ? `New workspace: ${action.title}`
      : action.type === "move_project"
        ? action.workspace_id
          ? "Move into a workspace"
          : "Move out of its workspace"
        : action.type === "delete_workspace"
          ? "Delete a workspace"
          : action.type === "create_work_order"
            ? `New work order: ${action.title}`
            : action.type === "start_work_order"
              ? "Start a work order"
              : action.type === "add_vision_item"
                ? `Add to the vision as P${action.priority}: ${action.title}`
                : action.type === "start_autopilot"
                  ? `Autopilot: finish P${action.priority}`
                  : action.type === "continue_work_order"
                    ? "Continue a work order"
                    : action.type === "recover_work_order"
                      ? action.how === "back_to_ready"
                        ? "Start a work order over"
                        : "Recover a work order"
                      : action.type === "close_work_order"
                        ? "Close a work order"
                        : action.type === "merge_work_order"
                          ? "Merge a work order"
                          : action.type === "link_work_orders"
                            ? `Draw the work as a tree: link ${action.links?.length ?? 0} work orders`
                            : action.type === "create_app"
                              ? `New app: ${action.title}`
                              : action.type === "plan_project"
                                ? `Plan a project: ${action.title}`
                                : action.type === "set_up_preview"
                                  ? "Set up the app's preview"
                                  : action.type === "write_vision"
                                    ? "Write the vision"
                                    : action.type === "set_up_stack"
                                      ? "Set up the stack"
                                      : action.type === "answer_helper"
                                        ? "Answer a question about the work"
                                        : action.type === "write_brief"
                                          ? "Write the brief for a work order"
                                          : action.type === "accept_brief"
                                            ? `Brief: ${action.title}`
                                            : action.type === "design_stack"
                                              ? "Design the stack"
                                              : action.type === "apply_stack"
                                                ? "Suggested stack"
                                                : action.type === "research"
                                                  ? `Look up: ${action.title}`
                                                  : action.type === "delegate"
                                                    ? `Have a helper make: ${action.title}`
                                                    : action.type === "revise"
                                                      ? "Change a file a helper made"
                                                      : action.type === "build_plan"
                                                        ? "Build it"
                                                        : action.type === "deploy_app"
                                                          ? action.domain
                                                            ? `Deploy at ${deployAddress(action)}`
                                                            : "Deploy the latest version"
                                                          : SERVER_CARDS.has(action.type)
                                                            ? serverCardQuestion(action)[0].replace(
                                                                "?",
                                                                "",
                                                              )
                                                            : action.type === "set_apps_page"
                                                              ? appsPageQuestion(
                                                                  action.how,
                                                                  action.domain,
                                                                ).replace("?", "")
                                                              : action.type === "list_on_apps_page"
                                                                ? action.how === "hide"
                                                                  ? "Hide this app on the apps page"
                                                                  : "List this app on the apps page"
                                                                : action.type === "start_planning"
                                                                  ? "Plan it first"
                                                                  : action.type === "update_plan"
                                                                    ? "Update the plan"
                                                                    : "Switch models";
  const models = [
    action.lead_model &&
      `Lead ${action.lead_agent ? agentName(agents, action.lead_agent) + " · " : ""}${modelName(action.lead_model)}`,
    action.reviewer_model &&
      `Reviewer ${action.reviewer_agent ? agentName(agents, action.reviewer_agent) + " · " : ""}${modelName(action.reviewer_model)}`,
  ].filter(Boolean);
  const blocked = (premium.length > 0 && !confirmed) || unchosen;

  // The server's cards are applied by its host, and Homelab's need this
  // computer first, so they wait in a card of their own.
  if (pending && SERVER_CARDS.has(action.type)) {
    return (
      <ServerCard
        scope={scope}
        action={action}
        held={held}
        project={project}
        onChanged={onChanged}
      />
    );
  }

  if (plain && pending) {
    const what = appliedWhat(action.title) ? `“${appliedWhat(action.title)}”` : "the work order";
    const [question, label] =
      premium.length > 0
        ? [
            `Use ${premium.map(modelName).join(" and ")} for ${what}? You asked to approve it first.`,
            "Use it",
          ]
        : action.type === "recover_work_order" && action.how === "back_to_ready"
          ? [`Start ${what} over? What it has done so far is set aside.`, "Start over"]
          : action.type === "start_planning"
            ? [`Plan this first? ${action.reason}`, APPLY_LABEL[action.type]]
            : action.type === "build_plan"
              ? [`The plan is ready: ${appliedWhat(action.title) || "build it"}`, "Build it"]
              : action.type === "deploy_app"
                ? [
                    action.domain
                      ? `Deploy the latest version at ${deployAddress(action)}, so visitors see it?`
                      : "Deploy the latest version, so visitors see it?",
                    "Deploy",
                  ]
                : action.type === "set_apps_page"
                  ? [
                      appsPageQuestion(action.how, action.domain),
                      action.how === "off" ? "Turn off" : "Turn on",
                    ]
                  : action.type === "list_on_apps_page"
                    ? [
                        action.how === "hide"
                          ? "Hide this app on the apps page?"
                          : "List this app on the apps page?",
                        action.how === "hide" ? "Hide it" : "List it",
                      ]
                    : [`${APPLY_LABEL[action.type]} ${what}?`, APPLY_LABEL[action.type]];
    return (
      <div
        className={`assistant-action assistant-action--proposed ${held ? "assistant-action--held" : ""}`}
        title={[action.description, `Why: ${action.reason}`].filter(Boolean).join("\n\n")}
      >
        <p className="assistant-action__desc">
          <ProjectPill name={project} />
          {question}
        </p>
        {error && <div className="banner banner--error">{error}</div>}
        {held && <p className="muted assistant-action__held">{held}</p>}
        {!held && action.left_for_user && action.left_reason && (
          <p className="muted assistant-action__left">{action.left_reason}</p>
        )}
        <div className="row" hidden={!!held}>
          <button
            className="primary"
            onClick={() =>
              void run("approve", () =>
                approveAssistantAction(scope, action.id, {
                  start: true,
                  confirm_premium: premium.length > 0,
                }),
              )
            }
            disabled={busy !== null || unchosen}
          >
            {busy === "approve" ? "Applying…" : label}
          </button>
          <button
            className="ghost"
            onClick={() => void run("dismiss", () => dismissAssistantAction(scope, action.id))}
            disabled={busy !== null}
          >
            Not now
          </button>
        </div>
      </div>
    );
  }

  // A card with assumptions reads top to bottom, not as one cramped row.
  const stacked =
    (action.type === "create_app" || action.type === "plan_project") &&
    (action.assumptions ?? []).length > 0;
  return (
    <div
      className={`assistant-action assistant-action--${action.status} ${
        stacked ? "assistant-action--stacked" : ""
      } ${held ? "assistant-action--held" : ""}`}
    >
      <div className="assistant-action__head">
        <strong>{heading}</strong>
        <ProjectPill name={project} />
        {!pending && (
          <span className="pill">
            {action.settled ? "No longer needed" : STATUS_LABEL[action.status]}
          </span>
        )}
      </div>
      {action.description &&
        (action.type === "accept_brief" || action.type === "apply_stack" ? (
          <div className="assistant-action__desc">
            <Markdown text={action.description} />
          </div>
        ) : (
          <p className="assistant-action__desc">
            {action.type === "start_planning" ? `Goal: ${action.description}` : action.description}
          </p>
        ))}
      {(action.type === "create_app" || action.type === "plan_project") &&
        (action.assumptions ?? []).length > 0 && (
          <div className="assistant-action__desc">
            Assumed where you didn&apos;t say:
            <ul>
              {action.assumptions?.map((assumption) => (
                <li key={assumption}>{assumption}</li>
              ))}
            </ul>
          </div>
        )}
      {(action.type === "create_app" || action.type === "plan_project") &&
        action.topic_start &&
        action.status !== "dismissed" &&
        !action.settled && (
          <p className="assistant-action__desc">
            This chat becomes the project&apos;s chat from your message “{action.topic_start}”.
            Earlier talk in it is deleted.
          </p>
        )}
      {action.type === "continue_work_order" && (
        <p className="assistant-action__desc">
          {action.guidance ? `Guidance: ${action.guidance}` : "Retries without guidance."}
        </p>
      )}
      {action.type === "answer_helper" && action.guidance && (
        <p className="assistant-action__desc">Answer: {action.guidance}</p>
      )}
      {action.type === "set_up_preview" && (
        <p className="assistant-action__desc">
          An agent adjusts the app&apos;s setup; it merges once Commitarium has started the app for
          real.{action.guidance ? ` What fails: ${action.guidance}` : ""}
        </p>
      )}
      <ul className="assistant-action__facts">
        {action.steps && <li>{STEPS_LABEL[action.steps]}</li>}
        {choosable
          ? roles.map((role) => {
              const label = role === "lead" ? "Lead" : "Reviewer";
              const current = chosen[role];
              const provider = agents.find((agent) => agent.id === current.agent)?.provider;
              const options = provider ? modelsFor(provider, role) : [];
              return (
                <li key={role} className="assistant-action__model">
                  {label}{" "}
                  {agents.length > 1 ? (
                    <select
                      value={current.agent}
                      onChange={(e) =>
                        setChosen((c) => ({
                          ...c,
                          [role]: chooseAgent(
                            c[role],
                            e.target.value,
                            agents,
                            modelsFor,
                            role,
                            suggestedFor,
                          ),
                        }))
                      }
                      disabled={busy !== null}
                      aria-label={`${label} agent`}
                    >
                      {!agents.some((agent) => agent.id === current.agent) && (
                        <option value={current.agent}>{current.agent}</option>
                      )}
                      {agents.map((agent) => (
                        <option key={agent.id} value={agent.id}>
                          {agent.name}
                        </option>
                      ))}
                    </select>
                  ) : (
                    agentName(agents, current.agent)
                  )}
                  {" · "}
                  {options.length > 0 ? (
                    <select
                      value={current.model}
                      onChange={(e) =>
                        setChosen((c) => ({ ...c, [role]: { ...c[role], model: e.target.value } }))
                      }
                      disabled={busy !== null}
                      aria-label={`${label} model`}
                    >
                      {!options.some((m) => m.id === current.model) && (
                        <option value={current.model}>
                          {current.model ? modelName(current.model) : "Choose a model"}
                        </option>
                      )}
                      {options.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.display_name}
                        </option>
                      ))}
                    </select>
                  ) : current.model ? (
                    modelName(current.model)
                  ) : (
                    <span className="muted">its models are not known yet</span>
                  )}
                </li>
              );
            })
          : models.map((line) => <li key={line as string}>{line}</li>)}
        {action.type === "create_work_order" && (
          <li>
            {action.vision_item_id
              ? `Part of the vision: ${visionLabel ?? action.vision_item_id}`
              : "Outside the vision"}
          </li>
        )}
        {action.work_order_id && (
          <li>
            Work order{" "}
            {openOrder ? (
              <button className="linkish" onClick={() => openOrder(action.work_order_id)}>
                {action.work_order_id}
              </button>
            ) : (
              action.work_order_id
            )}
          </li>
        )}
        {action.after && (
          <li>
            {action.queued
              ? `Queued: starts once ${action.after} has merged`
              : `Best after ${action.after}: it builds on that work`}
          </li>
        )}
        {action.type === "create_work_order" && action.brief && (
          <li>Its brief is written first; you review it before it starts</li>
        )}
        {action.type === "accept_brief" && <li>Accepting makes the work order ready to start</li>}
        {action.type === "design_stack" && (
          <li>An agent suggests the tools and services the app runs on; you review it first</li>
        )}
        {action.type === "set_up_stack" && (
          <li>The stack the vision recommends, or the one the code already uses</li>
        )}
        {action.when && (
          <li>{action.when === "now" ? "Stop now and switch" : "From the next turn"}</li>
        )}
        {action.type === "start_autopilot" && (
          <li>
            Mayka creates and starts work orders for P{action.priority}'s open items without asking,
            except with premium models. You can stop it at any time.
          </li>
        )}
        {action.auto_tried && action.status === "applied" && <li>Applied by autopilot</li>}
      </ul>
      <p className="muted assistant-action__reason">Why: {action.reason}</p>
      {action.result && <p className="muted">{action.result}</p>}
      {actionable && premium.length > 0 && (
        <label className="toggle assistant-action__premium">
          <input
            type="checkbox"
            checked={confirmed}
            onChange={(e) => setConfirmed(e.target.checked)}
          />
          Use {premium.map(modelName).join(" and ")} — a model you asked to approve first
        </label>
      )}
      {error && <div className="banner banner--error">{error}</div>}
      {action.status === "applied" && action.start_failed && (
        <>
          <div className="banner banner--error">{action.start_failed}</div>
          <div className="row">
            <button
              className="primary"
              onClick={() => void approve(true)}
              disabled={busy !== null}
              title="Finish starting it, on the same project"
            >
              {busy === "start" ? "Trying again…" : "Try again"}
            </button>
          </div>
        </>
      )}
      {pending && action.left_for_user && action.left_reason && (
        <p className="muted assistant-action__left">{action.left_reason}</p>
      )}
      {pending && held && <p className="muted assistant-action__held">{held}</p>}
      {actionable && (
        <div className="row">
          {action.type === "create_work_order" && action.brief ? (
            <button
              className="primary"
              onClick={() => void approve(false)}
              disabled={busy !== null || blocked}
            >
              {busy === "approve" ? "Creating…" : "Create and write brief"}
            </button>
          ) : action.type === "accept_brief" ? (
            <>
              <button
                className="primary"
                onClick={() => void approve(false)}
                disabled={busy !== null || blocked}
              >
                {busy === "approve" ? "Accepting…" : "Accept"}
              </button>
              {openOrder && (
                <button onClick={() => openOrder(action.work_order_id)} disabled={busy !== null}>
                  Edit
                </button>
              )}
            </>
          ) : action.type === "create_work_order" ? (
            <>
              <button
                className="primary"
                onClick={() => void approve(true)}
                disabled={busy !== null || blocked}
              >
                {busy === "start" ? "Starting…" : "Create and start"}
              </button>
              <button onClick={() => void approve(false)} disabled={busy !== null || blocked}>
                {busy === "approve" ? "Creating…" : "Create as draft"}
              </button>
            </>
          ) : (
            <button
              className="primary"
              onClick={() => void approve(false)}
              disabled={busy !== null || blocked}
            >
              {busy === "approve" ? "Applying…" : APPLY_LABEL[action.type]}
            </button>
          )}
          <button
            className="ghost"
            onClick={() => void run("dismiss", () => dismissAssistantAction(scope, action.id))}
            disabled={busy !== null}
          >
            Dismiss
          </button>
        </div>
      )}
    </div>
  );
}

const APPLY_LABEL: Record<AssistantAction["type"], string> = {
  create_workspace: "Create workspace",
  move_project: "Move",
  delete_workspace: "Delete workspace",
  create_work_order: "Create",
  start_work_order: "Start",
  change_models: "Switch",
  add_vision_item: "Add to vision",
  start_autopilot: "Start autopilot",
  drop_goal_item: "Drop from goal",
  set_say: "Note it",
  continue_work_order: "Continue",
  recover_work_order: "Recover",
  close_work_order: "Close",
  merge_work_order: "Merge",
  link_work_orders: "Link them",
  create_app: "Create app",
  plan_project: "Plan it",
  set_up_preview: "Set up preview",
  write_vision: "Write vision",
  set_up_stack: "Set up stack",
  answer_helper: "Send answer",
  write_brief: "Write brief",
  accept_brief: "Accept",
  design_stack: "Design stack",
  apply_stack: "Apply",
  research: "Look it up",
  delegate: "Start",
  revise: "Send change",
  update_plan: "Update",
  build_plan: "Build it",
  deploy_app: "Deploy",
  set_apps_page: "Change",
  list_on_apps_page: "Change",
  add_domain: "Add domain",
  install_authentik: "Set up authentik",
  set_app_access: "Change",
  set_homelab: "Change",
  start_planning: "Plan it first",
};

const STATUS_LABEL: Record<AssistantAction["status"], string> = {
  proposed: "Proposed",
  applied: "Done",
  dismissed: "Dismissed",
  failed: "Failed",
  applying: "Applying…",
};

function Notes({
  scope,
  notes,
  onSaved,
}: {
  /** The chat the notes are saved from, which the answer shows. */
  scope: ChatTarget;
  notes: string;
  onSaved: (conversation: Conversation) => void;
}) {
  const [editing, setEditing] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const save = async () => {
    if (editing === null) return;
    setSaving(true);
    setError(null);
    try {
      onSaved(await saveAssistantNotes(scope, editing));
      setEditing(null);
    } catch (e) {
      setError(describe(e));
    } finally {
      setSaving(false);
    }
  };
  return (
    <div className="assistant-drawer__notes">
      <p className="muted note">
        What Mayka keeps for herself: decisions, your preferences, and reusable work. You can edit
        them.
      </p>
      {editing === null ? (
        <>
          {notes ? <Markdown text={notes} /> : <p className="muted">No notes yet.</p>}
          <button className="ghost" onClick={() => setEditing(notes)}>
            Edit
          </button>
        </>
      ) : (
        <>
          <textarea
            className="assistant__notes-edit"
            rows={14}
            value={editing}
            onChange={(e) => setEditing(e.target.value)}
            disabled={saving}
          />
          {error && <div className="banner banner--error">{error}</div>}
          <div className="row">
            <button className="primary" onClick={() => void save()} disabled={saving}>
              {saving ? "Saving…" : "Save"}
            </button>
            <button className="ghost" onClick={() => setEditing(null)} disabled={saving}>
              Cancel
            </button>
          </div>
        </>
      )}
    </div>
  );
}

function describe(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === "assistant_unavailable") return "Mayka is unavailable: " + e.message;
    return e.message;
  }
  return String(e);
}

function visionLabels(priorities: VisionPriority[]): Map<string, string> {
  const labels = new Map<string, string>();
  const walk = (items: VisionItem[], prefix: string) =>
    items.forEach((item, index) => {
      const label = `${prefix}.${index + 1}`;
      labels.set(item.id, `${label} ${item.title}`);
      walk(item.items ?? [], label);
    });
  priorities.forEach((p) => walk(p.items, `P${p.level}`));
  return labels;
}

// The model families the user asked to approve first, fetched once.
let askBeforeCache: Promise<string[]> | null = null;

function useAskBefore(): string[] {
  const [families, setFamilies] = useState<string[]>(["fable", "astra"]);
  useEffect(() => {
    let active = true;
    askBeforeCache ??= getAssistantSettings()
      .then((settings) => settings.ask_before)
      .catch(() => {
        askBeforeCache = null;
        return ["fable", "astra"];
      });
    void askBeforeCache.then((loaded) => active && setFamilies(loaded));
    return () => {
      active = false;
    };
  }, []);
  return families;
}

function isPremium(model: string, families: string[]): boolean {
  const name = model.toLowerCase();
  return !!name && families.some((family) => family && name.includes(family.toLowerCase()));
}

// What Mayka took and set going, said in a quiet line;
// why, and what came of it, show on hover.
function AppliedLine({
  action,
  line,
  change,
  running,
  project,
}: {
  action: AssistantAction;
  line: QuietLine;
  /** In a workspace's chat, the project it acted on. */
  project?: string;
  /** For update_plan: what it settled and changed. */
  change?: PlanChange;
  running?: boolean;
}) {
  return (
    <QuietRow
      tone={line.tone}
      live={line.live}
      title={
        running
          ? action.reason && `Why: ${action.reason}`
          : [action.result, action.reason && `Why: ${action.reason}`].filter(Boolean).join("\n\n")
      }
      below={change && action.status === "applied" && <PlanChangeLines change={change} />}
    >
      {line.text}
      <ProjectTag name={project} />
      {line.planDocument && (
        <>
          {" · "}
          <button
            className="quiet__link"
            onClick={() => window.dispatchEvent(new Event(OPEN_PLAN))}
          >
            Open
          </button>
        </>
      )}
    </QuietRow>
  );
}

/** In a workspace's chat, the project a line or card is for, after it. */
function ProjectTag({ name }: { name?: string }) {
  if (!name) return null;
  return <span className="muted"> · {name}</span>;
}

// A plan update's decisions and build plan changes (ADR-039), as quiet lines
// under it.
function PlanChangeLines({ change }: { change: PlanChange }) {
  return (
    <>
      {change.decided.slice(0, 3).map((decision) => (
        <p key={decision} className="quiet__sub">
          Decided: {decision}
        </p>
      ))}
      {change.decided.length > 3 && (
        <p className="quiet__sub">And {change.decided.length - 3} more decisions</p>
      )}
      {change.added.length > 0 && (
        <p className="quiet__sub">Added to the plan: {someOf(change.added)}</p>
      )}
      {change.changed.length > 0 && (
        <p className="quiet__sub">Changed in the plan: {someOf(change.changed)}</p>
      )}
      {change.removed.length > 0 && (
        <p className="quiet__sub">Taken out of the plan: {someOf(change.removed)}</p>
      )}
    </>
  );
}

/** The assistant's last turn waits for its agent's login: sign in here, and
 * the kept message is sent (LOGIN_RECOVERY_PLAN.md). */
export function SignInNotice({ agentId, agentName }: { agentId: string; agentName: string }) {
  return (
    <div className="wait-banner wait-banner--warn wait-banner--login">
      <span className="wait-banner__kind">{agentName} needs you to sign in again</span>
      <span>Your message is kept and is sent as soon as {agentName} works again.</span>
      <AgentLogin
        agentId={agentId}
        agentName={agentName}
        continuing="Mayka is picking your message back up"
      />
    </div>
  );
}
