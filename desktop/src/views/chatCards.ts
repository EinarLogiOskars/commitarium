import type {
  AssistantAction,
  AssistantActionType,
  AssistantMessage,
  AssistantQuestion,
} from "../api/assistant";

// The chat's cards and questions: which card stays above the message box,
// which cannot be acted on now, and the plan a Build it card names.

/** The title of the plan a Build it card builds, or "" when nothing names
 * it: from the project's plans (titles, by "<project>/<plan id>"), else
 * from the update_plan that wrote it in this chat (the same reply's, for
 * the same project, for a card that names no plan yet), else the card's own
 * title. Only an update_plan that was applied wrote a plan: one that failed,
 * was dismissed or still waits lends no title. project is the project the
 * card acts on. */
export function buildPlanTitle(
  action: AssistantAction,
  actions: AssistantAction[],
  titles: ReadonlyMap<string, string>,
  project: string,
): string {
  const kept = action.plan_id ? titles.get(`${project}/${action.plan_id}`) : undefined;
  if (kept) return kept;
  let wrote = "";
  for (const other of actions) {
    if (other.type !== "update_plan" || other.status !== "applied" || !other.title.trim()) continue;
    if ((other.project_id ?? "") !== (action.project_id ?? "")) continue;
    const same = action.plan_id
      ? other.plan_id === action.plan_id
      : other.message_id === action.message_id;
    if (same) wrote = other.title.trim();
  }
  return wrote || action.title.trim();
}

/** A Build it card said in a line, as the call asks it. */
export function buildPlanAsk(title: string): string {
  return title ? `Build the plan “${title}”` : "Build the plan";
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
  "build_plan",
  "deploy_app",
  "set_apps_page",
  "set_homelab",
  "start_autopilot",
]);

/** Why a proposed card cannot be acted on now, by its id: a newer card of
 * the same kind replaced it, or Mayka is answering a message written after
 * it, which may change it. Build it cards are one per plan, so the cards
 * of two plans that wait both stand. */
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
        (other.plan_id ?? "") === (action.plan_id ?? "") &&
        ONE_AT_A_TIME.has(action.type) &&
        at(other) > at(action),
    );
    if (newer) held.set(action.id, "Replaced by Mayka's newer proposal.");
    else if (answering && at(action) < lastUser)
      held.set(action.id, "Waiting for Mayka's answer to your message…");
  }
  return held;
}

const STATUS_LABEL: Record<AssistantAction["status"], string> = {
  proposed: "Proposed",
  applied: "Done",
  dismissed: "Dismissed",
  failed: "Failed",
  applying: "Applying…",
};

/** What became of a card, on its pill: one its work order no longer needed
 * and one Mayka took back herself read as that, not as done or dismissed. */
export function cardStatusLabel(action: AssistantAction): string {
  if (action.settled) return "No longer needed";
  if (action.withdrawn) return "Withdrawn";
  return STATUS_LABEL[action.status];
}

/** The line under a settled card: what the action answered, or, for a card
 * Mayka took back, that she did and why. */
export function cardResultLine(action: AssistantAction): string {
  const result = (action.result ?? "").trim();
  if (!action.withdrawn) return result;
  return result ? `Mayka withdrew this: ${result}` : "Mayka withdrew this.";
}
