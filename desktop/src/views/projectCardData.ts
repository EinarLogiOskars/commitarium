import type {
  AgentAtWork,
  AttentionItem,
  Feature,
  RunningWorkOrder,
  VisionItem,
  VisionPlan,
} from "../api/types";
import { ORDER_STATE_LABEL } from "./chatActivity";
import { queuedOnce } from "./queued";

// What the chat shell's cards show (ADR-038), read from the project's vision,
// its work orders, and the attention snapshot the Inbox uses.

/** An item is done when the project already delivered it or its work order
 * merged; a group is done when every item under it is. */
export function itemDone(item: VisionItem, features: Map<string, Feature>): boolean {
  if (!item.items?.length) {
    return !!item.done || features.get(item.feature_id ?? "")?.state === "completed";
  }
  return item.items.every((child) => itemDone(child, features));
}

export interface PriorityProgress {
  level: number;
  done: number;
  total: number;
}

/** The slices under items: the items with nothing under them, each a
 * work order's worth. An item without sub-items is its own one slice. */
function slices(items: VisionItem[]): VisionItem[] {
  return items.flatMap((item) => (item.items?.length ? slices(item.items) : [item]));
}

/** How far each priority (P0, P1, …) is, by its slices rather than its
 * top-level items, so the count moves with each work order that merges: a
 * feature of five slices is five steps, not one. Empty priorities are left
 * out. */
export function priorityProgress(plan: VisionPlan, features: Feature[]): PriorityProgress[] {
  const byId = new Map(features.map((f) => [f.id, f]));
  return [...plan.priorities]
    .filter((p) => p.items.length > 0)
    .sort((a, b) => a.level - b.level)
    .map((p) => {
      const all = slices(p.items);
      return {
        level: p.level,
        done: all.filter((item) => itemDone(item, byId)).length,
        total: all.length,
      };
    });
}

export type WorkTone = "running" | "waiting" | "you";

export interface WorkRow {
  id: string;
  title: string;
  tone: WorkTone;
  /** What it does now, or what it waits on, in plain words. */
  reason: string;
}

export interface QueueRow {
  id: string;
  title: string;
  /** Its place in the merge queue; 1 merges next. */
  place: number;
}

export interface WorkBoard {
  running: WorkRow[];
  waiting: WorkRow[];
  queue: QueueRow[];
  /** Planned work orders that wait for a free slot to implement. */
  slotWaiting: number;
  /** Work orders not started that wait on nothing the card can name. */
  notStarted: number;
  done: number;
  total: number;
}

// The coordinator's reason for planned work held until a slot frees (the
// safety cap on work orders at once, ADR-036).
const SLOT_HELD = /^Planned; implements when a slot frees/;

const MERGE_QUEUE = /^Waiting to merge: (?:next|(\d+)(?:st|nd|rd|th)) in line/;

/** A run's place in its project's merge queue, from the coordinator's reason
 * ("Waiting to merge: 2nd in line. …"), or null when it isn't in line. */
export function mergeQueuePlace(reason: string): number | null {
  const match = MERGE_QUEUE.exec(reason);
  if (!match) return null;
  return match[1] ? Number(match[1]) : 1;
}

/** The project's work orders as the Work orders card shows them: what runs,
 * what waits and on what, the merge queue in order, and how many are done.
 * Sessions and Commitarium's own background work are left out. */
export function workBoard(
  features: Feature[],
  items: AttentionItem[],
  running: RunningWorkOrder[],
  agents: AgentAtWork[] = [],
): WorkBoard {
  const briefs = briefsBeingWritten(agents);
  const orders = features.filter(
    (f) => f.kind !== "session" && !f.background && f.state !== "cancelled",
  );
  const runs = new Set(running.map((r) => r.feature_id));
  const board: WorkBoard = {
    running: [],
    waiting: [],
    queue: [],
    slotWaiting: 0,
    notStarted: 0,
    done: 0,
    total: orders.length,
  };
  for (const order of orders) {
    if (order.state === "completed") {
      board.done += 1;
      continue;
    }
    const row = { id: order.id, title: order.title };
    if (runs.has(order.id)) {
      board.running.push({ ...row, tone: "running", reason: ORDER_STATE_LABEL[order.state] });
      continue;
    }
    // Its brief is written ahead, while what it builds on is still built.
    if (briefs.has(order.id)) {
      board.running.push({ ...row, tone: "running", reason: "Writing its brief" });
      continue;
    }
    const item = items.find((i) => i.feature_id === order.id);
    if (item) {
      // An older coordinator sends a queued merge as a merge approval.
      const queued = item.kind === "merge_queued" || item.kind === "merge_approval";
      const place = queued ? mergeQueuePlace(item.detail) : null;
      if (place !== null) {
        board.queue.push({ ...row, place });
      } else if (item.kind === "implementation_held") {
        // Planned early; it implements on its own once what it builds on
        // merges or a slot frees. Nothing waits on the user.
        board.waiting.push({ ...row, tone: "waiting", reason: item.detail });
        if (SLOT_HELD.test(item.detail)) board.slotWaiting += 1;
      } else {
        board.waiting.push({
          ...row,
          tone: item.actionable ? "you" : "waiting",
          reason: item.title,
        });
      }
      continue;
    }
    if (order.state === "draft" || order.state === "ready") {
      if (order.queued_after) {
        board.waiting.push({
          ...row,
          tone: "waiting",
          reason: `Starts once ${queuedOnce(order)}`,
        });
      } else {
        board.notStarted += 1;
      }
      continue;
    }
    board.waiting.push({ ...row, tone: "waiting", reason: ORDER_STATE_LABEL[order.state] });
  }
  board.queue.sort((a, b) => a.place - b.place || a.title.localeCompare(b.title));
  return board;
}

/** The work orders whose brief an agent writes now. */
export function briefsBeingWritten(agents: AgentAtWork[]): Set<string> {
  return new Set(
    agents
      .filter((a) => a.working && a.role === "brief_writer" && a.work_order_id)
      .map((a) => a.work_order_id!),
  );
}

/** Where one of a build's work orders stands, for the app's waiting screen:
 * done, worked on now (and how), or queued. */
export function buildItemState(
  order: Feature | undefined,
  agents: AgentAtWork[],
): { tone: "done" | "working" | "queued"; label: string } {
  if (order?.state === "completed") return { tone: "done", label: "Done" };
  const at = order ? agents.filter((a) => a.working && a.work_order_id === order.id) : [];
  if (at.some((a) => a.role === "reviewer")) return { tone: "working", label: "In review" };
  if (at.some((a) => a.role === "lead" || a.role === "session"))
    return { tone: "working", label: order?.state === "planning" ? "Planning" : "Building" };
  if (at.some((a) => a.role === "brief_writer"))
    return { tone: "working", label: "Writing its brief" };
  if (order?.state === "ready_to_merge") return { tone: "working", label: "Merging" };
  if (
    order &&
    (order.state === "planning" || order.state === "implementing" || order.state === "reviewing")
  )
    return { tone: "queued", label: `${ORDER_STATE_LABEL[order.state]}, waiting for an agent` };
  return { tone: "queued", label: "Queued" };
}

/** How many agents the Agents card shows before "All" opens the rest. */
export const AGENTS_SHOWN = 4;

const AGENT_ROLE: Record<AgentAtWork["role"], string> = {
  lead: "Lead",
  reviewer: "Reviewer",
  session: "Work session",
  brief_writer: "Brief writer",
  vision_writer: "Vision writer",
  stack_designer: "Stack designer",
  research: "Research",
  helper: "Helper",
};

/** An agent's job, in plain words. */
export function agentRoleLabel(role: AgentAtWork["role"]): string {
  return AGENT_ROLE[role] ?? role;
}

/** The agent's name as the user knows it: the name they gave it, else its
 * ID with a capital letter. */
export function agentLabel(agent: AgentAtWork): string {
  const name = agent.agent_name?.trim() || agent.agent || agent.provider || "Agent";
  return name.charAt(0).toUpperCase() + name.slice(1);
}

/** What the agent works on: its work order, else what a helper looks into. */
export function agentSubject(agent: AgentAtWork): string {
  if (agent.work_order_title) return agent.work_order_title;
  if (agent.title) return agent.title;
  return agent.role === "vision_writer"
    ? "The project's vision"
    : agent.role === "stack_designer"
      ? "The project's stack"
      : "";
}

/** The agents the card shows (those working first, as the coordinator
 * orders them) and how many more "All" holds. */
export function shownAgents(
  agents: AgentAtWork[],
  limit: number = AGENTS_SHOWN,
): { shown: AgentAtWork[]; more: number } {
  if (agents.length <= limit) return { shown: agents, more: 0 };
  return { shown: agents.slice(0, limit), more: agents.length - limit };
}
