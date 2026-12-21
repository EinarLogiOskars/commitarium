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
