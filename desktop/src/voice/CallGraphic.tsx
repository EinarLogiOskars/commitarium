import { useEffect, useMemo, useRef } from "react";
import type { CallState } from "./useCall";
import { herVoice, myVoice } from "./level";
import {
  EMPTY_MAP,
  fraction,
  orderOffset,
  placeMap,
  type CallFocus,
  type CallMap,
  type OrderLight,
  type Place,
} from "./callMap";

// The call's picture: Mayka as a core of light inside the logo's hexagon,
// and around her a globe that maps the whole system (callMap.ts). A project
// is a point with its work orders around it: what runs glows and sends a
// line out past the globe, what waits for the user is amber, what is done
// stays as a dim point. When she names a project the globe turns to it and
// shows its name; when she works in one, or the user clicks it, the picture
// goes inside. Her core grows and shrinks with how loud her voice is and
// draws in towards the user's, and the lines that wave behind a message
// being said wave along the hexagon's sides.

const TURN = Math.PI * 2;

/** Points through a ball: her core. */
const CORE = Array.from({ length: 150 }, (_, i) => ({
  lon: fraction(`core${i}`) * TURN,
  lat: Math.asin(fraction(`core${i}/up`) * 2 - 1),
  out: Math.cbrt(fraction(`core${i}/out`)),
  beat: fraction(`core${i}/beat`) * TURN,
}));
/** The rays that reach out of it as she speaks. */
const RAYS = Array.from({ length: 46 }, (_, i) => ({
  lon: fraction(`ray${i}`) * TURN,
  lat: Math.asin(fraction(`ray${i}/up`) * 2 - 1),
  reach: 0.5 + fraction(`ray${i}/reach`),
  beat: fraction(`ray${i}/beat`) * TURN,
}));
/** A faint shell that holds the globe's shape, and is nothing else. */
const SHELL = Array.from({ length: 240 }, (_, i) => ({
  lon: fraction(`shell${i}`) * TURN,
  lat: Math.asin(fraction(`shell${i}/up`) * 2 - 1),
  size: 0.7 + fraction(`shell${i}/size`) * 0.6,
}));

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

interface Spot {
  id: string;
  name: string;
  place: Place;
  group?: string;
  orders: { id: string; across: number; up: number; light: OrderLight }[];
  older: number;
  /** Something of it runs or waits; something waits. */
  lit: boolean;
  waits: boolean;
}

interface Scene {
  spots: Spot[];
  chats: { id: string; place: Place; running: boolean }[];
  /** Each workspace's projects, to join with lines. */
  links: string[][];
}

function scene(map: CallMap): Scene {
  const places = placeMap(map);
  const spots = map.projects.map((project) => ({
    id: project.id,
    name: project.name,
    place: places.projects.get(project.id) ?? { lon: 0, lat: 0 },
    group: project.group,
    orders: project.orders.map((order) => ({
      id: order.id,
      light: order.light,
      ...orderOffset(order.id),
    })),
    older: project.older,
    lit:
      Boolean(project.asked) ||
      project.orders.some((order) => order.light === "running" || order.light === "waiting"),
    waits: Boolean(project.asked) || project.orders.some((order) => order.light === "waiting"),
  }));
  const links = map.groups
    .map((group) =>
      spots
        .filter((spot) => spot.group === group.id)
        .map((spot) => spot.id)
        .sort(),
    )
    .filter((members) => members.length > 1);
  return {
    spots,
    chats: map.chats.map((chat) => ({
      id: chat.id,
      place: places.chats.get(chat.id) ?? { lon: 0, lat: 0 },
      running: chat.running,
    })),
    links,
  };
}

const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));

export function CallGraphic({
  className = "call-graphic",
  state,
  heard,
  map = EMPTY_MAP,
  focus = null,
  only,
  onInside,
  onOpen,
}: {
  className?: string;
  state: CallState;
  /** What the user is saying: each new word draws the core in. */
  heard: string;
  /** What is drawn around her. */
  map?: CallMap;
  /** The project she names or works in, if any. */
  focus?: CallFocus | null;
  /** The one project the call is about: drawn alone with her, no globe. */
  only?: string;
  /** Told which project the picture is inside of, or none. */
  onInside?: (project: string | null) => void;
  /** A click on the project the picture is already inside of. */
  onOpen?: (project: string) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const drawn = useMemo(() => scene(map), [map]);
  const now = useRef({ state, focus, only, drawn, onInside, onOpen, word: 0 });
  Object.assign(now.current, { state, focus, only, drawn, onInside, onOpen });
  useEffect(() => {
    now.current.word = performance.now();
  }, [heard]);
  const repaint = useRef(() => {});
  // With motion reduced nothing redraws by itself: what changed is drawn once.
  useEffect(() => repaint.current(), [state, focus, drawn, only]);
  const clickable = Boolean(onInside || onOpen);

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
    // A theme colour as "r,g,b", to draw at any strength.
    const shade = (name: string, or: string) => {
      x.fillStyle = or;
      x.fillStyle = getComputedStyle(el).getPropertyValue(name).trim() || or;
      const set = String(x.fillStyle);
      if (set.startsWith("#"))
        return [1, 3, 5].map((at) => parseInt(set.slice(at, at + 2), 16)).join(",");
      return (set.match(/[\d.]+/g) ?? ["0", "112", "243"]).slice(0, 3).join(",");
    };
    let colours = { blue: "", amber: "", bright: "", soft: "", font: "", at: -Infinity };
    // Faint marks glow on a dark page and wash out on a light one, so on a
    // light page every mark is drawn stronger; the soft glows stay as they are.
    let gain = 1;
    const glowInk = (rgb: string, strength: number) => `rgba(${rgb},${clamp(strength, 0, 1)})`;
    const ink = (rgb: string, strength: number) =>
      glowInk(rgb, 1 - Math.pow(1 - clamp(strength, 0, 1), gain));

    let ease = 0;
    let mine = 0;
    // How far her cell has opened for her turn to speak.
    let hers = 0;
    let spin = 0;
    let dim = 0;
    // Where the globe faces, how far the picture is inside a project, and
    // which one it went into.
    let yaw = 0;
    let pitch = 0.25;
    let inside = 0;
    let anchor: string | null = null;
    let fromX = NaN;
    let fromY = NaN;
    let awake = 0;
    // The project the user clicked, and the one she named until a moment
    // after she moved on, so there is time to read it.
    let clicked: string | null = null;
    let named: (CallFocus & { until: number }) | null = null;
    let told: string | null = null;
    let letGo: number | undefined;
    // Too small to read a map in, as last drawn: nothing in it is clicked.
    let small = false;
    const glow = new Map<string, number>();
    const hits: { id: string; x: number; y: number; r: number; front: boolean }[] = [];
    let last = 0;
    let frame = 0;
    const draw = (ms: number) => {
      paint(ms);
      if (!still) frame = requestAnimationFrame(draw);
    };

    const paint = (ms: number) => {
      const t = still ? 2 : ms / 1000;
      const dt = still ? 1 : clamp((ms - last) / 1000, 0, 0.25);
      last = ms;
      const pace = (speed: number) => (still ? 1 : 1 - Math.exp(-dt * speed));
      const { state, focus, only, drawn, word } = now.current;
      fit();
      if (ms - colours.at > 1000)
        colours = {
          blue: shade("--blue", "#0070f3"),
          amber: shade("--warn", "#b25e00"),
          bright: shade("--text", "#171717"),
          soft: shade("--muted", "#666666"),
          font: getComputedStyle(el).fontFamily,
          at: ms,
        };
      // Dark text means a light page.
      const [red, green, blue_] = colours.bright.split(",").map(Number);
      gain = 0.299 * red + 0.587 * green + 0.114 * blue_ < 128 ? 2 : 1;
      const { blue, amber, bright, soft } = colours;
      // Too small to read a map in: the bar's picture shows her and what is lit.
      const tiny = size < 150;
      small = tiny && only === undefined;
      // Lines as thick as the picture is large; never thinner than in the bar.
      const thick = Math.max(1, size / 340);
      const speaking = state === "speaking";
      const thinking = state === "thinking" || state === "starting";
      dim += ((state === "standby" ? 1 : 0) - dim) * pace(2.5);
      x.clearRect(0, 0, size, size);
      x.lineCap = "round";
      hits.length = 0;

      const dot = (px: number, py: number, r: number, rgb: string, strength: number) => {
        if (strength <= 0.01) return;
        x.fillStyle = ink(rgb, strength);
        x.beginPath();
        x.arc(px, py, r, 0, TURN);
        x.fill();
      };
      const halo = (px: number, py: number, r: number, rgb: string, strength: number) => {
        if (strength <= 0.01 || r <= 0) return;
        const fade = x.createRadialGradient(px, py, 0, px, py, r);
        fade.addColorStop(0, glowInk(rgb, strength));
        fade.addColorStop(1, glowInk(rgb, 0));
        x.fillStyle = fade;
        x.beginPath();
        x.arc(px, py, r, 0, TURN);
        x.fill();
      };
      const line = (
        ax: number,
        ay: number,
        bx: number,
        by: number,
        rgb: string,
        strength: number,
        width = thick,
      ) => {
        if (strength <= 0.01) return;
        x.strokeStyle = ink(rgb, strength);
        x.lineWidth = width;
        x.beginPath();
        x.moveTo(ax, ay);
        x.lineTo(bx, by);
        x.stroke();
      };
      const eased = (id: string, on: boolean) => {
        const next = lerp(glow.get(id) ?? 0, on ? 1 : 0, pace(2.5));
        glow.set(id, next);
        return next;
      };

      // Her core, in its hexagon: at (cx, cy), the hexagon hr across to a corner.
      const core = (cx: number, cy: number, hr: number, grain: number) => {
        // Her recorded voice tells how loud it is; pushed up a little, since
        // speech sits low on the scale.
        const heardHer = ms - herVoice.at < 250;
        const level = speaking
          ? heardHer
            ? Math.min(1, herVoice.level * 1.4)
            : voice(t)
          : state === "listening"
            ? Math.max(0, 1 - (ms - word) / 500)
            : 0;
        ease += (level - ease) * (still ? 1 : heardHer ? 0.45 : 0.2);
        // A steady turn while she speaks: her voice shows in its size alone.
        spin += still ? 0 : thinking ? 0.035 : 0.008;
        // The user's voice, as the microphone tells it: quick to rise, slow
        // to settle. Gone at once when the word passes to her.
        const mineNow = state === "listening";
        const loud = mineNow && ms - myVoice.at < 300 ? myVoice.level : 0;
        mine += (loud - mine) * (still ? 1 : loud > mine || !mineNow ? 0.35 : 0.08);
        // Her cell opens a little for as long as she speaks, and closes after.
        hers += ((speaking ? 1 : 0) - hers) * (still ? 1 : 0.05);
        const lit = lerp(1, 0.3, dim);
        const cell = hr * (1 - mine * 0.07) * (1 + hers * 0.06);
        const r =
          hr * (state === "listening" ? 0.56 - ease * 0.1 : 0.46 + ease * 0.2) * lerp(1, 0.85, dim);
        halo(cx, cy, r * 3.2, blue, 0.4 * lit);
        const tilt = 0.4;
        const turned = (lon: number, lat: number, out: number, by: number) => {
          const l = lon + by;
          const px = Math.cos(lat) * Math.sin(l);
          const py = Math.sin(lat);
          const pz = Math.cos(lat) * Math.cos(l);
          return {
            x: px * out,
            y: (py * Math.cos(tilt) - pz * Math.sin(tilt)) * out,
            z: (py * Math.sin(tilt) + pz * Math.cos(tilt)) * out,
          };
        };
        if (!tiny)
          for (const ray of RAYS) {
            // Measured against the hexagon, not her core, which itself grows
            // with her voice: the longest ray at her loudest ends a little
            // past the hexagon, and most stay inside it.
            const reach =
              r * 1.1 +
              hr * ray.reach * (0.1 + 0.24 * ease) * (0.7 + 0.3 * Math.sin(t * 2.2 + ray.beat));
            const way = turned(ray.lon, ray.lat, 1, spin * 0.5);
            const ex = cx + way.x * reach;
            const ey = cy - way.y * reach;
            line(cx + way.x * r * 0.6, cy - way.y * r * 0.6, ex, ey, blue, 0.3 * lit, thick * 0.8);
            dot(ex, ey, 1.1 * thick * grain, blue, 0.75 * lit);
          }
        for (const point of CORE) {
          const at = turned(point.lon, point.lat, point.out, spin);
          const depth = (at.z + 1) / 2;
          dot(
            cx + at.x * r,
            cy - at.y * r,
            (0.8 + depth * 1.1) * thick * grain * (tiny ? 0.7 : 1),
            point.out < 0.55 ? bright : blue,
            lit * (0.3 + 0.65 * depth) * (0.75 + 0.25 * Math.sin(t * 2 + point.beat)),
          );
        }
        halo(cx, cy, r * 0.8, bright, 0.3 * lit);
        x.strokeStyle = ink(blue, 0.6 * lit);
        x.lineWidth = 1.5 * thick;
        if (thinking) {
          x.setLineDash([8 * thick, 6 * thick]);
          x.lineDashOffset = -t * 22 * thick;
        }
        hexagon(x, cx, cy, cell);
        x.stroke();
        x.setLineDash([]);
        if (mine > 0.02 && !still) {
          const reach = cell * 0.11 * mine;
          x.lineWidth = 1.5 * thick;
          for (let wave = 0; wave < 3; wave++) {
            x.strokeStyle = ink(blue, (0.55 - wave * 0.13) * (0.25 + 0.75 * mine));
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
        }
        if (state === "muted") {
          // A microphone with a line through it, beside her cell: she is
          // there and speaks, and does not hear.
          const mx = cx + hr * 0.95;
          const my = cy + hr * 0.8;
          const k = Math.max(0.7, hr / 46);
          x.strokeStyle = ink(amber, 0.95);
          x.lineWidth = 1.6 * Math.max(1, k * 0.8);
          x.beginPath();
          x.roundRect(mx - 3.5 * k, my - 9 * k, 7 * k, 12 * k, 3.5 * k);
          x.stroke();
          x.beginPath();
          x.arc(mx, my, 7 * k, 0.15, Math.PI - 0.15);
          x.stroke();
          x.beginPath();
          x.moveTo(mx, my + 7 * k);
          x.lineTo(mx, my + 11 * k);
          x.moveTo(mx - 9 * k, my - 10 * k);
          x.lineTo(mx + 9 * k, my + 10 * k);
          x.stroke();
        }
      };

      // A work order's point, by what it is doing.
      const order = (
        px: number,
        py: number,
        light: OrderLight,
        on: number,
        grain: number,
        depth: number,
        beat: number,
      ) => {
        if (light === "waiting") {
          halo(px, py, 7 * thick * grain, amber, 0.5 * depth);
          dot(px, py, 2 * thick * grain, amber, depth);
        } else if (on > 0.02 || light === "running") {
          const pulse = still ? 1 : 0.75 + 0.25 * Math.sin(t * 3 + beat);
          halo(px, py, 7 * thick * grain, blue, 0.55 * on * pulse * depth);
          dot(
            px,
            py,
            lerp(1.2, 2.1, on) * thick * grain,
            on > 0.5 ? bright : blue,
            depth * lerp(0.6, 1, on),
          );
        } else if (light === "open") dot(px, py, 1.3 * thick * grain, blue, 0.65 * depth);
        else dot(px, py, 1.3 * thick * grain, soft, 0.6 * depth);
      };

      // The call is about one project: her, and that project above her.
      if (only !== undefined) {
        const spot = drawn.spots.find((candidate) => candidate.id === only);
        const cx = size / 2;
        if (!spot) {
          core(cx, size / 2, size * 0.18, 1);
          return;
        }
        const coreY = size * 0.74;
        const top = size * 0.27;
        const reach = size * 1.15;
        const on = eased(spot.id, spot.lit);
        const tone = spot.waits ? amber : blue;
        line(cx, coreY, cx, top, tone, 0.12 + 0.2 * on);
        if (on > 0.02 && !still) {
          const along = (t * 0.45) % 1;
          dot(
            cx,
            lerp(coreY, top, along),
            1.8 * thick,
            bright,
            0.8 * on * Math.sin(along * Math.PI),
          );
        }
        if (spot.older > 0) halo(cx, top, reach * 0.24, soft, Math.min(0.16, spot.older / 300));
        halo(cx, top, reach * 0.3, tone, 0.22 * on);
        x.strokeStyle = ink(tone, 0.3 + 0.2 * on);
        x.lineWidth = thick;
        x.beginPath();
        x.arc(cx, top, reach * 0.22, 0, TURN);
        x.stroke();
        for (const [index, point] of spot.orders.entries())
          order(
            cx + point.across * reach,
            top - point.up * reach,
            point.light,
            eased(point.id, point.light === "running"),
            1.5,
            1,
            index,
          );
        dot(cx, top, 3 * thick, on > 0.5 ? bright : blue, 0.9);
        hits.push({ id: spot.id, x: cx, y: top, r: reach * 0.22, front: true });
        core(cx, coreY, size * 0.15, 1);
        const within = clicked === spot.id ? spot.id : null;
        if (within !== told) {
          told = within;
          now.current.onInside?.(within);
        }
        return;
      }

      // Which project the picture shows: the one clicked, or the one she
      // names, held a moment after she moves on.
      if (focus) named = { ...focus, until: ms + (focus.mode === "work" ? 4000 : 2500) };
      // With motion reduced nothing draws by itself: drawn again as she lets go.
      else if (still && named && ms < named.until) {
        window.clearTimeout(letGo);
        letGo = window.setTimeout(() => paint(performance.now()), named.until - ms + 20);
      }
      const has = (id: string) => drawn.spots.some((spot) => spot.id === id);
      if (clicked && !has(clicked)) clicked = null;
      const shown: CallFocus | null = tiny
        ? null
        : clicked
          ? { project: clicked, mode: "work" }
          : named && ms < named.until && has(named.project)
            ? named
            : null;
      const target = shown ? drawn.spots.find((spot) => spot.id === shown.project) : undefined;
      const goingIn = Boolean(target && shown?.mode === "work");
      if (target) {
        const way = -target.place.lon - yaw;
        yaw += Math.atan2(Math.sin(way), Math.cos(way)) * pace(3.2);
        pitch += (target.place.lat - 0.62 - pitch) * pace(3.2);
      } else {
        yaw += still ? 0 : dt * lerp(0.07, 0.025, dim);
        pitch += (0.25 - pitch) * pace(1.2);
      }
      inside += ((goingIn ? 1 : 0) - inside) * pace(goingIn ? 2.6 : 2);
      // The picture grows around one project's point, and keeps to it until
      // it is all the way out again.
      if (goingIn && target) anchor = target.id;
      else if (!goingIn && inside < 0.005) anchor = null;
      const within = goingIn && target ? target.id : null;
      if (within !== told) {
        told = within;
        now.current.onInside?.(within);
      }
      const busy = drawn.spots.some((spot) => spot.lit) || drawn.chats.some((chat) => chat.running);
      awake += ((busy || target ? 1 : 0) - awake) * pace(1.6);

      const R = size * (tiny ? 0.44 : 0.37);
      const turnTo = ({ lon, lat }: Place, out = 1) => {
        const l = lon + yaw;
        const px = Math.cos(lat) * Math.sin(l);
        const py = Math.sin(lat);
        const pz = Math.cos(lat) * Math.cos(l);
        return {
          x: px * out,
          y: (py * Math.cos(pitch) - pz * Math.sin(pitch)) * out,
          z: (py * Math.sin(pitch) + pz * Math.cos(pitch)) * out,
        };
      };
      const flat = (at: { x: number; y: number; z: number }) => {
        const near = 1 / (1 - at.z * 0.16);
        return { x: size / 2 + at.x * R * near, y: size / 2 - at.y * R * near };
      };
      const zoom = lerp(1, 3.1, inside);
      const hold = drawn.spots.find((spot) => spot.id === anchor);
      // From one project straight to another, the view glides across.
      const aim = hold ? flat(turnTo(hold.place)) : { x: size / 2, y: size / 2 };
      const glide = inside < 0.02 || Number.isNaN(fromX) ? 1 : pace(5);
      fromX = lerp(Number.isNaN(fromX) ? aim.x : fromX, aim.x, glide);
      fromY = lerp(Number.isNaN(fromY) ? aim.y : fromY, aim.y, glide);
      const from = { x: fromX, y: fromY };
      const to = hold
        ? { x: lerp(from.x, size / 2, inside), y: lerp(from.y, size * 0.3, inside) }
        : from;
      const view = (px: number, py: number) => ({
        x: (px - from.x) * zoom + to.x,
        y: (py - from.y) * zoom + to.y,
      });
      const seen = (place: Place, out = 1) => {
        const at = turnTo(place, out);
        const on = flat(at);
        return { ...view(on.x, on.y), z: at.z };
      };
      const grain = Math.sqrt(zoom);
      const mapLit = lerp(1, 0.6, dim);
      const me = view(size / 2, size / 2);

      const shell = (front: boolean) => {
        if (tiny) return;
        for (const point of SHELL) {
          const at = seen(point);
          if (at.z > 0 !== front) continue;
          dot(
            at.x,
            at.y,
            point.size * 0.6 * thick * grain,
            soft,
            lerp(0.22, 0.34, awake) * (front ? 1 : 0.4) * mapLit * (1 - 0.4 * inside),
          );
        }
      };
      const where = new Map<string, { x: number; y: number; z: number }>();
      for (const spot of drawn.spots) where.set(spot.id, seen(spot.place));
      const links = (front: boolean) => {
        if (tiny) return;
        for (const members of drawn.links) {
          const joins = members.length === 2 ? 1 : members.length;
          for (let i = 0; i < joins; i++) {
            const a = where.get(members[i]);
            const b = where.get(members[(i + 1) % members.length]);
            if (!a || !b || (a.z + b.z) / 2 > 0 !== front) continue;
            line(
              a.x,
              a.y,
              b.x,
              b.y,
              soft,
              lerp(0.22, 0.38, awake) * (front ? 1 : 0.35) * mapLit * (1 - 0.4 * inside),
            );
          }
        }
      };
      const chats = (front: boolean) => {
        for (const chat of drawn.chats) {
          const at = seen(chat.place);
          if (at.z > 0 !== front) continue;
          const depth = (front ? 1 : 0.4) * mapLit * (1 - 0.5 * inside);
          const on = eased(chat.id, chat.running);
          if (on > 0.02) {
            line(me.x, me.y, at.x, at.y, blue, 0.16 * on * depth);
            halo(at.x, at.y, 9 * thick * grain, blue, 0.5 * on * depth);
          }
          if (!tiny || on > 0.02)
            dot(
              at.x,
              at.y,
              lerp(1.6, 2.4, on) * thick * grain,
              on > 0.5 ? bright : soft,
              lerp(0.6, 1, on) * depth,
            );
        }
      };
      const spots = (front: boolean) => {
        for (const [index, spot] of drawn.spots.entries()) {
          const at = where.get(spot.id);
          if (!at || at.z > 0 !== front) continue;
          const held = spot.id === anchor;
          const depth = (front ? 1 : 0.4) * mapLit * (held ? 1 : 1 - 0.5 * inside);
          const on = eased(spot.id, spot.lit);
          const tone = spot.waits ? amber : blue;
          const pulse = still ? 1 : 0.75 + 0.25 * Math.sin(t * 3 + index);
          if (on > 0.02) {
            // A beam from her core, with a spark running out along it.
            line(me.x, me.y, at.x, at.y, tone, 0.16 * on * depth);
            if (!still && !tiny) {
              const along = (t * 0.45 + index * 0.37) % 1;
              dot(
                lerp(me.x, at.x, along),
                lerp(me.y, at.y, along),
                1.6 * thick * grain,
                bright,
                0.8 * on * depth * Math.sin(along * Math.PI),
              );
            }
            halo(
              at.x,
              at.y,
              (held ? lerp(14, 60, inside) : 14) * thick,
              tone,
              0.45 * on * pulse * depth,
            );
          }
          if (!tiny) {
            if (spot.older > 0)
              halo(at.x, at.y, R * 0.2 * zoom, soft, Math.min(0.16, spot.older / 300) * depth);
            for (const [beat, point] of spot.orders.entries()) {
              const there = seen({
                lon: spot.place.lon + point.across / Math.cos(spot.place.lat),
                lat: clamp(spot.place.lat + point.up, -1.5, 1.5),
              });
              order(
                there.x,
                there.y,
                point.light,
                eased(point.id, point.light === "running"),
                grain,
                depth,
                beat,
              );
            }
          }
          let tip = at;
          if (on > 0.02) {
            // The line a working project sends out past the globe.
            const reach = on * (0.24 + (still ? 0 : 0.05 * Math.sin(t * 2 + index * 1.7)));
            tip = seen(spot.place, 1 + reach);
            line(at.x, at.y, tip.x, tip.y, spot.waits ? amber : bright, 0.7 * on * depth);
            dot(tip.x, tip.y, 2 * thick * grain, spot.waits ? amber : bright, 0.95 * on * depth);
          }
          const ring = R * 0.22 * zoom;
          if (held && inside > 0.05) {
            x.strokeStyle = ink(tone, 0.4 * clamp(inside * 1.4, 0, 1));
            x.lineWidth = thick;
            x.beginPath();
            x.arc(at.x, at.y, ring, 0, TURN);
            x.stroke();
          }
          const r = lerp(2.4, 3.4, on) * thick * grain * (shown?.project === spot.id ? 1.3 : 1);
          if (!tiny || on > 0.02)
            dot(
              at.x,
              at.y,
              tiny ? r * 0.8 : r,
              on > 0.5 ? bright : blue,
              lerp(0.75, 1, on) * depth,
            );
          hits.push({
            id: spot.id,
            x: at.x,
            y: at.y,
            r: held ? Math.max(r, ring * inside) : r,
            // Turning brings the far side round; with motion reduced it
            // does not, so a point there is clicked through the globe.
            front: still || at.z > -0.15,
          });
          if (shown?.project === spot.id && shown.mode === "mention" && inside < 0.2) {
            x.fillStyle = ink(bright, 0.95);
            x.font = `500 ${Math.max(11, Math.round(size * 0.04))}px ${colours.font}`;
            x.textAlign = "center";
            x.fillText(spot.name, clamp(tip.x, size * 0.2, size * 0.8), tip.y - 10 * thick);
          }
        }
      };

      shell(false);
      links(false);
      chats(false);
      spots(false);
      core(me.x, me.y, size * (tiny ? 0.26 : 0.11) * zoom, grain);
      shell(true);
      links(true);
      chats(true);
      spots(true);
    };
    repaint.current = () => {
      if (still) paint(performance.now());
    };

    const hit = (event: MouseEvent) => {
      const box = el.getBoundingClientRect();
      const px = event.clientX - box.left;
      const py = event.clientY - box.top;
      let found: string | null = null;
      let nearest = Infinity;
      if (small) return null;
      for (const point of hits) {
        if (!point.front) continue;
        const far = Math.hypot(point.x - px, point.y - py);
        if (far < Math.max(16, point.r + 8) && far < nearest) {
          nearest = far;
          found = point.id;
        }
      }
      return found;
    };
    const click = (event: MouseEvent) => {
      const found = hit(event);
      const alone = now.current.only !== undefined;
      // A second click on the project the picture is inside of opens it;
      // where the call is about that one project, it closes its card.
      if (found && found === clicked && !alone) now.current.onOpen?.(found);
      else if (found && found === clicked) clicked = null;
      else clicked = found;
      if (still) paint(performance.now());
    };
    const move = (event: MouseEvent) => {
      el.style.cursor = hit(event) ? "pointer" : "";
    };
    if (clickable) {
      el.addEventListener("click", click);
      el.addEventListener("mousemove", move);
    }
    // A new size is told after the frame is drawn and before it shows: drawn
    // again at once, the picture never shows wiped or stretched.
    const resized = new ResizeObserver(() => {
      if (fit()) paint(performance.now());
    });
    resized.observe(el);
    frame = requestAnimationFrame(draw);
    return () => {
      cancelAnimationFrame(frame);
      window.clearTimeout(letGo);
      resized.disconnect();
      el.removeEventListener("click", click);
      el.removeEventListener("mousemove", move);
    };
  }, [clickable]);

  return <canvas ref={canvas} className={className} aria-hidden="true" />;
}
