import type { AssistantAction } from "../api/assistant";

/** Whether an action shows as a quiet line rather than a card: one Mayka
 * took (take) or Commitarium took over to apply (auto_tried), as the backend
 * marks it, from the moment she proposes it (ADR-041). What a hard limit
 * left for the user (left_for_user) stays a card, with its reason, and so
 * does what she asked for, before and after the user approves it. */
export function appliesItself(action: AssistantAction): boolean {
  if (action.start_failed || action.status === "dismissed" || action.left_for_user) return false;
  const taken = !!action.take || !!action.auto_tried;
  if (action.status === "proposed") return taken && (action.premium ?? []).length === 0;
  return taken;
}
