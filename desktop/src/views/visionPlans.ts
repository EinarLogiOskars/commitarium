import type { PlanItem, PlanRecord, Vision, VisionItem, VisionPlan } from "../api/types";

// The project's plans as the app lists them (ADR-043): the ones Mayka wrote
// that are not built yet, and the ones the vision was built from.

/** The topics decisions and open questions are filed under. A line may
 * start with its key and a colon ("look: dark theme"). */
export const TOPICS = [
  { key: "purpose", label: "Purpose" },
  { key: "round", label: "This round" },
  { key: "features", label: "Features" },
  { key: "data", label: "Data" },
  { key: "look", label: "Look & feel" },
  { key: "details", label: "Details" },
  { key: "priorities", label: "Priorities" },
  { key: "stack", label: "Stack" },
] as const;

const OTHER = { key: "other", label: "Other" } as const;

/** The topic a line is filed under, or "other". */
export function topicOf(line: string): string {
  const key = /^([a-z]+)\s*:/i.exec(line)?.[1].toLowerCase();
  return key && TOPICS.some((t) => t.key === key) ? key : OTHER.key;
}

/** A line without its topic prefix. */
export function withoutTopic(line: string): string {
  return topicOf(line) === OTHER.key ? line.trim() : line.slice(line.indexOf(":") + 1).trim();
}

export interface TopicGroup {
  key: string;
  label: string;
  lines: string[];
}

/** Lines grouped by topic, in checklist order with Other last, each line
 * once and without its prefix. */
export function groupByTopic(lines: string[]): TopicGroup[] {
  const groups = new Map<string, string[]>();
  const seen = new Set<string>();
  for (const line of lines) {
    const text = withoutTopic(line);
    const key = topicOf(line);
    if (!text || seen.has(`${key}\n${text}`)) continue;
    seen.add(`${key}\n${text}`);
    const list = groups.get(key) ?? [];
    list.push(text);
    groups.set(key, list);
  }
  return [...TOPICS, OTHER]
    .filter((t) => groups.has(t.key))
    .map((t) => ({ key: t.key, label: t.label, lines: groups.get(t.key)! }));
}

/** A plan the app lists; derived marks one read from a vision written
 * without a plan, which is not stored. */
export type ShownPlan = PlanRecord & { derived?: boolean };

export function isBuilt(plan: PlanRecord): boolean {
  return plan.status === "built";
}

/** The plans that are not built, the newest first: what waits for the
 * user's Build it. plans come oldest first, as the project keeps them. */
export function unbuiltPlans<T extends PlanRecord>(plans: T[]): T[] {
  return plans
    .filter((plan) => !isBuilt(plan))
    .sort((a, b) => b.written_at.localeCompare(a.written_at));
}

/** The project's plans as the Vision page lists them: those not started,
 * newest first, then the built ones, oldest first. A vision with items and
 * no built plan (written without one) shows an "Initial plan" read from its
 * goal and items. */
export function shownPlans(plans: PlanRecord[], vision: Vision | null | undefined): ShownPlan[] {
  const built: ShownPlan[] = plans.filter(isBuilt);
  if (built.length === 0 && vision) {
    const slices = itemIds(vision.plan);
    if (slices.length > 0) {
      built.push({
        id: "initial",
        title: "Initial plan",
        status: "built",
        stale: false,
        goal: vision.plan.statement,
        decisions: [],
        open_questions: [],
        items: [],
        uses: [],
        slices,
        written_at: vision.updated_at,
        updated_at: vision.updated_at,
        derived: true,
      });
    }
  }
  return [...unbuiltPlans(plans), ...built];
}

/** The plan a tab shows: the one with id, or undefined for the overview
 * (and for an id the project no longer has). */
export function selectPlan(plans: ShownPlan[], id: string | null): ShownPlan | undefined {
  return id === null ? undefined : plans.find((p) => p.id === id);
}

/** The decisions the vision was built from: those of its built plans, in
 * order, each once. */
export function builtDecisions(plans: PlanRecord[]): string[] {
  const decisions: string[] = [];
  for (const plan of plans) {
    if (!isBuilt(plan)) continue;
    for (const d of plan.decisions) if (!decisions.includes(d)) decisions.push(d);
  }
  return decisions;
}

/** A slice of a plan as it was written, numbered as its document numbers
 * them: 1, 2, and 2.1 for a slice of a feature of several commits. */
export interface WrittenSlice {
  label: string;
  title: string;
  description: string;
  /** Not needed first: the plan says it can wait. */
  later: boolean;
  /** A slice of the item before it, not an item of its own. */
  sub: boolean;
}

/** A plan's slices in the order it wrote them. */
export function writtenSlices(items: PlanItem[]): WrittenSlice[] {
  return items.flatMap((item, index) => {
    const later = item.priority > 0;
    const label = String(index + 1);
    return [
      { label, title: item.title, description: item.description, later, sub: false },
      ...(item.items ?? []).map((sub, at) => ({
        label: `${label}.${at + 1}`,
        title: sub.title,
        description: sub.description,
        later,
        sub: true,
      })),
    ];
  });
}

/** What the user's "Check it first" asks Mayka of a plan written before
 * later work merged. */
export function checkPlanMessage(title: string): string {
  return `Check the plan “${title}” against the code as it is now, revise it where it no longer fits, and tell me what changed before we build it.`;
}

/** A slice of a plan as listed: its label (P0.2.1), its item, and its
 * priority. */
export interface SliceRow {
  label: string;
  item: VisionItem;
  level: number;
}

/** The plan's slices in build-plan order, with their labels; ones the
 * vision no longer has are left out. */
export function sliceRows(plan: VisionPlan, slices: string[]): SliceRow[] {
  const wanted = new Set(slices);
  const rows: SliceRow[] = [];
  const walk = (items: VisionItem[], prefix: string, level: number) =>
    items.forEach((item, index) => {
      const label = `${prefix}.${index + 1}`;
      if (wanted.has(item.id)) rows.push({ label, item, level });
      walk(item.items ?? [], label, level);
    });
  [...plan.priorities]
    .sort((a, b) => a.level - b.level)
    .forEach((p) => walk(p.items, `P${p.level}`, p.level));
  return rows;
}

function itemIds(plan: VisionPlan): string[] {
  const ids: string[] = [];
  const go = (items: VisionItem[]) =>
    items.forEach((item) => {
      ids.push(item.id);
      go(item.items ?? []);
    });
  plan.priorities.forEach((p) => go(p.items));
  return ids;
}
