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
      const loud = ms - myVoice.at < 300 ? myVoice.level : 0;
      ease += (loud - ease) * (loud > ease ? 0.35 : 0.08);
      const reach = (height / 2 - 3) * (0.08 + 0.92 * ease);
      x.strokeStyle = blue;
      x.lineWidth = 1.5;
      for (let line = 0; line < 3; line++) {
        x.globalAlpha = 0.3 - line * 0.08;
        x.beginPath();
        for (let px = 0; px <= width; px += 4) {
          const along = px / width;
          // Still at both ends, fullest in the middle.
          const shape = Math.sin(along * Math.PI);
          const y =
            height / 2 +
            shape *
              reach *
              (Math.sin(along * (9 + line * 3) - t * (3.2 + line)) * 0.65 +
                Math.sin(along * (17 - line * 2) + t * (2.1 + line * 0.7)) * 0.35);
          if (px) x.lineTo(px, y);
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
