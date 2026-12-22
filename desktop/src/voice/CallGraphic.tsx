import { useEffect, useRef } from "react";
import type { CallState } from "./useCall";
import { herVoice, myVoice } from "./level";

// The call's picture: the logo's hexagon as the centre cell of a honeycomb.
// In the centre a sphere of dots turns, growing and shrinking with how loud
// her voice is and drawing in towards the user's; around it a cell lights for each thing she has
// running, and amber for what waits for the user. The centre cell answers
// the user's voice too: it draws in a little, and the lines that wave behind
// a message being said wave along its sides.

/** Points spread evenly over a sphere. */
const SPHERE = Array.from({ length: 140 }, (_, i) => {
  const y = 1 - (2 * (i + 0.5)) / 140;
  const ring = Math.sqrt(1 - y * y);
  const a = i * Math.PI * (3 - Math.sqrt(5));
  return [Math.cos(a) * ring, y, Math.sin(a) * ring] as const;
});

/** A voice's rise and fall, made up: for the phone's own voice, whose
 * loudness the phone does not tell. */
function voice(t: number): number {
  const syllable = Math.max(0, Math.sin(t * 7.3) * 0.5 + Math.sin(t * 3.1) * 0.5);
  return Math.min(1, syllable * (Math.sin(t * 0.9) > -0.35 ? 1.2 : 0));
}

function hexagon(x: CanvasRenderingContext2D, cx: number, cy: number, r: number) {
  x.beginPath();
  for (let i = 0; i < 6; i++) {
    const a = Math.PI / 6 + (i * Math.PI) / 3;
    const px = cx + Math.cos(a) * r;
    const py = cy + Math.sin(a) * r;
    if (i) x.lineTo(px, py);
    else x.moveTo(px, py);
  }
  x.closePath();
}

/** The hexagon with each side pushed off its straight line, by how far
 * `bend` says for that side and how far along it. */
function wavy(
  x: CanvasRenderingContext2D,
  cx: number,
  cy: number,
  r: number,
  bend: (side: number, along: number) => number,
) {
  const steps = 24;
  x.beginPath();
  for (let i = 0; i < 6; i++) {
    const a = Math.PI / 6 + (i * Math.PI) / 3;
    const b = a + Math.PI / 3;
    const ax = cx + Math.cos(a) * r;
    const ay = cy + Math.sin(a) * r;
    const bx = cx + Math.cos(b) * r;
    const by = cy + Math.sin(b) * r;
    // Straight out from the middle of the side.
    const nx = Math.cos(a + Math.PI / 6);
    const ny = Math.sin(a + Math.PI / 6);
    for (let k = 0; k < steps; k++) {
      const along = k / steps;
      const off = bend(i, along);
      const px = ax + (bx - ax) * along + nx * off;
      const py = ay + (by - ay) * along + ny * off;
      if (i || k) x.lineTo(px, py);
      else x.moveTo(px, py);
    }
  }
  x.closePath();
}

export function CallGraphic({
  className = "call-graphic",
  state,
  heard,
  running,
  waiting,
}: {
  className?: string;
  state: CallState;
  /** What the user is saying: each new word draws the sphere in. */
  heard: string;
  /** How many things she has running, and how many wait for the user. */
  running: number;
  waiting: number;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const now = useRef({ state, running, waiting, word: 0 });
  now.current.state = state;
  now.current.running = running;
  now.current.waiting = waiting;
  useEffect(() => {
    now.current.word = performance.now();
  }, [heard]);

  useEffect(() => {
    const el = canvas.current;
    const x = el?.getContext("2d");
    if (!el || !x) return;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    // Drawn at the size it shows at, on this screen: a window made larger,
    // or moved to a sharper screen, is drawn anew and never stretched.
    let size = 0;
    let scale = 0;
    // Setting a canvas's size wipes it, so only a real change does; whether
    // it did tells the caller to draw again.
    const fit = () => {
      const wide = el.clientWidth;
      const sharp = window.devicePixelRatio || 1;
      if (wide === size && sharp === scale) return false;
      size = wide;
      scale = sharp;
      el.width = Math.round(size * scale);
      el.height = Math.round(size * scale);
      x.setTransform(scale, 0, 0, scale, 0, 0);
      return true;
    };
    fit();
    const colour = (name: string) =>
      getComputedStyle(el).getPropertyValue(name).trim() || "#0070f3";
    let ease = 0;
    let mine = 0;
    // How far her cell has opened for her turn to speak.
    let hers = 0;
    let spin = 0;
    // How lit each cell is, and how amber: eased, so a settled decision's
    // cell fades back rather than jumping.
    const lit = [0, 0, 0, 0, 0, 0];
    const amberness = [0, 0, 0, 0, 0, 0];
    let frame = 0;
    const draw = (ms: number) => {
      paint(ms);
      if (!still) frame = requestAnimationFrame(draw);
    };
    const paint = (ms: number) => {
      const t = still ? 2 : ms / 1000;
      const { state, running, waiting, word } = now.current;
      fit();
      // Lines as thick as the picture is large; never thinner than in the bar.
      const thick = Math.max(1, size / 340);
      const blue = colour("--blue");
      const amber = colour("--warn");
      const line = colour("--muted");
      const speaking = state === "speaking";
      const cx = size / 2;
      const cy = size / 2;
      // Small enough that the outer cells' lines stay whole inside the edge.
      const R = size * 0.175;
      // As her cell opens the six move out with it, so the gap between
      // their edges and its own stays as it was.
      const apart = R * Math.sqrt(3) * 1.06 + R * 0.92 * hers * 0.06 * (Math.sqrt(3) / 2);
      x.clearRect(0, 0, size, size);
      // The cells around: what waits for the user first, then what runs.
      for (let i = 0; i < 6; i++) {
        const a = (i * Math.PI) / 3;
        const px = cx + Math.cos(a) * apart;
        const py = cy + Math.sin(a) * apart;
        const waits = i < waiting;
        const runs = !waits && i < waiting + running;
        const pace = still ? 1 : 0.06;
        lit[i] += ((waits || runs ? 1 : 0) - lit[i]) * pace;
        amberness[i] += ((waits ? 1 : 0) - amberness[i]) * pace;
        const beat = 0.5 + 0.5 * Math.sin(t * 3 + i);
        hexagon(x, px, py, R * 0.92);
        x.globalAlpha = 0.18 * (1 - lit[i]);
        x.strokeStyle = line;
        x.lineWidth = thick;
        x.stroke();
        // Blue under amber: as the amber fades, the blue of running work
        // (or nothing) is what is left.
        for (const [shade, much] of [
          [blue, lit[i] * (1 - amberness[i])],
          [amber, amberness[i]],
        ] as const) {
          if (much < 0.01) continue;
          x.globalAlpha = much;
          x.strokeStyle = shade;
          x.lineWidth = 2 * thick;
          x.stroke();
          x.globalAlpha = much * (shade === amber ? 0.25 + 0.35 * beat : 0.1 + 0.2 * beat);
          x.fillStyle = shade;
          x.fill();
        }
      }
      x.globalAlpha = 1;
      // The centre cell and its sphere.
      // Her recorded voice tells how loud it is; pushed up a little, since
      // speech sits low on the scale.
      const told = ms - herVoice.at < 250;
      const level = speaking
        ? told
          ? Math.min(1, herVoice.level * 1.4)
          : voice(t)
        : state === "listening"
          ? Math.max(0, 1 - (ms - word) / 500)
          : 0;
      ease += (level - ease) * (told ? 0.45 : 0.2);
      const thinking = state === "thinking" || state === "starting";
      // A steady turn while she speaks: her voice shows in its size alone.
      spin += still ? 0 : thinking ? 0.035 : 0.008;
      x.strokeStyle = blue;
      x.lineWidth = 2.5 * thick;
      if (thinking) {
        x.setLineDash([8 * thick, 6 * thick]);
        x.lineDashOffset = -t * 22 * thick;
      }
      // The user's voice, as the microphone tells it: quick to rise, slow
      // to settle, as behind a message being said. Gone at once when the
      // word passes to her, so it never waves over her thinking or speaking.
      const mineNow = state === "listening";
      const loud = mineNow && ms - myVoice.at < 300 ? myVoice.level : 0;
      mine += (loud - mine) * (still ? 1 : loud > mine || !mineNow ? 0.35 : 0.08);
      // Her cell opens a little for as long as she speaks, and closes after:
      // smoothly, whatever her voice does.
      hers += ((speaking ? 1 : 0) - hers) * (still ? 1 : 0.05);
      const cell = R * 0.92 * (1 - mine * 0.07) * (1 + hers * 0.06);
      hexagon(x, cx, cy, cell);
      x.stroke();
      x.setLineDash([]);
      if (mine > 0.02 && !still) {
        const reach = cell * 0.11 * mine;
        x.lineWidth = 1.5 * thick;
        for (let wave = 0; wave < 3; wave++) {
          x.globalAlpha = (0.55 - wave * 0.13) * (0.25 + 0.75 * mine);
          wavy(
            x,
            cx,
            cy,
            cell,
            (side, along) =>
              Math.sin(along * Math.PI) *
              reach *
              (Math.sin(along * (7 + wave * 2.5) - t * (3.2 + wave) + side * 2.4) * 0.65 +
                Math.sin(along * (13 - wave * 2) + t * (2.1 + wave * 0.7) + side) * 0.35),
          );
          x.stroke();
        }
        x.globalAlpha = 1;
      }
      const r = R * (state === "listening" ? 0.6 - ease * 0.12 : 0.54 + ease * 0.2);
      x.save();
      hexagon(x, cx, cy, cell - R * 0.06);
      x.clip();
      x.fillStyle = blue;
      for (const [px, py, pz] of SPHERE) {
        // Turned about the upright axis, tilted a little towards the viewer.
        const sx = px * Math.cos(spin) + pz * Math.sin(spin);
        const sz = -px * Math.sin(spin) + pz * Math.cos(spin);
        const ty = py * 0.94 - sz * 0.34;
        const depth = (py * 0.34 + sz * 0.94 + 1) / 2;
        x.globalAlpha = 0.18 + depth * 0.82;
        x.beginPath();
        x.arc(cx + sx * r, cy + ty * r, size * (0.0035 + depth * 0.006), 0, 7);
        x.fill();
      }
      x.restore();
      x.globalAlpha = 1;
    };
    // A new size is told after the frame is drawn and before it shows: drawn
    // again at once, the picture never shows wiped or stretched.
    const resized = new ResizeObserver(() => {
      if (fit()) paint(performance.now());
    });
    resized.observe(el);
    frame = requestAnimationFrame(draw);
    return () => {
      cancelAnimationFrame(frame);
      resized.disconnect();
    };
  }, []);

  // Standing by, the picture dims: she is there, and not listening.
  return (
    <canvas
      ref={canvas}
      className={
        state === "standby" || state === "muted" ? `${className} call-graphic--standby` : className
      }
      aria-hidden="true"
    />
  );
}
