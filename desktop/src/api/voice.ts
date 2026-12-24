// The app's own fetch: the page's cannot reach the coordinator (see client.ts).
import { fetch } from "@tauri-apps/plugin-http";
import { COORDINATOR_BASE, coordinatorAuth } from "./client";

/** How long the server's voice may take over one sentence. */
const PATIENCE_MS = 12000;

/**
 * A sentence in the server's own voice, as audio. "none" when the server has
 * no voice at all (the call then speaks with the phone's), "failed" when it
 * has one that could not say this sentence in time.
 */
export async function serverSpeech(text: string): Promise<Uint8Array | "none" | "failed"> {
  const patience = new AbortController();
  const timer = setTimeout(() => patience.abort(), PATIENCE_MS);
  try {
    const response = await fetch(`${COORDINATOR_BASE}/api/v1/voice/speech`, {
      method: "POST",
      headers: { ...(await coordinatorAuth()), "Content-Type": "application/json" },
      body: JSON.stringify({ text }),
      signal: patience.signal,
    });
    // 503 is a server with no voice; 404 one from before it could have one.
    if (response.status === 503 || response.status === 404) return "none";
    if (!response.ok) return "failed";
    return new Uint8Array(await response.arrayBuffer());
  } catch {
    return "failed";
  } finally {
    clearTimeout(timer);
  }
}

/**
 * What the user said, made out by the server's own recognition from the
 * sound of it. "none" when the server has none (the call then goes by the
 * phone's), "failed" when it could not make this remark out in time.
 */
export async function serverText(
  sound: Uint8Array,
  patienceMs: number,
  /** A look at a remark still being said: it gives way to a finished one. */
  live = false,
): Promise<{ text: string } | "none" | "failed"> {
  const patience = new AbortController();
  const timer = setTimeout(() => patience.abort(), patienceMs);
  try {
    const response = await fetch(`${COORDINATOR_BASE}/api/v1/voice/text${live ? "?live=1" : ""}`, {
      method: "POST",
      headers: { ...(await coordinatorAuth()), "Content-Type": "application/octet-stream" },
      // The whole of its buffer: the sound is never a part of a larger one.
      body: sound.buffer as ArrayBuffer,
      signal: patience.signal,
    });
    if (response.status === 503 || response.status === 404) return "none";
    if (!response.ok) return "failed";
    const heard = (await response.json()) as { text?: string };
    return { text: (heard.text ?? "").trim() };
  } catch {
    return "failed";
  } finally {
    clearTimeout(timer);
  }
}

/** A recognition model's state on the server. */
export type HearingState = "ready" | "downloading" | "failed" | "absent";

export interface Hearing {
  /** The model that comes with the server. */
  built_in: string;
  models: Record<string, HearingState>;
  /** The voice service works on the server's graphics card. */
  card?: boolean;
  /** Each experimental voice's state; "unavailable" where no card runs it. */
  voice?: Record<string, HearingState | "unavailable">;
  /** The card's memory in MiB: in use and in all, and about how much of it
   * her hearing and her voice hold. */
  memory?: { used: number; total: number; hearing: number; voice: number };
  /** Downloads under way, by model or voice name, in MiB; `total` is absent
   * where it is not known. */
  progress?: Record<string, { done: number; total?: number }>;
}

/**
 * How far the server's host is with downloading the voice service, in MiB;
 * null when no download is under way. `total` is absent where not known.
 */
export async function serverVoiceDownload(): Promise<{ done: number; total?: number } | null> {
  try {
    const response = await fetch(`${COORDINATOR_BASE}/api/v1/voice/download`, {
      headers: await coordinatorAuth(),
    });
    const body = response.ok ? ((await response.json()) as { done?: number; total?: number }) : {};
    return typeof body.done === "number" ? { done: body.done, total: body.total } : null;
  } catch {
    return null;
  }
}

/**
 * Which recognition models the server has. With `fetchChosen` the server
 * first starts downloading the one chosen in Settings. Null where the server
 * has no voice service.
 */
export async function serverHearing(fetchChosen = false): Promise<Hearing | null> {
  try {
    const response = await fetch(`${COORDINATOR_BASE}/api/v1/voice/hearing`, {
      method: fetchChosen ? "POST" : "GET",
      headers: await coordinatorAuth(),
    });
    return response.ok ? ((await response.json()) as Hearing) : null;
  } catch {
    return null;
  }
}
