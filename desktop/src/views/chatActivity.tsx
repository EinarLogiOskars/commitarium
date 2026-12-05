import type { AssistantAction, ChatSummary, Conversation } from "../api/assistant";
import type { AttentionItem, Feature, FeatureState, RunningWorkOrder } from "../api/types";

// What is going on in a project or a chat, for the chat shell's dots
// (ADR-038): its work runs, something waits for the user, or neither. It is
// read from the attention snapshot the Inbox shows.

export type Activity = "running" | "waiting" | "idle";

/** Work orders by ID: those with a run in flight, and those that wait on
 * the user. */
export interface WorkSignals {
  running: Set<string>;
  waiting: Set<string>;
}

/** The projects a workspace's chat follows live work orders in: those its
 * applied work order cards name, once each. */
export function liveOrderProjects(actions: AssistantAction[]): string[] {
  return [
    ...new Set(
      actions.filter((a) => isLiveOrder(a) && !!a.project_id).map((a) => a.project_id as string),
    ),
  ];
}

/** A workspace chat's live work orders, each looked up among the work
 * orders of the project its card names, so one project's list never
 * answers for another's. */
export function workspaceOrders(
  actions: AssistantAction[],
  byProject: Map<string, Feature[]>,
): Map<string, Feature> {
  const orders = new Map<string, Feature>();
  for (const action of actions) {
    if (!isLiveOrder(action) || !action.project_id) continue;
    const found = byProject.get(action.project_id)?.find((f) => f.id === action.work_order_id);
    if (found) orders.set(action.work_order_id, found);
  }
  return orders;
}

/** What a chat started and asks, as read from its conversation. */
export interface ChatWork {
  /** The work orders its cards created or started that it still follows. */
  orders: string[];
  /** Every work order its applied cards acted on (created, started, set the
   * preview up, recovered…), first acted on first. */
  started: string[];
  /** A card waits for the user's approval. */
  proposed: boolean;
}

export const ORDER_STATE_LABEL: Record<FeatureState, string> = {
  draft: "Draft",
  ready: "Ready",
  planning: "Planning",
  implementing: "In progress",
  reviewing: "In review",
  ready_to_merge: "Ready to merge",
  completed: "Done",
  cancelled: "Cancelled",
};

export function workSignals(items: AttentionItem[], running: RunningWorkOrder[]): WorkSignals {
  return {
    running: new Set(running.map((r) => r.feature_id)),
    waiting: new Set(items.filter((i) => i.actionable && i.feature_id).map((i) => i.feature_id)),
  };
}

/** A card for a work order the assistant created or started, which the chat
 * shows live. */
export function isLiveOrder(action: AssistantAction): boolean {
  return (
    (action.type === "create_work_order" || action.type === "start_work_order") &&
    action.status === "applied" &&
    !action.settled &&
    !!action.work_order_id
  );
}

export function chatWork(conversation: Conversation): ChatWork {
  return {
    orders: conversation.actions.filter(isLiveOrder).map((a) => a.work_order_id),
    started: [
      ...new Set(
        conversation.actions
          .filter((a) => a.status === "applied" && !!a.work_order_id)
          .map((a) => a.work_order_id as string),
      ),
    ],
    proposed: conversation.actions.some((a) => a.status === "proposed"),
  };
}

/** A project's dot, from its work and its chats' dots. Waiting for the user
 * wins over running: it is what needs them. */
export function projectActivity(
  projectId: string,
  items: AttentionItem[],
  running: RunningWorkOrder[],
  chats: Activity[] = [],
): Activity {
  if (chats.includes("waiting") || items.some((i) => i.actionable && i.project_id === projectId)) {
    return "waiting";
  }
  if (chats.includes("running") || running.some((r) => r.project_id === projectId)) {
    return "running";
  }
  return "idle";
}

export function chatActivity(
  chat: ChatSummary,
  work: ChatWork | undefined,
  signals: WorkSignals,
): Activity {
  if (work?.proposed || work?.orders.some((id) => signals.waiting.has(id))) return "waiting";
  if (chat.status === "running" || work?.orders.some((id) => signals.running.has(id))) {
    return "running";
  }
  return "idle";
}

export function ActivityDot({ activity }: { activity: Activity }) {
  return (
    <span
      className={`activity-dot activity-dot--${activity}`}
      aria-label={
        activity === "running" ? "Working" : activity === "waiting" ? "Waits for you" : undefined
      }
      aria-hidden={activity === "idle" || undefined}
    />
  );
}

/** A work order's dot under its chat: done, cancelled, or what is going on. */
export type OrderDot = Activity | "done" | "cancelled";

export function orderDot(feature: Feature, signals: WorkSignals): OrderDot {
  if (feature.state === "completed") return "done";
  if (feature.state === "cancelled") return "cancelled";
  if (signals.waiting.has(feature.id)) return "waiting";
  if (signals.running.has(feature.id)) return "running";
  return "idle";
}

// The order of a chat's work orders in the sidebar: what is working on top.
const ORDER_RANK: Record<OrderDot, number> = {
  running: 0,
  waiting: 1,
  idle: 2,
  done: 3,
  cancelled: 3,
};

/** The work orders listed under a chat in the sidebar: every one still going,
 * working ones first, then the latest finished ones up to `limit` in all;
 * `more` is how many are left out. Otherwise in the order it started them. */
export function chatOrders(
  started: string[],
  features: Feature[],
  signals: WorkSignals,
  limit = 4,
): { orders: { feature: Feature; dot: OrderDot }[]; more: number } {
  const byId = new Map(features.map((f) => [f.id, f]));
  const all = started.flatMap((id) => {
    const feature = byId.get(id);
    return feature ? [{ feature, dot: orderDot(feature, signals) }] : [];
  });
  const finished = (o: { dot: OrderDot }) => o.dot === "done" || o.dot === "cancelled";
  const room = Math.max(0, limit - all.filter((o) => !finished(o)).length);
  const shownDone = new Set(
    (room ? all.filter(finished).slice(-room) : []).map((o) => o.feature.id),
  );
  const orders = all
    .filter((o) => !finished(o) || shownDone.has(o.feature.id))
    .sort((a, b) => ORDER_RANK[a.dot] - ORDER_RANK[b.dot]);
  return { orders, more: all.length - orders.length };
}

export function OrderDotView({ dot }: { dot: OrderDot }) {
  return (
    <span
      className={`activity-dot activity-dot--${dot}`}
      aria-label={
        dot === "running"
          ? "Working"
          : dot === "waiting"
            ? "Waits for you"
            : dot === "done"
              ? "Done"
              : dot === "cancelled"
                ? "Cancelled"
                : "Not started"
      }
    />
  );
}
