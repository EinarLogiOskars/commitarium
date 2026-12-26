// Coordinator HTTP client. Runs in the frontend and reaches the local
// coordinator through Tauri's HTTP plugin, which is capability-scoped to the
// coordinator's loopback origin (see src-tauri/capabilities/default.json) —
// so this is the only network destination the UI can reach, and CORS does not
// apply.

import { fetch } from "@tauri-apps/plugin-http";
import { connectedServer, TAILSCALE_HINT, throughTailscale } from "../connection";

// The coordinator listens here under Compose. Loopback only, by design. In
// remote mode this is the app's bridge, also on loopback (ADR-040). Both want
// the token below (COORDINATOR_ACCESS_PLAN.md).
export let COORDINATOR_BASE = "http://127.0.0.1:47080";
let coordinatorToken: string | null = null;

/** Points every coordinator call at the bridge to a paired server. */
export function connectBridge(url: string, token: string) {
  COORDINATOR_BASE = url;
  coordinatorToken = token;
}

// On this computer the token is asked for until the stack has made one.
let tokenSource: (() => Promise<string | null>) | null = null;

/** Where this computer's coordinator token comes from. */
export function askCoordinatorToken(source: () => Promise<string | null>) {
  tokenSource = source;
}

/** Added to each coordinator call. */
export async function coordinatorAuth(): Promise<Record<string, string>> {
  if (!coordinatorToken && tokenSource) {
    coordinatorToken = await tokenSource().catch(() => null);
  }
  return coordinatorToken ? { Authorization: `Bearer ${coordinatorToken}` } : {};
}

/** The coordinator's error envelope: {"error":{"code","message"}}. */
export interface ApiErrorBody {
  error: { code: string; message: string };
}

/** A structured coordinator error, carrying its machine-readable code. */
export class ApiError extends Error {
  code: string;
  status: number;
  constructor(code: string, message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
  }
}

/** Thrown when the coordinator cannot be reached at all (stack down, etc.). */
export class NetworkError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "NetworkError";
  }
}

interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  /** Sent as the Idempotency-Key header when the endpoint requires it. */
  idempotencyKey?: string;
  /** A read that wants its answer soon, such as the health check that polls
   * anyway: it tries again briefly and shows no Reconnecting note. */
  quick?: boolean;
}

// Back from the background, a phone's bridge listens again a moment after
// the page wakes, and its link to the server takes a few seconds more: a
// read tries again for about ten seconds before it fails, and the app shows
// it is reconnecting meanwhile (ReconnectingNotice).
// With no server there is nothing to reconnect to, and a read fails at once.
const READ_RETRIES_MS = [250, 600, 1200, 2000, 3000, 3500];
const QUICK_RETRIES_MS = [250, 600, 1200];

let reconnecting = 0;
const reconnectListeners = new Set<() => void>();
const setReconnecting = (change: number) => {
  reconnecting += change;
  reconnectListeners.forEach((listener) => listener());
};
/** Whether a read is waiting for the server to answer again. */
export const isReconnecting = () => reconnecting > 0;
export function onReconnecting(listener: () => void): () => void {
  reconnectListeners.add(listener);
  return () => reconnectListeners.delete(listener);
}

/** A read, tried again while the server does not answer: the fetch fails,
 * or, through a bridge to a server, it answers an empty 502. Gives the last
 * answer, or throws the last failure, once the retries are spent. */
export async function readAgain(send: () => Promise<Response>, quick = false): Promise<Response> {
  if (!connectedServer()) return send();
  const retries = quick ? QUICK_RETRIES_MS : READ_RETRIES_MS;
  let waiting = false;
  try {
    for (let attempt = 0; ; attempt++) {
      const wait = retries[attempt];
      try {
        const response = await send();
        const unanswered =
          response.status === 502 && connectedServer() && !(await response.clone().text());
        if (!unanswered || wait === undefined) return response;
      } catch (e) {
        if (wait === undefined) throw e;
      }
      if (!waiting && !quick) {
        waiting = true;
        setReconnecting(1);
      }
      await new Promise((resolve) => setTimeout(resolve, wait));
    }
  } finally {
    if (waiting) setReconnecting(-1);
  }
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = await coordinatorAuth();
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (options.idempotencyKey) headers["Idempotency-Key"] = options.idempotencyKey;

  const method = options.method ?? "GET";
  const send = () =>
    fetch(`${COORDINATOR_BASE}${path}`, {
      method,
      headers,
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    });
  let response: Response;
  try {
    response = method === "GET" ? await readAgain(send, options.quick) : await send();
  } catch (e) {
    throw new NetworkError(`cannot reach coordinator: ${String(e)}`);
  }
  const text = await response.text();

  const parsed = text ? safeJson(text) : undefined;

  if (!response.ok) {
    // A token made since it was read, or none yet: ask again next time.
    if (response.status === 401 && tokenSource) coordinatorToken = null;
    const body = parsed as ApiErrorBody | undefined;
    if (body?.error) throw new ApiError(body.error.code, body.error.message, response.status);
    // A server that does not answer reaches here as an empty 502 from the
    // bridge: said in words.
    if (response.status === 502 && connectedServer()) {
      const hint = throughTailscale() ? ` ${TAILSCALE_HINT}` : "";
      throw new ApiError(
        "unknown_error",
        `Commitarium can't reach the server right now.${hint}`,
        response.status,
      );
    }
    throw new ApiError("unknown_error", `HTTP ${response.status}`, response.status);
  }

  return parsed as T;
}

function safeJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}
