import { request } from "./client";
import type {
  DesignBrief,
  Feature,
  KeptPlans,
  PlanRecord,
  ProjectToolchain,
  Vision,
  VisionMode,
  VisionPlan,
  VisionSession,
} from "./types";

const visionPath = (id: string) => `/api/v1/projects/${encodeURIComponent(id)}/vision`;

/** The project's design brief; markdown is empty when it has none. */
export const getDesignBrief = (id: string): Promise<DesignBrief> =>
  request(`/api/v1/projects/${encodeURIComponent(id)}/design`);

/** The project's vision; 404 vision_not_found until one is written. */
export const getVision = (id: string): Promise<Vision> => request(visionPath(id));

/** Replace the vision with the user's edit; 409 vision_conflict if it changed. */
export const saveVision = (
  id: string,
  plan: VisionPlan,
  expectedRevision: number,
): Promise<Vision> =>
  request(visionPath(id), { method: "PUT", body: { plan, expected_revision: expectedRevision } });

/** Ask the assistant to write the vision, at once or after asking questions. */
export const startVisionAssistant = (
  id: string,
  mode: VisionMode,
  message: string,
  idempotencyKey: string,
): Promise<VisionSession> =>
  request(`${visionPath(id)}/assistant`, {
    method: "POST",
    body: { mode, message },
    idempotencyKey,
  });

/** The project's conversation still running or waiting for the user; 404
 * vision_not_found when there is none. */
export const getOpenVisionSession = (id: string): Promise<VisionSession> =>
  request(`${visionPath(id)}/assistant`);

export const getVisionSession = (id: string, sessionId: string): Promise<VisionSession> =>
  request(`${visionPath(id)}/assistant/${encodeURIComponent(sessionId)}`);

export const replyToVisionAssistant = (
  id: string,
  sessionId: string,
  message: string,
  idempotencyKey: string,
): Promise<VisionSession> =>
  request(`${visionPath(id)}/assistant/${encodeURIComponent(sessionId)}/messages`, {
    method: "POST",
    body: { message },
    idempotencyKey,
  });

/** Create (or return) the draft work order delivering an item without sub-items. */
export const startVisionWorkOrder = (
  id: string,
  itemId: string,
): Promise<{ work_order: Feature; vision: Vision }> =>
  request(`${visionPath(id)}/items/${encodeURIComponent(itemId)}/work-order`, { method: "POST" });

/** Set a new project up: save the stack from runtime presets and start the
 * visible work order that scaffolds the app and its preview. A running setup
 * is answered again. 409 project_has_code once the repository has code. */
export const setUpProject = (
  id: string,
  presets: string[],
  frameworks: string,
): Promise<{ work_order: Feature; toolchain: ProjectToolchain }> =>
  request(`/api/v1/projects/${encodeURIComponent(id)}/setup`, {
    method: "POST",
    body: { presets, frameworks },
  });

const list = <T>(value: T[] | null | undefined): T[] => value ?? [];

/** A plan as the coordinator answers it, its lists never null (a plan kept
 * from before plans had slices of their own has none). */
const kept = (plan: PlanRecord): PlanRecord => ({
  ...plan,
  status: plan.status === "not_started" ? "not_started" : "built",
  stale: !!plan.stale,
  decisions: list(plan.decisions),
  open_questions: list(plan.open_questions),
  items: list(plan.items),
  uses: list(plan.uses),
  slices: list(plan.slices),
});

/** The plans and research the project keeps, also before it has a vision. */
export const listPlans = (id: string): Promise<KeptPlans> =>
  request<KeptPlans>(`${visionPath(id)}/plans`).then((answer) => ({
    plans: list(answer.plans).map(kept),
    research: list(answer.research).map((note) => ({ ...note, sources: list(note.sources) })),
  }));

/** Build it: the plan's slices become vision items. With autopilot, Mayka
 * sets the project up and builds them; otherwise the user does. */
export const buildPlan = (id: string, planId: string, autopilot: boolean): Promise<Vision> =>
  request(`${visionPath(id)}/plans/${encodeURIComponent(planId)}/build`, {
    method: "POST",
    body: { autopilot },
  });

/** Delete a plan that is not built. Only the plan goes: the research and
 * files it used are the project's. */
export const deletePlan = (id: string, planId: string): Promise<void> =>
  request(`${visionPath(id)}/plans/${encodeURIComponent(planId)}`, { method: "DELETE" });

/** Begin a new project: goal becomes its vision's statement, and Mayka is
 * woken in its chat to plan it with the user toward its first plan. */
export const beginVision = (id: string, goal: string): Promise<Vision> =>
  request(`${visionPath(id)}/begin`, { method: "POST", body: { goal } });

/** Add a top-level item to a priority of the vision, optionally linking a
 * work order done outside the plan. */
export const addVisionItem = (
  id: string,
  item: { priority: number; title: string; description: string; work_order_id?: string },
): Promise<{ vision: Vision; item_id: string }> =>
  request(`${visionPath(id)}/items`, { method: "POST", body: item });
