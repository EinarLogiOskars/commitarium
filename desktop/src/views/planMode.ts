import type {
  AssistantAction,
  AssistantActionType,
  AssistantMessage,
  AssistantQuestion,
} from "../api/assistant";
import type { VisionPlanning } from "../api/types";

// Planning as a mode of the chat (ADR-039): where a chat stands with its
// project's planning, and what each plan update changed.

/** A chat's part in its project's planning: no vision to plan, not planned,
 * paused, planned in this chat, or planned in another one. */
export type ChatPlanning =
  | { kind: "none" }
  | { kind: "off" }
  | { kind: "paused" }
  | { kind: "here"; round: boolean }
  | { kind: "elsewhere"; chat: string };

/** Where chat stands with the planning of a project's vision (null without
 * a vision). Planning without a chat, as older records have, is every
 * chat's. */
export function chatPlanning(
  vision: { planning?: VisionPlanning } | null,
  chat: string | undefined,
): ChatPlanning {
  if (!vision) return { kind: "none" };
  const planning = vision.planning;
  if (planning?.status === "paused") return { kind: "paused" };
  if (planning?.status !== "planning") return { kind: "off" };
  if (planning.chat && chat && planning.chat !== chat) {
    return { kind: "elsewhere", chat: planning.chat };
  }
  return { kind: "here", round: !!planning.round };
}

/** What an update_plan changed since the chat's update before it. */
export interface PlanChange {
  decided: string[];
  added: string[];
  changed: string[];
  /** Whether it set a new goal, or a new stack. */
  goal: boolean;
  stack: boolean;
  /** Whether it wrote the plan's first draft, or revised it. */
  document: "drafted" | "revised" | null;
  /** Slices (items or sub-items) it removed from the build plan. */
  removed: string[];
}

/** The chat's plan updates by action ID, each with the decisions it settled,
 * the build plan items it added or changed, and whether it set the goal or
 * the stack. An update replaces the lists it carries, so each is compared
 * with the last one that carried them; the chat's first update counts all
 * it has as new. */
export function planChanges(actions: AssistantAction[]): Map<string, PlanChange> {
  const changes = new Map<string, PlanChange>();
  let decisions: Set<string> | null = null;
  let items: Map<string, { title: string; shape: string }> | null = null;
  let goal = "";
  let stack = "";
  let document = "";
  for (const action of actions) {
    if (action.type !== "update_plan" || action.status === "failed") continue;
    const change: PlanChange = {
      decided: [],
      added: [],
      changed: [],
      goal: false,
      stack: false,
      document: null,
      removed: [],
    };
    if (action.decisions?.length) {
      change.decided = action.decisions.filter((d) => !decisions?.has(d));
      decisions = new Set(action.decisions);
    }
    if (action.plan_items?.length) {
      const next = planSlices(action.plan_items);
      for (const [key, { title, shape }] of next) {
        const before = items?.get(key);
        if (before === undefined) change.added.push(title);
        else if (before.shape !== shape) change.changed.push(title);
      }
      // Removed slices are said only once the plan is written, where they
      // are a revision rather than the plan taking shape.
      if (items && document) {
        for (const [key, { title }] of items) if (!next.has(key)) change.removed.push(title);
      }
      items = next;
    }
    const nextGoal = action.description?.trim() ?? "";
    if (nextGoal && nextGoal !== goal) {
      change.goal = true;
      goal = nextGoal;
    }
    if (action.stack_presets?.length) {
      const nextStack = `${action.stack_presets.join(",")}\n${action.frameworks ?? ""}`;
      change.stack = nextStack !== stack;
      stack = nextStack;
    }
    const nextDocument = action.plan_document?.trim() ?? "";
    if (nextDocument && nextDocument !== document) {
      change.document = document ? "revised" : "drafted";
      document = nextDocument;
    }
    changes.set(action.id, change);
  }
  return changes;
}

/** A build plan's items and their sub-items (the slices) by title, each
 * with what it says, to compare one update with the next. */
function planSlices(
  planItems: NonNullable<AssistantAction["plan_items"]>,
): Map<string, { title: string; shape: string }> {
  const slices = new Map<string, { title: string; shape: string }>();
  for (const item of planItems) {
    const subs = item.items ?? [];
    slices.set(item.title.trim().toLowerCase(), {
      title: item.title,
      shape: `${item.priority}\n${item.description}\n${subs.length}`,
    });
    for (const sub of subs) {
      slices.set(`${item.title.trim().toLowerCase()}\n${sub.title.trim().toLowerCase()}`, {
        title: sub.title,
        shape: `${item.priority}\n${sub.description}`,
      });
    }
  }
  return slices;
}

/** Whether a plan update changed what the plan shows: its decisions, goal,
 * stack, or build plan. One that only moved the open questions or the step
 * is not said in the chat. */
export function planChangeShows(change: PlanChange | undefined): boolean {
  if (!change) return true;
  return (
    change.decided.length > 0 ||
    change.added.length > 0 ||
    change.changed.length > 0 ||
    change.goal ||
    change.stack ||
    change.document !== null ||
    change.removed.length > 0
  );
}

/** Where a planning stands for its controls: talking until the plan is
 * written, then drafted, when it can be reviewed and built. */
export function planPhase(planning: VisionPlanning | undefined): "talking" | "drafted" {
  return planning?.phase === "drafted" && !!planning.document ? "drafted" : "talking";
}

/** What the Write the plan control sends the assistant, in the user's
 * words. */
export const WRITE_THE_PLAN = "This is enough to go on: write the first draft of the plan.";

/** A list said in a line: the first few, and how many more. */
export function someOf(titles: string[], shown = 3): string {
  const more = titles.length - shown;
  return more > 0 ? `${titles.slice(0, shown).join(", ")} and ${more} more` : titles.join(", ");
}

/** What the user answered a question with, or null while it is open. */
export function answerText(question: AssistantQuestion): string | null {
  const answer = question.answer;
  if (!answer) return null;
  if (answer.option !== undefined && question.options[answer.option] !== undefined) {
    return question.options[answer.option];
  }
  return answer.text;
}

/** The oldest of cards (proposed action cards the user can act on) to keep
 * above the message box, with how many such cards wait: one the chat has
 * moved past, by a later message of the user's or of Mayka's. A card under
 * the chat's last message is in sight already, so it is not repeated. */
export function pinnedCard(
  messages: AssistantMessage[],
  cards: AssistantAction[],
): { action: AssistantAction; count: number } | null {
  const position = new Map(messages.map((message, index) => [message.id, index]));
  const last = messages.map((message) => message.role !== "event").lastIndexOf(true);
  const waiting = cards
    .filter((action) => action.status === "proposed")
    .map((action) => ({ action, at: position.get(action.message_id) ?? -1 }))
    .filter((card) => card.at >= 0 && card.at < last)
    .sort((a, b) => a.at - b.at);
  return waiting.length > 0 ? { action: waiting[0].action, count: waiting.length } : null;
}

/** The assistant's messages whose questions the user has since passed over
 * by writing a later message: they stay answerable but quiet. */
export function passedOverQuestions(messages: AssistantMessage[]): Set<string> {
  const passed = new Set<string>();
  let laterUser = false;
  for (let index = messages.length - 1; index >= 0; index--) {
    const message = messages[index];
    if (message.role === "user") laterUser = true;
    else if (message.role === "assistant" && message.questions?.length && laterUser) {
      passed.add(message.id);
    }
  }
  return passed;
}

/** The row a number key picks in a question with options answers: the
 * option's index, options itself for "Something else…", or null. */
export function pickedByKey(key: string, options: number): number | null {
  if (!/^[1-9]$/.test(key)) return null;
  const index = Number(key) - 1;
  return index <= options ? index : null;
}

/** Cards there is only one of at a time: a newer one replaces the last. */
const ONE_AT_A_TIME = new Set<AssistantActionType>([
  "create_app",
  "plan_project",
  "write_vision",
  "set_up_stack",
  "design_stack",
  "apply_stack",
  "set_up_preview",
  "start_planning",
  "build_plan",
  "deploy_app",
  "set_apps_page",
  "set_homelab",
  "start_autopilot",
]);

/** Why a proposed card cannot be acted on now, by its id: a newer card of
 * the same kind replaced it, or Mayka is answering a message written after
 * it, which may change it. */
export function heldCards(
  messages: AssistantMessage[],
  actions: AssistantAction[],
  answering: boolean,
): Map<string, string> {
  const position = new Map(messages.map((message, index) => [message.id, index]));
  const at = (action: AssistantAction) => position.get(action.message_id) ?? -1;
  const lastUser = messages.map((message) => message.role).lastIndexOf("user");
  const held = new Map<string, string>();
  for (const action of actions) {
    if (action.status !== "proposed") continue;
    const newer = actions.some(
      (other) =>
        other !== action &&
        other.type === action.type &&
        // In a workspace's chat or her own, each project has its own.
        (other.project_id ?? "") === (action.project_id ?? "") &&
        ONE_AT_A_TIME.has(action.type) &&
        at(other) > at(action),
    );
    if (newer) held.set(action.id, "Replaced by Mayka's newer proposal.");
    else if (answering && at(action) < lastUser)
      held.set(action.id, "Waiting for Mayka's answer to your message…");
  }
  return held;
}
