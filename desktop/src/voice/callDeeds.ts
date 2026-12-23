import { approveEnvironmentRequest, rejectEnvironmentRequest } from "../api/environments";
import { mergeRun, recoverRun, resumeRun, retryValidationJob } from "../api/runs";
import type { MapWait, WaitHow } from "./callMap";

/** Settles what a work order waits for, as its own page would. */
export async function settleWait(wait: MapWait, how: WaitHow): Promise<void> {
  const key = crypto.randomUUID();
  if (how === "merge" && wait.run) await mergeRun(wait.run, key);
  else if (how === "approve" && wait.environment) await approveEnvironmentRequest(wait.environment);
  else if (how === "decline" && wait.environment)
    await rejectEnvironmentRequest(wait.environment, "Declined from the call.");
  else if (how === "continue" && wait.run) await resumeRun(wait.run, key);
  else if (how === "again" && wait.run) await recoverRun(wait.run, key, { action: "continue" });
  else if (how === "recheck" && wait.validation) await retryValidationJob(wait.validation);
}
