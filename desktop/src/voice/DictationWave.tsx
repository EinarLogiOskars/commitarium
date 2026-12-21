import { useEffect, useRef } from "react";
import { myVoice } from "./level";

/**
 * Behind the composer while a message is being said: a few faint lines
 * that wave with the user's voice and lie nearly flat in silence.
 */
export function DictationWave() {
  const canvas = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const el = canvas.current;
    const x = el?.getContext("2d");
    if (!el || !x) return;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const scale = window.devicePixelRatio || 1;
    const blue = getComputedStyle(el).getPropertyValue("--blue").trim() || "#0070f3";
    let ease = 0;
    let frame = 0;
    const draw = (ms: number) => {
      const width = el.clientWidth;
      const height = el.clientHeight;
      if (el.width !== width * scale || el.height !== height * scale) {
        el.width = width * scale;
        el.height = height * scale;
      }
      x.setTransform(scale, 0, 0, scale, 0, 0);
      x.clearRect(0, 0, width, height);
      const t = still ? 1 : ms / 1000;
      // Read as it draws, so a change of theme shows at once.
      const strength = parseFloat(getComputedStyle(el).getPropertyValue("--wave-strength")) || 1;
      const loud = ms - myVoice.at < 300 ? myVoice.level : 0;
      ease += (loud - ease) * (loud > ease ? 0.35 : 0.08);
      const reach = (height / 2 - 3) * (0.08 + 0.92 * ease);
      // Between the + and the microphone, fading out towards both, so the
      // lines never run into the buttons or the box's edge.
      const from = Math.min(52, width * 0.16);
      const to = width - Math.min(112, width * 0.32);
      const span = Math.max(to - from, 1);
      const fade = x.createLinearGradient(from, 0, to, 0);
      fade.addColorStop(0, "transparent");
      fade.addColorStop(0.25, blue);
      fade.addColorStop(0.75, blue);
      fade.addColorStop(1, "transparent");
      x.strokeStyle = fade;
      x.lineWidth = 1.5;
      for (let line = 0; line < 3; line++) {
        // Faint enough to read the words over, and fainter still in
        // silence, when the lines lie flat behind them.
        x.globalAlpha = Math.min(1, (0.2 - line * 0.055) * (0.3 + 0.7 * ease) * strength);
        x.beginPath();
        for (let px = from; px <= to; px += 4) {
          const along = (px - from) / span;
          // Still at both ends, fullest in the middle.
          const shape = Math.sin(along * Math.PI);
          const y =
            height / 2 +
            shape *
              reach *
              (Math.sin(along * (7 + line * 2.5) - t * (3.2 + line)) * 0.65 +
                Math.sin(along * (13 - line * 2) + t * (2.1 + line * 0.7)) * 0.35);
          if (px > from) x.lineTo(px, y);
          else x.moveTo(px, y);
        }
        x.stroke();
      }
      if (!still) frame = requestAnimationFrame(draw);
    };
    frame = requestAnimationFrame(draw);
    return () => cancelAnimationFrame(frame);
  }, []);

  return <canvas ref={canvas} className="composer-wave" aria-hidden="true" />;
}
