import { describe, expect, it } from "vitest";
import { hearer, onWebVoice, webVoiceAudio } from "./webVoice";

const RATE = 48000;
const BLOCK = 2048;

/** Feeds seconds of sound: a voice (a tone) or the room (a faint hiss). */
function feed(hear: (samples: Float32Array) => void, seconds: number, voice: boolean) {
  for (let done = 0; done < seconds * RATE; done += BLOCK) {
    const block = new Float32Array(BLOCK);
    for (let i = 0; i < BLOCK; i++) {
      block[i] = voice ? 0.3 * Math.sin((done + i) * 0.05) : 0.0004 * Math.sin((done + i) * 0.7);
    }
    hear(block);
  }
}

function listening() {
  const kinds: string[] = [];
  const off = onWebVoice((event) => {
    if (event.kind !== "loud") kinds.push(event.kind);
  });
  return { kinds, off, hear: hearer(RATE) };
}

describe("the computer's hearing", () => {
  it("tells a remark from the room, and hands over its sound", () => {
    const { kinds, off, hear } = listening();
    feed(hear, 1, false);
    expect(kinds).toEqual([]);
    feed(hear, 1, true);
    expect(kinds).toEqual(["hearing"]);
    // So far: the second of voice and the moments before it.
    const soFar = webVoiceAudio(false).length / 2 / 16000;
    expect(soFar).toBeGreaterThan(1);
    expect(soFar).toBeLessThan(1.8);
    feed(hear, 0.7, false);
    expect(kinds).toEqual(["hearing", "lull"]);
    feed(hear, 0.5, true);
    expect(kinds).toEqual(["hearing", "lull", "resumed"]);
    feed(hear, 1.5, false);
    expect(kinds).toEqual(["hearing", "lull", "resumed", "lull", "closed", "heard"]);
    const whole = webVoiceAudio(true).length / 2 / 16000;
    expect(whole).toBeGreaterThan(3);
    expect(whole).toBeLessThan(4.5);
    expect(webVoiceAudio(true).length).toBe(0);
    off();
  });

  it("lets a click pass", () => {
    const { kinds, off, hear } = listening();
    feed(hear, 1, false);
    feed(hear, 0.15, true);
    feed(hear, 2, false);
    expect(kinds).toEqual(["hearing"]);
    expect(webVoiceAudio(true).length).toBe(0);
    off();
  });
});
