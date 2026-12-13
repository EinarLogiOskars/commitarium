// Whether this app can work with the server it shows (THIN_CLIENT_PLAN.md,
// T3 slice 1). The app names itself on `GET /v1/version` and the host
// decides; this file only reads the answer.

/** This app's API version: raise it with `API_VERSION` in the host's
 * `compat.rs`. */
export const API_VERSION = 4;

export const CLIENT_HEADER = "X-Commitarium-Client";

/** What this app says about itself, for `app` its own version. */
export const clientHeader = (app: string): string => `${app}; api=${API_VERSION}; kind=desktop`;

/** `GET /v1/version`. `client` and `message` answer the header; a host from
 * before T3 sends neither. */
export interface VersionAnswer {
  version: string;
  api_version: number;
  client?: "ok" | "update_app" | "update_server";
  message?: string;
}

/** Which side needs an update, in words for the user. */
export interface CompatProblem {
  update: "app" | "server";
  message: string;
}

const UPDATE_SERVER =
  "Your server is older than this app. Update the server to keep working with it.";
const UPDATE_APP = "Your server is newer than this app. Update the app to keep working with it.";

/** The problem the host's answer names, or null when the two work together. */
export function compatProblem(answer: VersionAnswer): CompatProblem | null {
  const message = answer.message?.trim();
  switch (answer.client) {
    case "update_app":
      return { update: "app", message: message || UPDATE_APP };
    case "update_server":
      return { update: "server", message: message || UPDATE_SERVER };
    case "ok":
      return null;
    default:
      // A host that does not judge clients is older than this one.
      return answer.api_version < API_VERSION ? { update: "server", message: UPDATE_SERVER } : null;
  }
}

/** Fired when a server update starts, so whatever offered it stands down. */
export const SERVER_UPDATED = "commitarium:server-updated";

/** A server update the app started: the version it ran then, and when. */
export interface ServerUpdateStarted {
  version: string | null;
  at: number;
}

/** How long the app waits for an updating server before saying again what
 * it found. */
export const SERVER_UPDATE_WAIT_MS = 5 * 60_000;

/** Whether a server update is over, given the version the server answers
 * with `now`: it runs another version, or it has taken too long. */
export const serverUpdateSettled = (
  started: ServerUpdateStarted,
  version: string,
  now: number,
): boolean =>
  (started.version !== null && version !== started.version) ||
  now - started.at >= SERVER_UPDATE_WAIT_MS;
