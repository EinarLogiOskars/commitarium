import { COORDINATOR_BASE, coordinatorAuth } from "./client";

/**
 * A sentence in the server's own voice, as audio, or null when the server
 * has no voice (the call then speaks with the phone's).
 */
export async function serverSpeech(text: string): Promise<Uint8Array | null> {
  try {
    const response = await fetch(`${COORDINATOR_BASE}/api/v1/voice/speech`, {
      method: "POST",
      headers: { ...(await coordinatorAuth()), "Content-Type": "application/json" },
      body: JSON.stringify({ text }),
    });
    if (!response.ok) return null;
    return new Uint8Array(await response.arrayBuffer());
  } catch {
    return null;
  }
}
