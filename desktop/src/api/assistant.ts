import { developerModeOn } from "../devMode";
import { request } from "./client";

// The assistant (ASSISTANT_PLAN.md): one conversation at the top level
// ("commitarium") and one per project, with actions the user approves.

export interface AssistantSettings {
  agent: string;
  model: string;
  /** The models that need explicit approval: the model guide's Premium and
   * unrated models (ADR-031). Read-only; tiers are set in the model guide. */
  ask_before: string[];
  /** The highest reasoning effort the assistant may choose. */
  max_effort?: string;
  /** Deployed apps change only when asked, instead of taking each piece of
   * finished work on their own (on a server). */
  manual_deploys?: boolean;
  /** "on": the server speaks and listens itself on a call. Absent: calls use
   * the phone's own voice and recognition. */
  voice?: "on";
  /** The recognition model the server listens with; absent, the one it
   * comes with. */
  hearing?: string;
  /** The voice runs on the server's NVIDIA graphics card, where it has one
   * Docker can reach. */
  voice_card?: boolean;
  /** The experimental voice she speaks with on that card; absent, her own. */
  voice_engine?: string;
  updated_at?: string;
}

export interface AssistantMessage {
  id: string;
  role: "user" | "assistant" | "event";
  text: string;
  /** The files attached to it, among the scope's documents. */
  attachments?: string[];
  /** The files a helper made, on the event that hands them back
   * (HELPERS_PLAN.md). */
  outputs?: string[];
  /** The assistant's questions with suggested answers (ADR-039), each
   * answered once. */
  questions?: AssistantQuestion[];
  /** A user's message said aloud on a call. */
  spoken?: boolean;
  /** She ends the call this reply is heard on, once said: the user asked. */
  hang_up?: boolean;
  /** The project the call's picture turns to while this reply is said, when she chose one. */
  show?: string;
  /** With show: the picture opens that project. */
  show_inside?: boolean;
  /** The cards the user said yes to aloud on a call; the app approves them
   * as a tap would. */
  approve?: string[];
  occurred_at: string;
}

/** A question the assistant asked, with the answers it suggests. */
export interface AssistantQuestion {
  id: string;
  text: string;
  options: string[];
  /** The option the assistant would pick. */
  /** The answer the assistant would pick, or -1 for a fact about the user. */
  suggested: number;
  /** Set once answered; option is absent when the user wrote their own. */
  answer?: { option?: number; text: string; answered_at: string };
}

export type AssistantActionType =
  | "create_workspace"
  | "move_project"
  | "delete_workspace"
  | "create_work_order"
  | "start_work_order"
  | "change_models"
  | "add_vision_item"
  | "start_autopilot"
  | "drop_goal_item"
  | "set_say"
  | "continue_work_order"
  | "recover_work_order"
  | "approve_packages"
  | "decline_packages"
  | "close_work_order"
  | "merge_work_order"
  | "link_work_orders"
  | "create_app"
  | "plan_project"
  | "set_up_preview"
  | "write_vision"
  | "set_up_stack"
  | "answer_helper"
  | "write_brief"
  | "accept_brief"
  | "design_stack"
  | "apply_stack"
  | "research"
  | "delegate"
  | "revise"
  | "update_plan"
  | "build_plan"
  | "deploy_app"
  | "set_apps_page"
  | "list_on_apps_page"
  | "add_domain"
  | "install_authentik"
  | "set_app_access"
  | "set_homelab"
  /** A card kept from when a plan was opened in a chat: Mayka no longer
   * proposes it, and approving one settles it without doing anything. */
  | "start_planning";

export interface AssistantAction {
  id: string;
  message_id: string;
  type: AssistantActionType;
  reason: string;
  title: string;
  description: string;
  vision_item_id: string;
  steps: "" | "full" | "planned" | "quick";
  lead_agent: string;
  lead_model: string;
  reviewer_agent: string;
  reviewer_model: string;
  work_order_id: string;
  when: "" | "now" | "next_turn";
  /** For continue_work_order: what to tell its agents; empty retries. For
   * set_up_preview: what fails, when the assistant knows. For answer_helper:
   * the assistant's answer. */
  guidance?: string;
  /** For recover_work_order: how it recovers the blocked run. */
  how?:
    | ""
    | "recheck"
    | "continue"
    | "message"
    | "fresh_conversation"
    | "back_to_ready"
    | "public"
    | "private"
    | "company"
    | "off"
    | "list"
    | "hide"
    | "on"
    | "wildcard"
    | "each_name";
  /** For the server's cards (MULTI_DOMAIN_PLAN.md, M5): the domain it acts
   * on; for deploy_app, the domain of the address it proposes, with name
   * (empty for the domain itself) and its extra addresses. */
  domain?: string;
  name?: string;
  aliases?: { domain: string; name: string }[];
  /** For set_app_access: the app's main address, empty for this project's
   * app, and the groups that may open it with company sign-in. */
  app?: string;
  groups?: string[];
  /** The user asked for exactly this change: a card the app applies goes
   * ahead by itself, unless it removes, stops or moves something. */
  asked?: boolean;
  updated_at?: string;
  /** For answer_helper: the helper it answers; for a card from a helper's
   * result, the helper that proposed it (ADR-035). */
  helper?: string;
  /** For create_work_order: its brief is written before it starts. */
  brief?: boolean;
  /** For create_app and plan_project: all the assistant gathered, for the
   * app's planner, and what it assumed where the user did not say (ADR-035). */
  app_brief?: string;
  assumptions?: string[];
  /** For create_app and plan_project from a chat that talked of other
   * things first: the opening words of the message where the new project
   * came up. The chat becomes the project's from there; earlier talk is
   * deleted. */
  topic_start?: string;
  /** For build_plan: the plan to build. For update_plan: the plan it
   * revised, or, once applied, the new plan it wrote. */
  plan_id?: string;
  /** For update_plan: the plan's sections (description is its goal). */
  decisions?: string[];
  open_questions?: string[];
  plan_items?: {
    priority: number;
    title: string;
    description: string;
    items?: { title: string; description: string }[];
  }[];
  /** For update_plan: the written plan, and the research and files it was
   * written from, by name. */
  plan_document?: string;
  plan_uses?: string[];
  stack_presets?: string[];
  frameworks?: string;
  /** For add_vision_item and start_autopilot: 0 for P0, 1 for P1, and so on. */
  priority: number;
  /** For a work order to create or start: the work order ID, or the title of
   * another action, it waits for; it starts once that has merged. */
  after?: string;
  /** For link_work_orders: existing work orders and what each builds on. */
  links?: { work_order_id: string; builds_on: string[] }[];
  /** applying: the server's host is applying it, or will once it runs. */
  status: "proposed" | "applied" | "dismissed" | "failed" | "applying";
  premium?: string[];
  result?: string;
  /** The project the action acts on: in a workspace's chat, the one of its
   * projects it names; once a create_app or plan_project card is applied,
   * the project it created. Empty in a project's own chat. */
  project_id?: string;
  /** For move_project, the workspace the projects move into (empty moves
   * them out); for delete_workspace, the one to delete. Once a
   * create_workspace card is applied, the workspace it created. */
  workspace_id?: string;
  /** For create_workspace and move_project, the projects to move. */
  project_ids?: string[];
  /** Why what follows an applied create_app or plan_project failed: its
   * chat moving in, the app's start, or the project's planning. Approving
   * the card again finishes it on the same project. */
  start_failed?: string;
  /** Autopilot took it over. */
  auto_tried?: boolean;
  /** Mayka's choice (ADR-041): true takes it, applied right after her
   * turn; false asks for it as a card. */
  take?: boolean;
  /** A hard limit left it for the user instead of applying it. */
  left_for_user?: boolean;
  /** Why it was left for the user, in plain words. */
  left_reason?: string;
  /** Its work order already got where it leads, so it was not needed: it
   * counts as applied, and result says why ("Already started."). */
  settled?: boolean;
  /** Mayka took the card back herself while it waited: it counts as
   * dismissed, and result is her reason. */
  withdrawn?: boolean;
  /** She withdrew it on the user's no: its work is not offered again. */
  on_users_no?: boolean;
  /** Autopilot holds it until the work it follows (after) has merged. */
  queued?: boolean;
  /** Autopilot created the work order without starting it; a queued start follows. */
  hold_start?: boolean;
}

/** An autopilot goal: the open items of one vision priority. */
export interface AutopilotGoal {
  title: string;
  level: number;
  items: { id: string; label: string; title: string; work_order_id?: string; done: boolean }[];
  /** Items Mayka dropped when the user said to skip them; they no longer
   * count toward the goal. */
  dropped?: { id: string; label: string; title: string; reason?: string }[];
  status: "active" | "done" | "stopped";
  started_at: string;
  ended_at?: string;
}

export interface Conversation {
  scope: string;
  /** The chat this is (ADR-038), and its title; absent on older coordinators. */
  chat?: string;
  title?: string;
  status: "idle" | "running";
  agent: string;
  model: string;
  messages: AssistantMessage[];
  actions: AssistantAction[];
  notes: string;
  goal?: AutopilotGoal;
  /** Mayka's own words on how much she does in the project (ADR-041); the
   * level is the project's assistant mode. */
  say?: { words: string; updated_at: string };
  /** The user's messages sent while the assistant answered; they start its
   * next turn. */
  queued?: AssistantMessage[];
  /** A new app being set up, until it starts building (APPS_PLAN.md). */
  launch?: { stage: LaunchStage; started_at: string };
  /** Research still being looked up; the user can carry on meanwhile. */
  researching?: string[];
  /** The general helpers this chat briefed that are still at work, by task. */
  helping?: string[];
  /** Those helpers by ID, whose files show beside the chat as they are
   * built (H8); helpers that test the app are not among them. */
  helpers_at_work?: { id: string; title: string }[];
  updated_at: string;
  /** Set while the last turn waits for its agent's login: the message is
   * kept and sent once the agent works (needs_user: the user signs in). */
  sign_in?: { agent: string; since: string; needs_user?: boolean; retry_at?: string };
  /** The item the user opened the assistant on (ADR-035). */
  focus?: AssistantFocus;
  /** When the current or last turn started, its automatic retries included. */
  turn_started_at?: string;
  /** What the assistant is doing while it answers. */
  activity?: AssistantActivity;
  /** The last turn ended without a reply once its automatic retries ran out. */
  failure?: { message_id: string; detail?: string };
}

/** The assistant's latest step while it answers: plain words, and what it
 * looked at (a path, a command, a search) for Developer mode. */
export interface AssistantActivity {
  label: string;
  detail?: string;
  started_at?: string;
  /** The automatic retry running, from 1. */
  retry?: number;
  /** The start of her answer as she writes it, when her agent streams it. */
  reply?: string;
  /** What she says aloud while she works, on a call; each said once. */
  said?: string[];
}

/** What the conversation is about: a work order, the vision, or the stack. */
export interface AssistantFocus {
  kind: "work_order" | "vision" | "stack" | "sign_in" | "serving";
  work_order_id?: string;
  /** What the chip says; the coordinator fills it in. */
  label?: string;
}

export type LaunchStage = "vision" | "setup" | "building";

/** A chat in a scope (ADR-038). */
export interface ChatSummary {
  id: string;
  scope: string;
  title: string;
  status: "idle" | "running";
  archived?: boolean;
  /** When the user last wrote in it. */
  used_at: string;
  created_at: string;
  updated_at: string;
}

/** The top level, outside any project. */
export const TOP_LEVEL = "commitarium";
/** Mayka's own chat there: always the same one, behind her button and her
 * tab, and no chat of the list. */
export const MAYKA_CHAT = "mayka";

/** A scope, which acts on its most recently used chat, or one chat in it. */
export type ChatTarget = string | { scope: string; chat?: string };

const conversationPath = (target: ChatTarget) => {
  const { scope, chat } = typeof target === "string" ? { scope: target, chat: undefined } : target;
  const path = `/api/v1/assistant/conversations/${encodeURIComponent(scope)}`;
  return chat ? `${path}/chats/${encodeURIComponent(chat)}` : path;
};

export const getAssistantSettings = (): Promise<AssistantSettings> =>
  request("/api/v1/assistant/settings");

export const saveAssistantSettings = (settings: AssistantSettings): Promise<AssistantSettings> =>
  request("/api/v1/assistant/settings", { method: "PUT", body: settings });

export const getConversation = (scope: ChatTarget): Promise<Conversation> =>
  request(conversationPath(scope));

// The server's host tells the coordinator what the server is like, so
// Mayka knows it with no app open (THIN_CLIENT_PLAN.md, T1).
export const sendToAssistant = (
  scope: ChatTarget,
  message: string,
  key: string,
  attachments: string[] = [],
  /** Said aloud on a call: she answers to be heard (src/voice). */
  spoken = false,
  /** The project on screen, told to her own chat (MAYKA_EVERYWHERE_PLAN.md). */
  viewing: string | null = null,
): Promise<Conversation> =>
  request<Conversation>(`${conversationPath(scope)}/messages`, {
    method: "POST",
    body: {
      message,
      developer_mode: developerModeOn(),
      ...(attachments.length ? { attachments } : {}),
      ...(spoken ? { spoken } : {}),
      ...(viewing ? { viewing } : {}),
    },
    idempotencyKey: key,
  });

/** Runs again the turn whose automatic retries ran out. */
export const retryAssistantTurn = (scope: ChatTarget): Promise<Conversation> =>
  request(`${conversationPath(scope)}/retry`, { method: "POST" });

/** Focus the conversation on an item, or clear the focus with null. */
export const setAssistantFocus = (
  scope: ChatTarget,
  focus: AssistantFocus | null,
): Promise<Conversation> =>
  focus
    ? request(`${conversationPath(scope)}/focus`, { method: "PUT", body: focus })
    : request(`${conversationPath(scope)}/focus`, { method: "DELETE" });

export const saveAssistantNotes = (scope: ChatTarget, notes: string): Promise<Conversation> =>
  request(`${conversationPath(scope)}/notes`, { method: "PUT", body: { notes } });

/** What approving delete_workspace in that workspace's own chat answers:
 * the chat went with the workspace. */
export interface DeletedWorkspace {
  deleted_workspace: string;
  result: string;
}

export const isDeletedWorkspace = (answer: unknown): answer is DeletedWorkspace =>
  typeof answer === "object" && answer !== null && "deleted_workspace" in answer;

/** Fired with the workspace's ID when Mayka deleted it from its own chat. */
export const WORKSPACE_DELETED = "commitarium:workspace-deleted";

/** Run an action the assistant proposed. A premium model needs
 * confirm_premium; start also starts a created work order. */
export const approveAssistantAction = (
  scope: ChatTarget,
  actionId: string,
  options: {
    start?: boolean;
    confirm_premium?: boolean;
    /** The user's choice over the card's agents and models, for a new or
     * started work order. */
    lead_agent?: string;
    lead_model?: string;
    reviewer_agent?: string;
    reviewer_model?: string;
  },
): Promise<Conversation | DeletedWorkspace> =>
  request<Conversation | DeletedWorkspace>(
    `${conversationPath(scope)}/actions/${encodeURIComponent(actionId)}/approve`,
    { method: "POST", body: options },
  );

export const dismissAssistantAction = (
  scope: ChatTarget,
  actionId: string,
): Promise<Conversation> =>
  request(`${conversationPath(scope)}/actions/${encodeURIComponent(actionId)}/dismiss`, {
    method: "POST",
  });

/** Tells Mayka's own chat what landed while the user is on the standing
 * call, and wakes her to say it. */
export const tellLanded = (text: string): Promise<unknown> =>
  request(`${conversationPath({ scope: TOP_LEVEL, chat: MAYKA_CHAT })}/announced`, {
    method: "POST",
    body: { text },
  });

export const startAutopilot = (scope: string, level: number): Promise<Conversation> =>
  request(`${conversationPath(scope)}/autopilot`, { method: "POST", body: { level } });

export const stopAutopilot = (scope: string): Promise<Conversation> =>
  request(`${conversationPath(scope)}/autopilot`, { method: "DELETE" });

/** The autopilot goals that are on, and the apps still being set up, by
 * project ID. */
export const listAutopilotGoals = (): Promise<{
  goals: Record<string, AutopilotGoal>;
  launches?: Record<string, LaunchStage>;
}> => request("/api/v1/assistant/autopilot");

/** Launch a new app: once its vision is written, the coordinator sets up
 * its stack, and Mayka, building everything, builds the vision. */
/** A scope's open chats, the most recently used first. */
export interface ChatMatch {
  scope: string;
  chat: string;
  title: string;
  snippet: string;
  message_id?: string;
  at: string;
}

/** The open chats, in every scope, that hold the query's words. */
export const searchChats = (query: string): Promise<ChatMatch[]> =>
  request<{ matches: ChatMatch[] }>(
    `/api/v1/assistant/chat-search?q=${encodeURIComponent(query)}`,
  ).then((r) => r.matches);

/** A scope's chats; with `archived`, the archived ones too. */
export const listChats = (scope: string, archived = false): Promise<ChatSummary[]> =>
  request<{ chats: ChatSummary[] }>(
    `${conversationPath(scope)}/chats${archived ? "?archived=true" : ""}`,
  ).then((r) => r.chats);

/** Hides a chat from its scope's list. Its history stays, and writing in it
 * or restoring it brings it back. */
export const archiveChat = (scope: string, chat: string): Promise<ChatSummary> =>
  request(`${conversationPath({ scope, chat })}/archive`, { method: "POST" });

/** Puts an archived chat back on its scope's list. */
export const restoreChat = (scope: string, chat: string): Promise<ChatSummary> =>
  request(`${conversationPath({ scope, chat })}/restore`, { method: "POST" });

/** Starts a chat in a scope; it is named after its first message. */
export const createChat = (scope: string): Promise<Conversation> =>
  request(`${conversationPath(scope)}/chats`, { method: "POST" });

/** Names a chat. */
export const renameChat = (scope: string, chat: string, title: string): Promise<ChatSummary> =>
  request(conversationPath({ scope, chat }), { method: "PATCH", body: { title } });

/** Deletes a chat and its history for good; the project's notes, vision and
 * work orders stay. A chat Mayka is still answering in is refused (409). */
export const deleteChat = (scope: string, chat: string): Promise<void> =>
  request(conversationPath({ scope, chat }), { method: "DELETE" });

/** Makes a loose chat a project (ADR-038): the chat moves into the new
 * project as its first chat, and its planning starts from the chat. */
export const makeChatProject = (chat: string): Promise<Conversation> =>
  request(`${conversationPath({ scope: "commitarium", chat })}/project`, { method: "POST" });

/** Answers a question of the assistant's with one of its options or the
 * user's own words; the answer goes into the chat as the user's message. */
export const answerAssistantQuestion = (
  target: { scope: string; chat: string },
  messageId: string,
  questionId: string,
  answer: { option: number } | { text: string },
): Promise<Conversation> =>
  request(
    `${conversationPath(target)}/messages/${encodeURIComponent(messageId)}/questions/${encodeURIComponent(questionId)}/answer`,
    { method: "POST", body: answer },
  );

/** Answers several questions of the assistant's message at once; the
 * answers go into the chat as one message of the user's, so the assistant
 * hears them all in one turn. */
export const answerAssistantQuestions = (
  target: { scope: string; chat: string },
  messageId: string,
  answers: ({ question: string } & ({ option: number } | { text: string }))[],
): Promise<Conversation> =>
  request(`${conversationPath(target)}/messages/${encodeURIComponent(messageId)}/answers`, {
    method: "POST",
    body: { answers },
  });

export const startLaunch = (scope: string): Promise<Conversation> =>
  request(`${conversationPath(scope)}/launch`, { method: "POST" });
