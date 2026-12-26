import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { connectedServer } from "../connection";
import { createPortal } from "react-dom";
import { usePhone } from "../usePhone";
import { useEdgeSwipe, useSwipeToClose } from "../swipe";
import {
  archiveChat,
  createChat,
  deleteChat,
  getConversation,
  listChats,
  makeChatProject,
  renameChat,
  searchChats,
  WORKSPACE_DELETED,
  type ChatMatch,
  type ChatSummary,
  type Conversation,
} from "../api/assistant";
import { ApiError } from "../api/client";
import type { AssistantFocus } from "../api/assistant";
import { NEW_CHAT_ON, openAssistantOn } from "../attention/askAssistant";
import { listFeatures } from "../api/features";
import { listProjects } from "../api/projects";
import {
  createGroup,
  deleteGroup,
  isGroupScope,
  listGroups,
  moveProjectToGroup,
  renameGroup,
  type Group,
} from "../api/groups";
import type { AttentionItem, Feature, Project, RunningWorkOrder } from "../api/types";
import {
  ASSISTANT_CHANGED,
  ChatView,
  OPEN_ASSISTANT,
  OPEN_PROJECT,
  WORK_CHANGED,
} from "./ChatView";
import { PlaceSwitch } from "./PlaceSwitch";
import {
  ActivityDot,
  chatActivity,
  chatOrders,
  chatWork,
  OrderDotView,
  projectActivity,
  workSignals,
  type ChatWork,
} from "./chatActivity";
import { RECENT_PROJECTS, later, sidebarProjects } from "./sidebarProjects";
import { LooseAgentsCard, ProjectCards } from "./ProjectCards";
import { OutputsCard } from "./Outputs";
import { RailFoot } from "./RailFoot";
import { RailHandle } from "./RailHandle";
import { useRail } from "./useRail";
import { OUTPUT_PANEL } from "../api/outputs";
import { Projects } from "./Projects";
import { ProjectPageBody, useProjectPages } from "./ProjectPages";
import type { PageTarget } from "./pageTarget";
import { MarketplaceRelease } from "./MarketplaceRelease";
import { ProjectCost } from "./usage";
import { BrandMark } from "./BrandMark";
import { ContextMenu, type MenuAt } from "./ContextMenu";
import { useRowMenu } from "./useRowMenu";
import { deleteProject } from "../ipc";
import { ArchivedChats } from "./ArchivedChats";
import { Overlay } from "./Overlay";
import { WorkspaceCard, WorkspaceSettings } from "./WorkspaceViews";

const TOP = "commitarium";
/** The chat on screen, kept per place: a chat of one server is not
 * another's, and switching places reloads the window. */
const selectedKey = () => `commitarium.chats.selected:${connectedServer() ?? "local"}`;
const EXPANDED_KEY = "commitarium.chats.expanded";
const ALL_PROJECTS_KEY = "commitarium.chats.allProjects";
const ORDERS_HIDDEN_KEY = "commitarium.chats.ordersHidden";
/** Workspaces whose projects are unfolded under their chats. */
const MEMBERS_OPEN_KEY = "commitarium.chats.membersOpen";
const POLL_MS = 10_000;

/** The chat on screen: a scope's chat, or its most recently used one. */
interface Selection {
  scope: string;
  chat?: string;
}

function readSelection(): Selection {
  try {
    const stored = JSON.parse(localStorage.getItem(selectedKey()) ?? "null");
    if (stored && typeof stored.scope === "string") {
      return {
        scope: stored.scope,
        chat: typeof stored.chat === "string" ? stored.chat : undefined,
      };
    }
  } catch {
    // A first run, or storage that cannot be read: the loose chats.
  }
  return { scope: TOP };
}

const PINNED_KEY = "commitarium.projects.pinned";
const CARDS_HIDDEN_KEY = "commitarium.shell.cardsHidden";
// The cards fold below this width; the sidebar folds first, as the cards
// hold the project's context while the user works in a chat.
const CARDS_FOLD_BELOW = 900;
const MIN_SEARCH = 2;
const SEARCH_DELAY_MS = 250;

function readExpanded(key = EXPANDED_KEY): Set<string> {
  try {
    const stored = JSON.parse(localStorage.getItem(key) ?? "[]");
    if (Array.isArray(stored)) return new Set(stored.filter((id) => typeof id === "string"));
  } catch {
    // Nothing remembered yet.
  }
  return new Set();
}

function remember(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // It lasts until the window closes.
  }
}

/** A project's page open in the centre, over the chat. */
type ShellPage = PageTarget & { scope: string };

// Developer mode's chat shell (ADR-038): chats in a sidebar, grouped under
// their projects, the chat in the centre, and the project's cards on the
// right. Workspaces (ONE_MAYKA_PLAN.md, Decision 3) list their own chats,
// then their projects folded below. A dot on a project or chat pulses while
// its work runs and turns amber when something waits for the user. A project's pages (a work order,
// the vision, settings) open in the centre with a way back to the chat.
export function DevShell({
  reachable,
  attention,
  focusProject,
  onProjectChange,
  openOrder,
  onOrderOpened,
  openChat,
  onChatOpened,
  onChatShown,
  onForeground,
  areaNav,
  areaPage = null,
  sidebar,
  onLeaveArea,
  systemNav,
  drawerSlot = null,
  drawerOpen = false,
  onCloseDrawer,
}: {
  reachable: boolean;
  /** The attention snapshot the Inbox shows. */
  attention: { items: AttentionItem[]; running: RunningWorkOrder[] };
  /** A project to show, as one the assistant just created. */
  focusProject: string | null;
  /** The project of the chat on screen, or null for a loose chat. */
  onProjectChange: (projectId: string | null) => void;
  /** A work order the Inbox asked for; the nonce re-triggers a repeat open. */
  openOrder: { projectId: string; featureId: string; nonce: number } | null;
  /** The asked-for work order is open, so it isn't opened again. */
  onOrderOpened: () => void;
  /** A chat a tapped notification asked for; without a chat, the scope's
   * most recently used one. The nonce re-triggers a repeat open. */
  openChat: { scope: string; chat?: string; nonce: number } | null;
  onChatOpened: () => void;
  /** Reports the chat on screen, as `scope/chat`, so its own news isn't
   * also notified; null while a page lies over it. */
  onChatShown: (chat: string | null) => void;
  /** Reports the work order on screen, so its own news isn't also notified. */
  onForeground: (featureId: string | null) => void;
  /** The way to the Apps and Marketplace areas. */
  areaNav: ReactNode;
  /** Apps or Marketplace, shown in the middle over the chat (a computer). */
  /** The left rail's fold, shared with the rest of the app. */
  sidebar: { hidden: boolean; toggle: () => void };
  areaPage?: ReactNode;
  /** A chat, project or page of the shell's own was chosen over that area. */
  onLeaveArea?: () => void;
  /** The app's own controls: Inbox, Settings, the coordinator's status. */
  systemNav: ReactNode;
  /** On a phone, the app's sidebar, where the chats and projects go. */
  drawerSlot?: HTMLElement | null;
  /** The phone's sidebar is open, so the cards stay put behind it. */
  drawerOpen?: boolean;
  /** Closes the phone's sidebar once something in it was chosen. */
  onCloseDrawer?: () => void;
}) {
  // A chat asked for as the shell opens is where it opens: selecting it a
  // moment later would fight the project the window reports back.
  const [selection, setSelection] = useState<Selection>(() =>
    openChat
      ? { scope: openChat.scope, chat: openChat.chat }
      : focusProject
        ? { scope: focusProject }
        : readSelection(),
  );
  const [expanded, setExpanded] = useState<Set<string>>(readExpanded);
  // The chat the scope's own routes answered, for a selection without one.
  const [shownChat, setShownChat] = useState<string | null>(null);
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [groups, setGroups] = useState<Group[] | null>(null);
  const [membersOpen, setMembersOpen] = useState<Set<string>>(() => readExpanded(MEMBERS_OPEN_KEY));
  const [chats, setChats] = useState<Record<string, ChatSummary[]>>({});
  // What each chat started and asks, read again when it changes.
  const [chatWorks, setChatWorks] = useState<Record<string, ChatWork>>({});
  // The open project's work orders, for those listed under its chats.
  const [features, setFeatures] = useState<{ scope: string; list: Feature[] } | null>(null);
  // Chats whose work orders the user folded away, and those showing them all.
  const [ordersHidden, setOrdersHidden] = useState<Set<string>>(() =>
    readExpanded(ORDERS_HIDDEN_KEY),
  );
  const [ordersAll, setOrdersAll] = useState<Set<string>>(() => new Set());
  const waitingForUser = attention.items.filter((i) => i.actionable).length;
  const read = useRef<Record<string, string>>({});
  const [showProjects, setShowProjects] = useState(false);
  const inArea = areaPage !== null;
  const inAreaNow = useRef(inArea);
  inAreaNow.current = inArea;
  const leaveArea = useRef(onLeaveArea);
  leaveArea.current = onLeaveArea;
  const [allProjects, setAllProjects] = useState(() => {
    try {
      return localStorage.getItem(ALL_PROJECTS_KEY) === "true";
    } catch {
      return false;
    }
  });
  const [searching, setSearching] = useState(false);
  const [showArchived, setShowArchived] = useState(false);
  const [query, setQuery] = useState("");
  const cardRail = useRail(CARDS_HIDDEN_KEY, CARDS_FOLD_BELOW);
  // While a file is open beside the chat the cards fold, unless the user
  // brings them back; the choice lasts until the file closes.
  const [panelOpen, setPanelOpen] = useState(false);
  const [cardsBeside, setCardsBeside] = useState(false);
  useEffect(() => {
    const onPanel = (e: Event) => {
      const open = Boolean((e as CustomEvent<{ open?: boolean }>).detail?.open);
      setPanelOpen(open);
      if (!open) setCardsBeside(false);
    };
    window.addEventListener(OUTPUT_PANEL, onPanel);
    return () => window.removeEventListener(OUTPUT_PANEL, onPanel);
  }, []);
  const cardsHidden = cardRail.hidden || (panelOpen && !cardsBeside);
  const toggleCards = useCallback(() => {
    if (!panelOpen) return cardRail.toggle();
    if (!cardsHidden) return setCardsBeside(false);
    setCardsBeside(true);
    if (cardRail.hidden) cardRail.toggle();
  }, [panelOpen, cardsHidden, cardRail]);
  const cards = { hidden: cardsHidden, toggle: toggleCards };
  // On a phone the rails slide over the chat, one at a time, and close when
  // the user taps beside them or picks a chat (MOBILE_APP_PLAN.md, M4).
  const phone = usePhone();
  // The chats and projects live in the app's sidebar on a phone, so only the
  // cards slide over the chat here.
  const railOpen = phone && !cards.hidden;
  const closeRails = () => {
    if (!cards.hidden) cards.toggle();
  };
  const shownSelection = useRef(selection);
  useEffect(() => {
    if (shownSelection.current === selection) return;
    shownSelection.current = selection;
    if (phone) onCloseDrawer?.();
  }, [selection, phone, onCloseDrawer]);
  // A swipe in from the right edge brings the cards, back toward it hides them.
  useEdgeSwipe("right", phone && cards.hidden && !drawerOpen, cards.toggle);
  const cardsSwipe = useSwipeToClose(cards.toggle, "right", phone);
  // The sidebar and the cards never stack: opening the sidebar folds them.
  useEffect(() => {
    if (drawerOpen && !cardsHidden) toggleCards();
  }, [drawerOpen, cardsHidden, toggleCards]);
  // What the search found in the chats' messages; null until it answers.
  const [found, setFound] = useState<ChatMatch[] | null>(null);
  const [reveal, setReveal] = useState<string | undefined>();
  const [pinned, setPinned] = useState<Set<string>>(() => readExpanded(PINNED_KEY));
  const [error, setError] = useState<string | null>(null);
  const [making, setMaking] = useState(false);
  const [page, setPage] = useState<ShellPage | null>(null);
  // On a phone a page opened from the project's rail (the graph, all work,
  // the vision) covers the screen, so the rail steps aside for it.
  const railPage = useRef(page);
  useEffect(() => {
    if (railPage.current === page) return;
    railPage.current = page;
    if (phone && page && !cardsHidden) toggleCards();
  }, [page, phone, cardsHidden, toggleCards]);
  // A project the assistant just created, until the project list has it.
  const created = useRef<string | null>(null);
  // The right-click menu, and the chat being renamed or deleted from it.
  const [menu, setMenu] = useState<MenuAt | null>(null);
  const [renaming, setRenaming] = useState<{ chat: ChatSummary; title: string } | null>(null);
  const [deleting, setDeleting] = useState<ChatSummary | null>(null);
  // A workspace being named (a new one without an id) or deleted.
  const [naming, setNaming] = useState<{ id?: string; name: string } | null>(null);
  // All projects or a workspace's name, opened from the phone's sidebar,
  // take the screen, so the sidebar steps aside for them.
  const [deletingGroup, setDeletingGroup] = useState<Group | null>(null);
  // A project being deleted, forced once it turns out to have a run going,
  // with the request's key (a forced one needs a fresh key).
  const [deletingProject, setDeletingProject] = useState<{
    project: Project;
    force: boolean;
    key: string;
  } | null>(null);
  const dialogOpen =
    showProjects ||
    naming !== null ||
    renaming !== null ||
    deleting !== null ||
    deletingGroup !== null ||
    deletingProject !== null ||
    showArchived;
  const opened = useRef(dialogOpen);
  useEffect(() => {
    const was = opened.current;
    opened.current = dialogOpen;
    if (phone && dialogOpen && !was) onCloseDrawer?.();
  }, [phone, dialogOpen, onCloseDrawer]);
  const [dialogBusy, setDialogBusy] = useState(false);
  const [dialogError, setDialogError] = useState<string | null>(null);
  const closeMenu = useCallback(() => setMenu(null), []);

  const words = query.trim();
  useEffect(() => {
    setFound(null);
    if (words.length < MIN_SEARCH) return;
    let current = true;
    const timer = setTimeout(() => {
      searchChats(words)
        .then((matches) => current && setFound(matches))
        .catch(() => current && setFound([]));
    }, SEARCH_DELAY_MS);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [words]);

  const select = useCallback((next: Selection) => {
    setSelection(next);
    setShownChat(null);
    setShowProjects(false);
    setPage(null);
    setError(null);
    remember(selectedKey(), next);
  }, []);
  // One project is open in the sidebar at a time: opening one closes the
  // others. Workspaces open and close on their own.
  const expand = useCallback((id: string, open = true) => {
    setExpanded((current) => {
      // Told by the id, as a project just made is not in the list yet.
      const next = new Set(
        open && !isGroupScope(id)
          ? [...current].filter((other) => other === id || isGroupScope(other))
          : current,
      );
      if (open) next.add(id);
      else next.delete(id);
      if (next.size === current.size && [...next].every((one) => current.has(one))) return current;
      remember(EXPANDED_KEY, [...next]);
      return next;
    });
  }, []);

  // A project opened from elsewhere shows its most recently used chat.
  useEffect(() => {
    if (!focusProject) return;
    setSelection((current) => {
      if (current.scope === focusProject) return current;
      const next = { scope: focusProject };
      remember(selectedKey(), next);
      setShownChat(null);
      setShowProjects(false);
      return next;
    });
    expand(focusProject);
  }, [focusProject, expand]);
  useEffect(() => {
    onProjectChange(
      selection.scope === TOP || isGroupScope(selection.scope) ? null : selection.scope,
    );
  }, [selection.scope, onProjectChange]);

  // A work order from the Inbox opens in its project, over the chat.
  useEffect(() => {
    if (!openOrder) return;
    const { projectId, featureId } = openOrder;
    expand(projectId);
    setSelection((current) => {
      if (current.scope === projectId) return current;
      const next = { scope: projectId };
      remember(selectedKey(), next);
      setShownChat(null);
      return next;
    });
    setShowProjects(false);
    setPage({ scope: projectId, mode: "order", orderId: featureId });
    onOrderOpened();
  }, [openOrder, onOrderOpened, expand]);
  // The chat a tapped notification is about opens, with no page over it.
  useEffect(() => {
    if (!openChat) return;
    if (openChat.scope !== TOP) expand(openChat.scope);
    select({ scope: openChat.scope, chat: openChat.chat });
    onChatOpened();
  }, [openChat, onChatOpened, expand, select]);
  // A project the assistant created to plan opens on its vision; asking the
  // assistant something goes back to the chat. A page that only opens the
  // assistant beside it stays.
  useEffect(() => {
    const planProject = (event: Event) => {
      const id = (event as CustomEvent<string>).detail;
      if (!id) return;
      created.current = id;
      expand(id);
      select({ scope: id });
      setPage({ scope: id, mode: "vision" });
    };
    const backToChat = (event: Event) => {
      const asked = (event as CustomEvent<{ draft?: string; focus?: unknown; show?: boolean }>)
        .detail;
      // Over Apps or Marketplace the request is for Mayka's drawer there.
      if (inAreaNow.current) return;
      if (asked?.draft || asked?.focus || asked?.show) setPage(null);
    };
    window.addEventListener(OPEN_PROJECT, planProject);
    window.addEventListener(OPEN_ASSISTANT, backToChat);
    return () => {
      window.removeEventListener(OPEN_PROJECT, planProject);
      window.removeEventListener(OPEN_ASSISTANT, backToChat);
    };
  }, [expand, select]);

  // Projects, and the chats of the loose list, the open projects, and the
  // one on screen.
  const scopes = useMemo(
    () => [...new Set([TOP, selection.scope, ...expanded])],
    [selection.scope, expanded],
  );
  // On a server, an older list can arrive after a newer one: only the latest
  // asked counts.
  const projectsAsked = useRef(0);
  const loadProjects = useCallback(() => {
    if (!reachable) return;
    const asked = ++projectsAsked.current;
    listProjects()
      .then((listed) => {
        if (asked === projectsAsked.current) setProjects(listed);
      })
      .catch(() => undefined);
    listGroups()
      .then((listed) => {
        if (asked === projectsAsked.current) setGroups(listed);
      })
      // A coordinator before workspaces has none.
      .catch(() => asked === projectsAsked.current && setGroups((current) => current ?? []));
  }, [reachable]);
  // By value, so a fresh project list with the same projects doesn't load
  // everything again.
  const projectKey = (projects ?? []).map((p) => p.id).join(" ");
  const projectIds = useMemo(() => projectKey.split(" ").filter(Boolean), [projectKey]);
  const groupKey = (groups ?? []).map((g) => g.id).join(" ");
  const groupIds = useMemo(() => groupKey.split(" ").filter(Boolean), [groupKey]);
  const loadChats = useCallback(async () => {
    if (!reachable) return;
    // Every project's chats are listed, for the order of the projects; only
    // the shown ones' conversations are read.
    const listed = await Promise.all(
      [...new Set([...scopes, ...projectIds, ...groupIds])].map((scope) =>
        listChats(scope)
          .then((list) => [scope, list] as const)
          .catch(() => null),
      ),
    );
    if (selection.scope !== TOP && !isGroupScope(selection.scope)) {
      const scope = selection.scope;
      void listFeatures(scope)
        .then((list) => setFeatures({ scope, list }))
        .catch(() => undefined);
    }
    const found = Object.fromEntries(listed.filter((entry) => entry !== null));
    setChats((current) => ({ ...current, ...found }));
    // A chat's cards are read again only once it has changed.
    const changed = Object.values(found)
      .flat()
      .filter((chat) => scopes.includes(chat.scope))
      .filter((chat) => read.current[`${chat.scope}/${chat.id}`] !== chat.updated_at);
    await Promise.all(
      changed.map((chat) =>
        getConversation({ scope: chat.scope, chat: chat.id })
          .then((conversation) => {
            const key = `${chat.scope}/${chat.id}`;
            read.current[key] = chat.updated_at;
            setChatWorks((current) => ({ ...current, [key]: chatWork(conversation) }));
          })
          .catch(() => undefined),
      ),
    );
  }, [reachable, scopes, projectIds, groupIds, selection.scope]);
  useEffect(() => {
    loadProjects();
    void loadChats();
    const timer = setInterval(() => void loadChats(), POLL_MS);
    return () => clearInterval(timer);
  }, [loadProjects, loadChats]);
  useEffect(() => {
    const reload = () => {
      loadProjects();
      void loadChats();
    };
    window.addEventListener(WORK_CHANGED, reload);
    window.addEventListener(OPEN_PROJECT, reload);
    return () => {
      window.removeEventListener(WORK_CHANGED, reload);
      window.removeEventListener(OPEN_PROJECT, reload);
    };
  }, [loadProjects, loadChats]);

  // A selection the shell changed by itself, which leaves Apps or
  // Marketplace on screen.
  const unasked = useRef(false);
  // A project that is gone leaves its chats for the loose ones; one just
  // created waits for the list to catch up.
  useEffect(() => {
    if (!projects || selection.scope === TOP) return;
    if (isGroupScope(selection.scope)) {
      if (!groups) return;
      if (groups.some((g) => g.id === selection.scope)) {
        if (created.current === selection.scope) created.current = null;
      } else if (created.current !== selection.scope) {
        unasked.current = true;
        select({ scope: TOP });
      }
      return;
    }
    if (projects.some((p) => p.id === selection.scope)) {
      if (created.current === selection.scope) created.current = null;
    } else if (created.current !== selection.scope) {
      unasked.current = true;
      select({ scope: TOP });
    }
  }, [projects, groups, selection.scope, select]);

  // A project on screen that is in a workspace shows there, unfolded.
  const shownGroup = projects?.find((p) => p.id === selection.scope)?.group_id;
  useEffect(() => {
    if (!shownGroup) return;
    expand(shownGroup);
    setMembersOpen((current) => {
      if (current.has(shownGroup)) return current;
      const next = new Set(current).add(shownGroup);
      remember(MEMBERS_OPEN_KEY, [...next]);
      return next;
    });
  }, [shownGroup, selection.scope, expand]);

  const signals = useMemo(
    () => workSignals(attention.items, attention.running),
    [attention.items, attention.running],
  );
  const activityOf = (chat: ChatSummary) =>
    chatActivity(chat, chatWorks[`${chat.scope}/${chat.id}`], signals);

  const onConversation = useCallback(
    (conversation: Conversation | null) => {
      if (conversation?.chat && conversation.scope === selection.scope) {
        setShownChat(conversation.chat);
      }
    },
    [selection.scope],
  );
  const currentChat = selection.chat ?? shownChat ?? undefined;
  const chatShown =
    !page && !showProjects && !inArea && currentChat ? `${selection.scope}/${currentChat}` : null;
  useEffect(() => {
    onChatShown(chatShown);
    return () => onChatShown(null);
  }, [chatShown, onChatShown]);
  const loose = selection.scope === TOP;
  const inGroup = isGroupScope(selection.scope);
  const group = inGroup ? groups?.find((g) => g.id === selection.scope) : undefined;
  // A page belongs to the project (or workspace) it was opened in.
  const shownPage = page && page.scope === selection.scope && !loose ? page : null;
  const scope = selection.scope;
  const setScopePage = useCallback(
    (next: PageTarget | null) => setPage(next ? { ...next, scope } : null),
    [scope],
  );
  const pageOpen = !!shownPage && !showProjects;
  // Whatever of the shell's own is chosen takes the place of Apps or
  // Marketplace: a chat, a project, a work order, the project list.
  const chosen = useRef({ selection, page, showProjects });
  useEffect(() => {
    const was = chosen.current;
    chosen.current = { selection, page, showProjects };
    const byItself = unasked.current;
    unasked.current = false;
    if (byItself) return;
    if (was.selection !== selection || was.page !== page || was.showProjects !== showProjects) {
      leaveArea.current?.();
    }
  }, [selection, page, showProjects]);
  const project = inGroup ? undefined : projects?.find((p) => p.id === selection.scope);
  const membersOf = (id: string) => (projects ?? []).filter((p) => p.group_id === id);
  const projectName = (id: string) => projects?.find((p) => p.id === id)?.name;
  const chatTitle = chats[selection.scope]?.find((c) => c.id === currentChat)?.title;

  const newChat = async (scope: string) => {
    setError(null);
    try {
      const created = await createChat(scope);
      if (scope !== TOP) expand(scope);
      select({ scope, chat: created.chat });
      void loadChats();
    } catch (e) {
      setError(describe(e));
    }
  };

  // Help that belongs to no project, such as company sign-in from Settings,
  // starts a new chat at the top. The focus is sent once the chat shows, so
  // it lands in the new chat and not the one that was open.
  const chatOn = useRef<{ chat: string; focus: AssistantFocus; send: string } | null>(null);
  useEffect(() => {
    const start = (event: Event) => {
      event.preventDefault();
      const { focus, send } = (event as CustomEvent<{ focus: AssistantFocus; send: string }>)
        .detail;
      void (async () => {
        setError(null);
        try {
          const created = await createChat(TOP);
          if (!created.chat) return;
          chatOn.current = { chat: created.chat, focus, send };
          setShowProjects(false);
          setPage(null);
          select({ scope: TOP, chat: created.chat });
          void loadChats();
        } catch (e) {
          setError(describe(e));
        }
      })();
    };
    window.addEventListener(NEW_CHAT_ON, start);
    return () => window.removeEventListener(NEW_CHAT_ON, start);
  }, [select, loadChats]);
  useEffect(() => {
    const pending = chatOn.current;
    if (!pending || selection.scope !== TOP || selection.chat !== pending.chat) return;
    // Once the new chat is the one on screen: over Apps or Marketplace
    // Mayka's drawer would answer as well.
    if (inArea) return;
    chatOn.current = null;
    openAssistantOn(pending.focus, pending.send, TOP);
  }, [selection, inArea]);

  // The chat moves into a new project as its first chat (D2's route).
  const makeProject = async (chat = currentChat) => {
    if (!chat) return;
    setMaking(true);
    setError(null);
    try {
      const moved = await makeChatProject(chat);
      created.current = moved.scope;
      expand(moved.scope);
      select({ scope: moved.scope, chat: moved.chat });
      loadProjects();
      void loadChats();
    } catch (e) {
      setError(
        // A coordinator without the route answers a bare 404.
        e instanceof ApiError && e.status === 404 && e.code === "unknown_error"
          ? "Making a chat a project needs a newer coordinator. Update Commitarium and try again."
          : describe(e),
      );
    } finally {
      setMaking(false);
    }
  };

  // Right-click menus: a chat's, a project's, and a work order's.
  // A right-click, or a long press on a phone.
  const rowMenu = useRowMenu(setMenu);
  const chatMenu = (chat: ChatSummary): MenuAt["items"] => [
    {
      label: "Rename",
      onSelect: () => {
        setDialogError(null);
        setRenaming({ chat, title: chat.title || "" });
      },
    },
    ...(chat.scope === TOP
      ? [{ label: "Make it a project", onSelect: () => void makeProject(chat.id) }]
      : []),
    { label: "Archive", onSelect: () => void archive(chat) },
    {
      label: "Delete",
      danger: true,
      onSelect: () => {
        setDialogError(null);
        setDeleting(chat);
      },
    },
  ];
  // A project's page, over its most recently used chat, or that chat alone.
  const openProject = (id: string, target?: PageTarget) => {
    const top = chats[id]?.[0];
    expand(id);
    select(top ? { scope: id, chat: top.id } : { scope: id });
    if (target) setPage({ ...target, scope: id });
  };
  const projectMenu = (p: Project): MenuAt["items"] => {
    const current = groups?.find((g) => g.id === p.group_id);
    return [
      { label: "New chat here", onSelect: () => void newChat(p.id) },
      { label: "Open the vision", onSelect: () => openProject(p.id, { mode: "vision" }) },
      { label: "Project settings", onSelect: () => openProject(p.id, { mode: "settings" }) },
      {
        label: pinned.has(p.id) ? "Unpin" : "Pin to the top",
        onSelect: () => togglePin(p.id),
      },
      ...(groups ?? [])
        .filter((g) => g.id !== p.group_id)
        .map((g) => ({ label: `Move to ${g.name}`, onSelect: () => void moveProject(p, g.id) })),
      ...(current
        ? [{ label: `Move out of ${current.name}`, onSelect: () => void moveProject(p, null) }]
        : []),
      {
        label: "Delete",
        danger: true,
        onSelect: () => {
          setDialogError(null);
          setDeletingProject({ project: p, force: false, key: crypto.randomUUID() });
        },
      },
    ];
  };
  const groupMenu = (g: Group): MenuAt["items"] => [
    { label: "New chat here", onSelect: () => void newChat(g.id) },
    { label: "Workspace settings", onSelect: () => openGroupSettings(g.id) },
    {
      label: "Rename",
      onSelect: () => {
        setDialogError(null);
        setNaming({ id: g.id, name: g.name });
      },
    },
    {
      label: "Delete",
      danger: true,
      onSelect: () => {
        setDialogError(null);
        setDeletingGroup(g);
      },
    },
  ];
  const openGroupSettings = (id: string) => {
    expand(id);
    if (selection.scope !== id) {
      const top = chats[id]?.[0];
      select(top ? { scope: id, chat: top.id } : { scope: id });
    }
    setPage({ mode: "settings", scope: id });
  };
  // Moving changes no chats: the project keeps its own.
  const moveProject = async (p: Project, groupId: string | null) => {
    setError(null);
    try {
      await moveProjectToGroup(p.id, groupId);
      // Its pages read it again (and the sidebar reloads), and its say may
      // now follow another workspace.
      window.dispatchEvent(new Event(WORK_CHANGED));
      window.dispatchEvent(new Event(ASSISTANT_CHANGED));
    } catch (e) {
      setError(describe(e));
    }
  };
  const nameGroup = async () => {
    if (!naming) return;
    setDialogBusy(true);
    setDialogError(null);
    try {
      if (naming.id) {
        await renameGroup(naming.id, naming.name.trim());
      } else {
        const made = await createGroup(naming.name.trim());
        created.current = made.id;
        setGroups((current) => [...(current ?? []), made]);
        expand(made.id);
        select({ scope: made.id });
      }
      setNaming(null);
      loadProjects();
    } catch (e) {
      setDialogError(describe(e));
    } finally {
      setDialogBusy(false);
    }
  };
  // A deleted workspace leaves the sidebar, and the shell leaves it.
  const forgetGroup = (id: string) => {
    if (selection.scope === id) select({ scope: TOP });
    setGroups((current) => (current ?? []).filter((g) => g.id !== id));
    setChats((current) => {
      const next = { ...current };
      delete next[id];
      return next;
    });
    expand(id, false);
    // Its projects moved out: their pages read them again.
    window.dispatchEvent(new Event(WORK_CHANGED));
    window.dispatchEvent(new Event(ASSISTANT_CHANGED));
  };
  const forgetGroupRef = useRef(forgetGroup);
  forgetGroupRef.current = forgetGroup;
  useEffect(() => {
    // Mayka deleted it from its own chat.
    const deleted = (event: Event) => forgetGroupRef.current((event as CustomEvent<string>).detail);
    window.addEventListener(WORKSPACE_DELETED, deleted);
    return () => window.removeEventListener(WORKSPACE_DELETED, deleted);
  }, []);
  const removeGroup = async () => {
    if (!deletingGroup) return;
    const gone = deletingGroup;
    setDialogBusy(true);
    setDialogError(null);
    try {
      await deleteGroup(gone.id);
      setDeletingGroup(null);
      forgetGroup(gone.id);
    } catch (e) {
      setDialogError(
        e instanceof ApiError && e.status === 409
          ? "Mayka is still answering in one of its chats. Delete it once she has finished."
          : describe(e),
      );
    } finally {
      setDialogBusy(false);
    }
  };
  const removeProject = async () => {
    if (!deletingProject) return;
    const { project, force, key } = deletingProject;
    setDialogBusy(true);
    setDialogError(null);
    try {
      await deleteProject(project.id, key, force);
      setDeletingProject(null);
      if (selection.scope === project.id) select({ scope: TOP });
      setProjects((current) => (current ?? []).filter((p) => p.id !== project.id));
      setChats((current) => {
        const next = { ...current };
        delete next[project.id];
        return next;
      });
      expand(project.id, false);
      loadProjects();
      window.dispatchEvent(new Event(WORK_CHANGED));
      window.dispatchEvent(new Event(ASSISTANT_CHANGED));
    } catch (e) {
      if (e instanceof ApiError && e.code === "project_has_active_run") {
        setDeletingProject({ project, force: true, key: crypto.randomUUID() });
        setDialogError("An agent is working on it. Deleting stops that work first.");
      } else if (e instanceof ApiError && e.code === "project_deletion_unavailable") {
        setDialogError("Deleting isn't possible right now. Try again in a moment.");
      } else {
        setDialogError(describe(e));
      }
    } finally {
      setDialogBusy(false);
    }
  };
  const rename = async () => {
    if (!renaming) return;
    setDialogBusy(true);
    setDialogError(null);
    try {
      await renameChat(renaming.chat.scope, renaming.chat.id, renaming.title);
      setRenaming(null);
      void loadChats();
    } catch (e) {
      setDialogError(describe(e));
    } finally {
      setDialogBusy(false);
    }
  };
  // A chat that leaves the list while on screen gives way to its project's
  // most recent other chat, or, with none left, to a new one, written once
  // it is used.
  const leftTheList = (gone: ChatSummary) => {
    if (selection.scope === gone.scope && currentChat === gone.id) {
      const next = (chats[gone.scope] ?? []).find((c) => c.id !== gone.id);
      select(next ? { scope: gone.scope, chat: next.id } : { scope: gone.scope });
    }
    setChats((current) => ({
      ...current,
      [gone.scope]: (current[gone.scope] ?? []).filter((c) => c.id !== gone.id),
    }));
    void loadChats();
  };
  // Archived, a chat is hidden, not gone: no question asked, and it comes
  // back from the Archived list.
  // Not while it works or waits for the user: that would go out of sight.
  const archive = async (chat: ChatSummary) => {
    const unsettled =
      "This chat is still working or waits for you. Archive it once that is settled.";
    if (activityOf(chat) !== "idle") {
      setError(unsettled);
      return;
    }
    try {
      await archiveChat(chat.scope, chat.id);
      leftTheList(chat);
    } catch (e) {
      setError(e instanceof ApiError && e.status === 409 ? unsettled : describe(e));
    }
  };
  const remove = async () => {
    if (!deleting) return;
    const gone = deleting;
    setDialogBusy(true);
    setDialogError(null);
    try {
      await deleteChat(gone.scope, gone.id);
      setDeleting(null);
      leftTheList(gone);
    } catch (e) {
      setDialogError(
        e instanceof ApiError && e.status === 409
          ? "Mayka is still answering in this chat. Delete it once she has finished."
          : describe(e),
      );
    } finally {
      setDialogBusy(false);
    }
  };

  const match = (text: string) => !query.trim() || text.toLowerCase().includes(query.toLowerCase());
  // A project found by its name shows all its chats.
  const chatButton = (chat: ChatSummary, sub: boolean, all = false, toggle?: ReactNode) =>
    (all || match(chat.title || "New chat")) && (
      <button
        key={chat.id}
        className={`chat-side__item ${sub ? "chat-side__item--sub" : ""} ${
          selection.scope === chat.scope && currentChat === chat.id ? "chat-side__item--on" : ""
        }`}
        onClick={() => {
          select({ scope: chat.scope, chat: chat.id });
          leaveArea.current?.();
          if (phone) onCloseDrawer?.();
        }}
        {...rowMenu(() => chatMenu(chat))}
        title={chat.title || "New chat"}
      >
        <span className={`chat-side__name ${toggle ? "chat-side__name--fit" : ""}`}>
          {chat.title || "New chat"}
        </span>
        {toggle}
        <ActivityDot activity={activityOf(chat)} />
      </button>
    );
  // The work orders the open chat started, under it: every one still going
  // and the latest finished, four in all, unless the user shows them all or
  // folds them away.
  const flip = (set: Set<string>, key: string) => {
    const next = new Set(set);
    if (!next.delete(key)) next.add(key);
    return next;
  };
  const chatWithOrders = (chat: ChatSummary, all: boolean) => {
    const key = `${chat.scope}/${chat.id}`;
    const shown =
      chat.scope === selection.scope && chat.id === currentChat && features?.scope === chat.scope;
    const started = (chatWorks[key]?.started ?? []).filter(
      (id) => features?.scope !== chat.scope || features.list.some((f) => f.id === id),
    );
    if (started.length === 0) return chatButton(chat, true, all);
    const hidden = !shown || ordersHidden.has(key);
    const unfold = () => {
      setOrdersHidden((current) => {
        if (!current.has(key)) return current;
        const next = flip(current, key);
        remember(ORDERS_HIDDEN_KEY, [...next]);
        return next;
      });
      if (!shown) select({ scope: chat.scope, chat: chat.id });
    };
    // Folded, or under a chat not on screen, its work orders are one line, as
    // Claude Code shows a session's nested sessions: how many, and what of
    // them is going on.
    const working = started.filter((id) => signals.running.has(id)).length;
    const waiting = started.filter((id) => signals.waiting.has(id)).length;
    const nested = (
      <button
        key={`${chat.id}:nested`}
        className="chat-side__item chat-side__item--nested"
        onClick={unfold}
        title="Show its work orders"
      >
        <span className="chat-side__elbow" aria-hidden />
        <span className="chat-side__name">
          {started.length} work order{started.length === 1 ? "" : "s"}
          {waiting > 0 && (
            <span className="chat-side__nested-waiting"> · {waiting} waits for you</span>
          )}
          {working > 0 && <span className="chat-side__nested-working"> · {working} working</span>}
        </span>
      </button>
    );
    if (!shown) {
      return (
        <Fragment key={chat.id}>
          {chatButton(chat, true, all)}
          {nested}
        </Fragment>
      );
    }
    const { orders, more } = chatOrders(
      started,
      features?.list ?? [],
      signals,
      ordersAll.has(key) ? Infinity : undefined,
    );
    const on = (id: string) => shownPage?.mode === "order" && shownPage.orderId === id;
    const fold = () =>
      setOrdersHidden((current) => {
        const next = flip(current, key);
        remember(ORDERS_HIDDEN_KEY, [...next]);
        return next;
      });
    // Right of the chat's name, so its work orders read as its own and not
    // as more chats. It sits inside the chat's button, so it acts on its own.
    const toggle = (
      <span
        role="button"
        tabIndex={0}
        className="chat-side__fold"
        onClick={(e) => {
          e.stopPropagation();
          fold();
        }}
        onKeyDown={(e) => {
          if (e.key !== "Enter" && e.key !== " ") return;
          e.preventDefault();
          e.stopPropagation();
          fold();
        }}
        aria-expanded={!hidden}
        aria-label={hidden ? "Show its work orders" : "Hide its work orders"}
        title={hidden ? "Show its work orders" : "Hide its work orders"}
      >
        <Chevron open={!hidden} />
      </span>
    );
    return (
      <Fragment key={chat.id}>
        {chatButton(chat, true, all, toggle)}
        {hidden && nested}
        {!hidden &&
          orders.map(({ feature, dot }) => (
            <button
              key={feature.id}
              className={`chat-side__item chat-side__item--order ${on(feature.id) ? "chat-side__item--on" : ""}`}
              onClick={() => {
                setScopePage({ mode: "order", orderId: feature.id });
                if (phone) onCloseDrawer?.();
              }}
              {...rowMenu(() => [
                {
                  label: "Open",
                  onSelect: () => setScopePage({ mode: "order", orderId: feature.id }),
                },
                { label: "Show in the graph", onSelect: () => setScopePage({ mode: "graph" }) },
              ])}
              title={feature.title}
            >
              <OrderDotView dot={dot} />
              <span className="chat-side__name">{feature.title}</span>
            </button>
          ))}
        {!hidden && (more > 0 || ordersAll.has(key)) && (
          <button
            className="chat-side__item chat-side__item--order chat-side__item--quiet"
            onClick={() => setOrdersAll((current) => flip(current, key))}
          >
            {ordersAll.has(key) ? "Show fewer" : `Show ${more} more`}
          </button>
        )}
      </Fragment>
    );
  };
  const activities = Object.fromEntries(
    (projects ?? []).map((p) => [
      p.id,
      projectActivity(
        p.id,
        attention.items,
        attention.running,
        (chats[p.id] ?? []).map(activityOf),
      ),
    ]),
  );
  // The most recently worked on (a chat of it changed) come first, so
  // opening one doesn't move it; the rest fold under "Show all",
  // except any that is busy or on screen. A search looks through them all.
  const recent = Object.fromEntries(
    (projects ?? []).map((p) => [
      p.id,
      (chats[p.id] ?? []).reduce<string | undefined>(
        (at, c) => later(at, c.updated_at),
        undefined,
      ) ?? p.created_at,
    ]),
  );
  const keep = new Set(
    (projects ?? [])
      .filter((p) => p.id === selection.scope || activities[p.id] !== "idle")
      .map((p) => p.id),
  );
  // Projects in a workspace show under it; the rest as before.
  const grouped = (p: Project) => !!p.group_id && !!groups?.some((g) => g.id === p.group_id);
  const ungrouped = (projects ?? []).filter((p) => !grouped(p));
  const listed = sidebarProjects(
    ungrouped,
    recent,
    keep,
    query.trim() || allProjects ? Infinity : RECENT_PROJECTS,
    pinned,
  );
  const folded = sidebarProjects(ungrouped, recent, keep, RECENT_PROJECTS, pinned).hidden;
  // A workspace's dot: its chats' and its projects'.
  const groupActivity = (g: Group): ReturnType<typeof activityOf> => {
    const all = [
      ...(chats[g.id] ?? []).map(activityOf),
      ...membersOf(g.id).map((p) => activities[p.id]),
    ];
    return all.includes("waiting") ? "waiting" : all.includes("running") ? "running" : "idle";
  };
  const togglePin = (id: string) =>
    setPinned((current) => {
      const next = flip(current, id);
      remember(PINNED_KEY, [...next]);
      return next;
    });
  const nameOf = (scope: string) =>
    scope === TOP
      ? "Chats"
      : isGroupScope(scope)
        ? groups?.find((g) => g.id === scope)?.name
        : projects?.find((p) => p.id === scope)?.name;
  const openMatch = (match: ChatMatch) => {
    if (match.scope !== TOP) expand(match.scope);
    select({ scope: match.scope, chat: match.chat });
    setReveal(match.message_id);
  };
  const projectShows = (p: Project) =>
    match(p.name) || (chats[p.id] ?? []).some((c) => match(c.title || "New chat"));
  const visibleProjects = listed.shown.filter(projectShows);
  const flipMembers = (id: string) =>
    setMembersOpen((current) => {
      const next = flip(current, id);
      remember(MEMBERS_OPEN_KEY, [...next]);
      return next;
    });
  const showAll = (on: boolean) => {
    setAllProjects(on);
    remember(ALL_PROJECTS_KEY, on);
  };

  // A project's line, and its chats under it while it is open.
  const projectRow = (p: Project) => {
    const open = expanded.has(p.id) || !!query.trim();
    return (
      <div key={p.id} className="chat-side__group">
        <button
          className={`chat-side__item ${
            selection.scope === p.id && !open ? "chat-side__item--on" : ""
          }`}
          onClick={() => {
            // One project is open at a time: this one opens, with its top
            // chat, and the one open before it closes. The open one closes
            // again, so every project can be folded: only the one on
            // screen, as any other tap is a way to it.
            if (expanded.has(p.id) && selection.scope === p.id && !inArea && !query.trim()) {
              expand(p.id, false);
              return;
            }
            expand(p.id);
            if (selection.scope !== p.id) {
              const top = chats[p.id]?.[0];
              select(top ? { scope: p.id, chat: top.id } : { scope: p.id });
            }
            leaveArea.current?.();
            if (phone) onCloseDrawer?.();
          }}
          aria-expanded={open}
          {...rowMenu(() => projectMenu(p))}
          title={p.name}
        >
          <Chevron open={open} />
          <span className="chat-side__name">{p.name}</span>
          <span
            role="button"
            tabIndex={0}
            className={`chat-side__pin ${pinned.has(p.id) ? "chat-side__pin--on" : ""}`}
            onClick={(e) => {
              e.stopPropagation();
              togglePin(p.id);
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter" && e.key !== " ") return;
              e.preventDefault();
              e.stopPropagation();
              togglePin(p.id);
            }}
            aria-pressed={pinned.has(p.id)}
            aria-label={pinned.has(p.id) ? `Unpin ${p.name}` : `Pin ${p.name}`}
            title={pinned.has(p.id) ? "Unpin" : "Pin to the top"}
          >
            <PinIcon />
          </span>
          <ActivityDot activity={activities[p.id]} />
        </button>
        {open && (
          <>
            {(chats[p.id] ?? []).map((chat) => chatWithOrders(chat, match(p.name)))}
            <button
              className="chat-side__item chat-side__item--sub chat-side__item--quiet"
              onClick={() => void newChat(p.id)}
            >
              + New chat here
            </button>
          </>
        )}
      </div>
    );
  };
  // A workspace's line; open, its chats, then its projects folded below.
  const groupRow = (g: Group) => {
    const members = sidebarProjects(membersOf(g.id), recent, keep, Infinity, pinned).shown;
    const searching = !!query.trim();
    const shownMembers = searching ? members.filter(projectShows) : members;
    const named = match(g.name);
    const groupChats = chats[g.id] ?? [];
    if (
      searching &&
      !named &&
      shownMembers.length === 0 &&
      !groupChats.some((c) => match(c.title || "New chat"))
    ) {
      return null;
    }
    const open = expanded.has(g.id) || searching;
    const membersShown = membersOpen.has(g.id) || searching;
    return (
      <div key={g.id} className="chat-side__group">
        <button
          className={`chat-side__item ${selection.scope === g.id && !open ? "chat-side__item--on" : ""}`}
          onClick={() => {
            const opening = !expanded.has(g.id);
            expand(g.id, opening);
            if (opening && selection.scope !== g.id) {
              const top = groupChats[0];
              select(top ? { scope: g.id, chat: top.id } : { scope: g.id });
            }
            if (opening) leaveArea.current?.();
          }}
          aria-expanded={open}
          {...rowMenu(() => groupMenu(g))}
          title={`${g.name} (workspace)`}
        >
          <Chevron open={open} />
          <WorkspaceIcon />
          <span className="chat-side__name">{g.name}</span>
          <ActivityDot activity={groupActivity(g)} />
        </button>
        {open && (
          <>
            {groupChats.map((chat) => chatButton(chat, true, named))}
            <button
              className="chat-side__item chat-side__item--sub chat-side__item--quiet"
              onClick={() => void newChat(g.id)}
            >
              + New chat here
            </button>
            {members.length === 0 ? (
              <p className="muted chat-side__note chat-side__note--sub">
                No projects yet: move one in from its menu.
              </p>
            ) : (
              <>
                <button
                  className="chat-side__item chat-side__item--sub chat-side__item--quiet"
                  onClick={() => flipMembers(g.id)}
                  aria-expanded={membersShown}
                >
                  <span className="chat-side__name">
                    {members.length} project{members.length === 1 ? "" : "s"}
                  </span>
                  <Chevron open={membersShown} />
                </button>
                {membersShown && (
                  <div className="chat-side__members">{shownMembers.map(projectRow)}</div>
                )}
              </>
            )}
          </>
        )}
      </div>
    );
  };

  // New chat, Search, and the workspaces, projects and chats: the sidebar's
  // lists, which on a phone sit in the app's own sidebar.
  const sideLists = (
    <>
      <button className="chat-side__item" onClick={() => void newChat(TOP)}>
        <PlusIcon />
        New chat
      </button>
      {searching ? (
        <input
          className="chat-side__search"
          autoFocus
          placeholder="Search chats"
          aria-label="Search chats"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              setQuery("");
              setSearching(false);
            }
          }}
          onBlur={() => !query && setSearching(false)}
        />
      ) : (
        <button className="chat-side__item" onClick={() => setSearching(true)}>
          <SearchIcon />
          Search
        </button>
      )}
      <button className="chat-side__item" onClick={() => setShowArchived(true)}>
        <ArchiveIcon />
        Archived
      </button>

      {/* Projects and chats scroll; New chat above and the app's own
            controls below stay put. */}
      <div className="chat-side__scroll">
        {words.length >= MIN_SEARCH && (
          <>
            <div className="chat-side__label">In messages</div>
            {found === null && <p className="muted chat-side__note">Searching…</p>}
            {found?.length === 0 && <p className="muted chat-side__note">Nothing found.</p>}
            {found?.map((match) => (
              <button
                key={`${match.scope}/${match.chat}`}
                className="chat-side__item chat-side__match"
                onClick={() => openMatch(match)}
                title={match.title || "New chat"}
              >
                <span className="chat-side__match-title">
                  {match.title || "New chat"}
                  {nameOf(match.scope) && <span className="muted"> · {nameOf(match.scope)}</span>}
                </span>
                {match.snippet && (
                  <span className="muted chat-side__match-text">{match.snippet}</span>
                )}
              </button>
            ))}
          </>
        )}
        <div className="chat-side__label">
          Workspaces
          <button
            className="ghost chat-side__all"
            onClick={() => {
              setDialogError(null);
              setNaming({ name: "" });
            }}
            title="New workspace"
            aria-label="New workspace"
          >
            <PlusIcon />
          </button>
        </div>
        {(groups ?? []).map(groupRow)}

        <div className="chat-side__label">
          Projects
          <button
            className="ghost chat-side__all"
            onClick={() => {
              setPage(null);
              setShowProjects(true);
              leaveArea.current?.();
            }}
            title="All projects, with New project and Import"
          >
            All
          </button>
        </div>
        {projects === null && <p className="muted chat-side__note">Loading…</p>}
        {projects?.length === 0 && (groups ?? []).length === 0 && (
          <p className="muted chat-side__note">None yet. Start a chat and make it a project.</p>
        )}
        {visibleProjects.map(projectRow)}
        {folded > 0 && !query.trim() && (
          <button
            className="chat-side__item chat-side__item--quiet"
            onClick={() => showAll(!allProjects)}
          >
            {allProjects ? "Show fewer" : `Show all (${folded} more)`}
          </button>
        )}

        <div className="chat-side__label">
          Chats
          <button
            className="ghost chat-side__all"
            onClick={() => void newChat(TOP)}
            title="New chat"
            aria-label="New chat"
          >
            <PlusIcon />
          </button>
        </div>
        {(chats[TOP] ?? []).map((chat) => chatButton(chat, false))}
      </div>
    </>
  );

  return (
    <div className={`dev-shell ${phone ? "dev-shell--phone" : ""}`}>
      {railOpen && (
        <button
          className="dev-shell__scrim"
          aria-label="Close the side panel"
          onClick={closeRails}
        />
      )}
      {phone ? (
        drawerSlot &&
        createPortal(<div className="chat-side chat-side--drawer">{sideLists}</div>, drawerSlot)
      ) : (
        <nav
          className={`chat-side ${sidebar.hidden ? "chat-side--folded" : ""}`}
          aria-label="Chats"
        >
          <div className="chat-side__brand">
            <BrandMark size={16} />
            <span>Commitarium</span>
            <span className="pill chat-side__mode">Developer</span>
          </div>
          <div className="chat-side__place">
            <PlaceSwitch />
          </div>
          <div className="chat-side__areas">{areaNav}</div>
          {sideLists}
          <RailFoot systemNav={systemNav} waiting={waitingForUser} />
        </nav>
      )}

      <main className="dev-shell__main">
        {!phone && (
          <RailHandle
            side="left"
            name="sidebar"
            hidden={sidebar.hidden}
            onToggle={sidebar.toggle}
          />
        )}
        {!inArea && (
          <RailHandle
            side="right"
            name="project cards"
            hidden={cards.hidden}
            onToggle={cards.toggle}
          />
        )}
        {inArea && <div className="dev-shell__page dev-shell__page--area">{areaPage}</div>}
        {showProjects && !inArea && (
          <div className="dev-shell__page">
            <button className="ghost" onClick={() => setShowProjects(false)}>
              ← Back to chat
            </button>
            <Projects
              reachable={reachable}
              onSelect={(id) => {
                // One just imported is not in the list yet: without this the
                // guard for a gone project sends the chat back to the top, and
                // the two fight over it.
                created.current = id;
                loadProjects();
                expand(id);
                select({ scope: id });
              }}
            />
          </div>
        )}
        {inGroup && group && shownPage?.mode === "settings" && !showProjects && !inArea && (
          <div className="dev-shell__page">
            <button className="ghost dev-shell__back" onClick={() => setPage(null)}>
              ← Back to chat
            </button>
            <div className="main__inner">
              <WorkspaceSettings
                key={group.id}
                group={group}
                onUpdated={(updated) =>
                  setGroups((current) =>
                    (current ?? []).map((g) => (g.id === updated.id ? updated : g)),
                  )
                }
                onDelete={() => {
                  setDialogError(null);
                  setDeletingGroup(group);
                }}
              />
            </div>
          </div>
        )}
        {!loose && !inGroup && (
          <ProjectCentre
            key={selection.scope}
            projectId={selection.scope}
            page={showProjects || inArea ? null : shownPage}
            setPage={setScopePage}
            attention={attention.items}
            onForeground={onForeground}
            onRenamed={loadProjects}
          />
        )}
        {/* The chat stays mounted under the project list and the project's
            pages, so a project created there can open its chat on a started
            message, and coming back finds the chat as it was. */}
        <div className="dev-shell__chat" hidden={showProjects || pageOpen || inArea}>
          <ChatView
            onScreen={!(showProjects || pageOpen || inArea)}
            deaf={inArea}
            scope={selection.scope}
            chat={selection.chat}
            title={chatTitle || "New chat"}
            work={signals}
            onConversation={onConversation}
            reveal={reveal}
            onRevealed={() => setReveal(undefined)}
            onMoved={(scope, chat) => {
              created.current = scope;
              expand(scope);
              select({ scope, chat });
              loadProjects();
              void loadChats();
            }}
            onOpenChat={(chat) => select({ scope: selection.scope, chat })}
            planSwitch={false}
            projectName={project?.name}
            projectNameOf={projectName}
            chatName={(chat) => {
              const found = chats[selection.scope]?.find((c) => c.id === chat);
              return found ? found.title || "New chat" : undefined;
            }}
            onOpenOrder={
              loose
                ? undefined
                : inGroup
                  ? (id, projectId) =>
                      projectId && openProject(projectId, { mode: "order", orderId: id })
                  : (id) => setScopePage({ mode: "order", orderId: id })
            }
            chips={
              loose ? (
                <span className="pill chat-view__chip">No project</span>
              ) : inGroup ? (
                <span className="pill chat-view__chip" title="Workspace">
                  <WorkspaceIcon />
                  {group?.name ?? "…"}
                </span>
              ) : null
              // A project's name stands over the chat's title instead.
            }
            actions={
              <>
                {error && <span className="chat-view__error">{error}</span>}
                {loose && (
                  <button
                    className="primary"
                    onClick={() => void makeProject()}
                    disabled={making || !currentChat}
                  >
                    {making ? "Making it a project…" : "Make it a project"}
                  </button>
                )}
              </>
            }
          />
        </div>
      </main>

      <aside
        ref={cardsSwipe}
        className={`dev-shell__cards ${cards.hidden || inArea ? "dev-shell__cards--folded" : ""}`}
        aria-label={loose ? "No project yet" : inGroup ? "Workspace" : "Project"}
      >
        {loose ? (
          <section className="shell-card">
            <h2 className="shell-card__head">No project yet</h2>
            <p className="muted shell-card__text">
              A chat is free talk. When it turns into something to build, make it a project: this
              chat becomes its first conversation, and the project&apos;s vision, work orders,
              agents, preview and sync show here.
            </p>
            <button
              className="primary"
              onClick={() => void makeProject()}
              disabled={making || !currentChat}
            >
              Make it a project
            </button>
          </section>
        ) : null}
        {loose && <LooseAgentsCard />}
        {loose && <OutputsCard owner={TOP} />}
        {inGroup && (
          <WorkspaceCard
            members={membersOf(selection.scope)}
            onOpenProject={(id) => openProject(id)}
            onOpenSettings={() => openGroupSettings(selection.scope)}
          />
        )}
        {inGroup && <OutputsCard owner={selection.scope} />}
        {loose || inGroup ? null : (
          <ProjectCards
            key={selection.scope}
            projectId={selection.scope}
            project={project}
            chat={currentChat}
            attention={attention}
            onOpenPage={(target) => {
              setShowProjects(false);
              setScopePage(target);
            }}
          />
        )}
      </aside>

      {menu && <ContextMenu menu={menu} onClose={closeMenu} />}
      {renaming && (
        <Overlay title="Rename chat" onClose={() => !dialogBusy && setRenaming(null)}>
          <form
            className="chat-dialog"
            onSubmit={(e) => {
              e.preventDefault();
              void rename();
            }}
          >
            <input
              autoFocus
              value={renaming.title}
              maxLength={120}
              aria-label="Chat name"
              onChange={(e) => setRenaming({ ...renaming, title: e.target.value })}
            />
            {dialogError && <p className="chat-view__error">{dialogError}</p>}
            <div className="chat-dialog__actions">
              <button type="button" className="ghost" onClick={() => setRenaming(null)}>
                Cancel
              </button>
              <button
                type="submit"
                className="primary"
                disabled={dialogBusy || !renaming.title.trim()}
              >
                {dialogBusy ? "Renaming…" : "Rename"}
              </button>
            </div>
          </form>
        </Overlay>
      )}
      {showArchived && (
        <ArchivedChats
          places={[
            { scope: TOP, name: "" },
            ...(projects ?? []).map((p) => ({ scope: p.id, name: p.name })),
            ...(groups ?? []).map((g) => ({ scope: g.id, name: g.name })),
          ]}
          onRestored={(chat) => {
            setShowArchived(false);
            void loadChats();
            expand(chat.scope);
            select({ scope: chat.scope, chat: chat.id });
          }}
          onClose={() => setShowArchived(false)}
        />
      )}
      {deleting && (
        <Overlay title="Delete chat?" onClose={() => !dialogBusy && setDeleting(null)}>
          <div className="chat-dialog">
            <p>
              “{deleting.title || "New chat"}” and its messages are deleted for good.
              {deleting.scope !== TOP &&
                (isGroupScope(deleting.scope)
                  ? " The workspace’s notes and its projects stay."
                  : " The project’s notes, vision and work orders stay.")}
            </p>
            {dialogError && <p className="chat-view__error">{dialogError}</p>}
            <div className="chat-dialog__actions">
              <button type="button" className="ghost" onClick={() => setDeleting(null)}>
                Cancel
              </button>
              <button className="danger" disabled={dialogBusy} onClick={() => void remove()}>
                {dialogBusy ? "Deleting…" : "Delete"}
              </button>
            </div>
          </div>
        </Overlay>
      )}
      {naming && (
        <Overlay
          title={naming.id ? "Rename workspace" : "New workspace"}
          onClose={() => !dialogBusy && setNaming(null)}
        >
          <form
            className="chat-dialog"
            onSubmit={(e) => {
              e.preventDefault();
              void nameGroup();
            }}
          >
            {!naming.id && (
              <p className="muted">
                A workspace groups related projects, such as an app&apos;s API and its UI, with
                chats of its own that see and act on each of them.
              </p>
            )}
            <input
              autoFocus
              value={naming.name}
              maxLength={120}
              placeholder="Name"
              aria-label="Workspace name"
              onChange={(e) => setNaming({ ...naming, name: e.target.value })}
            />
            {dialogError && <p className="chat-view__error">{dialogError}</p>}
            <div className="chat-dialog__actions">
              <button type="button" className="ghost" onClick={() => setNaming(null)}>
                Cancel
              </button>
              <button
                type="submit"
                className="primary"
                disabled={dialogBusy || !naming.name.trim()}
              >
                {dialogBusy
                  ? naming.id
                    ? "Renaming…"
                    : "Creating…"
                  : naming.id
                    ? "Rename"
                    : "Create"}
              </button>
            </div>
          </form>
        </Overlay>
      )}
      {deletingProject && (
        <Overlay title="Delete project?" onClose={() => !dialogBusy && setDeletingProject(null)}>
          <div className="chat-dialog">
            <p>
              “{deletingProject.project.name}”, its chats, work and code are deleted for good, and
              its app goes offline. This can&apos;t be undone.
            </p>
            {dialogError && <p className="chat-view__error">{dialogError}</p>}
            <div className="chat-dialog__actions">
              <button type="button" className="ghost" onClick={() => setDeletingProject(null)}>
                Cancel
              </button>
              <button className="danger" disabled={dialogBusy} onClick={() => void removeProject()}>
                {dialogBusy ? "Deleting…" : deletingProject.force ? "Stop and delete" : "Delete"}
              </button>
            </div>
          </div>
        </Overlay>
      )}
      {deletingGroup && (
        <Overlay title="Delete workspace?" onClose={() => !dialogBusy && setDeletingGroup(null)}>
          <div className="chat-dialog">
            <p>
              “{deletingGroup.name}” and its own chats are deleted for good. Its projects stay,
              moved out of it, with their chats.
            </p>
            {dialogError && <p className="chat-view__error">{dialogError}</p>}
            <div className="chat-dialog__actions">
              <button type="button" className="ghost" onClick={() => setDeletingGroup(null)}>
                Cancel
              </button>
              <button className="danger" disabled={dialogBusy} onClick={() => void removeGroup()}>
                {dialogBusy ? "Deleting…" : "Delete"}
              </button>
            </div>
          </div>
        </Overlay>
      )}
    </div>
  );
}

// The selected project's pages in the centre. It stays mounted while the
// project is selected, page open or not, so its preview setup is followed
// as on the project page.
function ProjectCentre({
  projectId,
  page,
  setPage,
  attention,
  onForeground,
  onRenamed,
}: {
  projectId: string;
  /** The page on screen, or null while the chat shows. */
  page: PageTarget | null;
  setPage: (page: PageTarget | null) => void;
  attention: AttentionItem[];
  onForeground: (featureId: string | null) => void;
  /** The project's settings renamed it. */
  onRenamed: () => void;
}) {
  const pages = useProjectPages(projectId, { page, setPage });
  const items = useMemo(
    () => attention.filter((i) => i.project_id === projectId),
    [attention, projectId],
  );
  const { mode, orderId, project } = pages;
  useEffect(() => {
    onForeground(mode === "order" ? orderId : null);
  }, [mode, orderId, onForeground]);
  useEffect(() => () => onForeground(null), [onForeground]);
  if (!mode) return null;

  const fill = mode === "order" || mode === "graph";
  return (
    <div className={`dev-shell__page ${fill ? "dev-shell__page--fill" : ""}`}>
      <button className="ghost dev-shell__back" onClick={() => setPage(null)}>
        ← Back to chat
      </button>
      <div className={`main__inner ${fill ? "main__inner--fill" : ""}`}>
        {pages.error && <div className="banner banner--error">{pages.error}</div>}
        {/* What the project page's overview showed besides its work. */}
        {mode === "settings" && project && (
          <div className="dev-shell__extras">
            {project.app && !pages.needsStack && <MarketplaceRelease projectId={projectId} />}
            <ProjectCost projectId={projectId} onOpenOrder={pages.openOrder} />
          </div>
        )}
        <ProjectPageBody pages={pages} attention={items} onLoaded={onRenamed} />
      </div>
    </div>
  );
}

function describe(e: unknown): string {
  return e instanceof ApiError ? e.message : String(e);
}

function PlusIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" aria-hidden>
      <path d="M8 3v10M3 8h10" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
    </svg>
  );
}

function PinIcon() {
  return (
    <svg width="12" height="12" viewBox="0 0 16 16" aria-hidden>
      <path
        d="M6 2h4v5l2 2v1H4V9l2-2V2Zm2 8v4"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function WorkspaceIcon() {
  return (
    <svg width="12" height="12" viewBox="0 0 16 16" aria-hidden className="chat-side__workspace">
      <rect
        x="2"
        y="2"
        width="5"
        height="5"
        rx="1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <rect
        x="9"
        y="2"
        width="5"
        height="5"
        rx="1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <rect
        x="2"
        y="9"
        width="5"
        height="5"
        rx="1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <rect
        x="9"
        y="9"
        width="5"
        height="5"
        rx="1"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
      />
    </svg>
  );
}

function ArchiveIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" aria-hidden>
      <path
        d="M2.5 3.5h11v3h-11zM3.5 6.5v6h9v-6M6.5 9h3"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function SearchIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" aria-hidden>
      <circle cx="7" cy="7" r="4.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
      <path d="m10.5 10.5 3 3" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </svg>
  );
}

function Chevron({ open }: { open: boolean }) {
  return (
    <svg
      width="10"
      height="10"
      viewBox="0 0 10 10"
      aria-hidden
      className={`chat-side__chevron ${open ? "chat-side__chevron--open" : ""}`}
    >
      <path
        d="M3 2l3 3-3 3"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}
