import type { Feature } from "../api/types";

// What a queued work order waits for (ONE_MAYKA_PLAN.md, W6): work in its
// own project, or in another of the workspace's, to merge or be deployed.

/** The work a queued work order waits for: “Login API”, or “Login API” in
 * API when it is in another of the workspace's projects. */
export function queuedWork(feature: Feature): string {
  const work = `“${feature.queued_after ?? ""}”`;
  return feature.queued_project ? `${work} in ${feature.queued_project}` : work;
}

/** When a queued work order starts: once its work has merged, or is
 * deployed. */
export function queuedOnce(feature: Feature): string {
  return `${queuedWork(feature)} ${feature.queued_until === "deployed" ? "is deployed" : "has merged"}`;
}
