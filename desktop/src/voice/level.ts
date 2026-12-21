/**
 * How loud her voice is right now, 0 to 1, as the phone plays it. Kept
 * outside React: it changes twenty times a second and only the call's
 * picture reads it, as it draws.
 */
export const herVoice = { level: 0, at: 0 };

/** How loud the user's voice is over the room, the same way. */
export const myVoice = { level: 0, at: 0 };

export function heardMyVoice(level: number) {
  myVoice.level = Number.isFinite(level) ? Math.max(0, Math.min(1, level)) : 0;
  myVoice.at = performance.now();
}

export function heardHerVoice(level: number) {
  herVoice.level = Number.isFinite(level) ? Math.max(0, Math.min(1, level)) : 0;
  herVoice.at = performance.now();
}
