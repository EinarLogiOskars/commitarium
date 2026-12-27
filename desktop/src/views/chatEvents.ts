// Window events the chat and the project's cards reload on. ChatView
// re-exports them, where most views import them from.

/** Fired when an approved assistant action changed the project's work. */
export const WORK_CHANGED = "commitarium:work-changed";
/** Asks the assistant to reload its conversation, as after autopilot starts or stops. */
export const ASSISTANT_CHANGED = "commitarium:assistant-changed";
/** Asks the open project to show one of its plans over the page; a
 * CustomEvent whose detail is the plan's ID. */
export const OPEN_PLAN = "commitarium:open-plan";

/** Opens a plan of the project on screen. */
export function openPlan(planId: string) {
  window.dispatchEvent(new CustomEvent(OPEN_PLAN, { detail: planId }));
}
