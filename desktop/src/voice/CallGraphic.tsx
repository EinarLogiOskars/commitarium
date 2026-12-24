import { useEffect, useMemo, useRef } from "react";
import { addedIds, bornIds, easeOut, isDrag, shortTitle } from "./callMoves";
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
//
// The globe turns by itself only while she speaks, and the user turns it by
// dragging. A point the pointer rests on tells its name along a thin line;
// inside a project its work orders do, and a click on one opens it. Projects
// she names together light up where they are (`lit`), and a project new on
// the map is born from her core.

/** No project named with others. */
const NO_IDS: string[] = [];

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
  orders: {
    id: string;
    title: string;
    step: string;
    across: number;
    up: number;
    light: OrderLight;
  }[];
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
      title: shortTitle(order.title),
      step: order.step,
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

/** Something of the picture a click can land on: a project, or one of the
 * work orders of the project the picture is inside of. */
interface Hit {
  id: string;
  order?: string;
  x: number;
  y: number;
  r: number;
  front: boolean;
}

/** How far up or down the user can tilt the globe, in radians. */
const TILT = 1.2;

const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));

export function CallGraphic({
  className = "call-graphic",
  state,
  heard,
  map = EMPTY_MAP,
  focus = null,
  only,
  lit = NO_IDS,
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
  /** Projects named together: each lights up where it is and shows its
   * name a moment, without the globe turning. One newly in the list pulses. */
  lit?: string[];
  /** A click on the project the picture is already inside of, or on one of
   * its work orders (then with that work order). */
  onOpen?: (project: string, order?: string) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const drawn = useMemo(() => scene(map), [map]);
  const now = useRef({ state, focus, only, drawn, onInside, onOpen, word: 0 });
  Object.assign(now.current, { state, focus, only, drawn, onInside, onOpen });
  useEffect(() => {
    now.current.word = performance.now();
  }, [heard]);
  const repaint = useRef(() => {});
  // What just happened, for the next frame to start: projects named
  // together, and projects new on the map.
  const fresh = useRef({ lit: [] as string[], born: [] as string[] });
  const mapBefore = useRef<CallMap | null>(null);
  useEffect(() => {
    fresh.current.born.push(...bornIds(mapBefore.current, map));
    mapBefore.current = map;
  }, [map]);
  const litKey = lit.join("\n");
  const litBefore = useRef<string[]>(NO_IDS);
  useEffect(() => {
    const next = litKey ? litKey.split("\n") : NO_IDS;
    fresh.current.lit.push(...addedIds(litBefore.current, next));
    litBefore.current = next;
  }, [litKey]);
  // With motion reduced nothing redraws by itself: what changed is drawn once.
  useEffect(() => repaint.current(), [state, focus, drawn, only, litKey]);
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
    const ink = (rgb: string, strength: number) => `rgba(${rgb},${clamp(strength, 0, 1)})`;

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
    // The tilt it comes back to as it turns by itself: where the user left it.
    let rest = 0.25;
    // How much it turns by itself (she speaks), and the glide a drag leaves.
    let turning = 0;
    let glideYaw = 0;
    let glidePitch = 0;
    let globe = 1;
    // The press that may become a drag, and a drag's click, which is none.
    let press: {
      id: number;
      fromX: number;
      fromY: number;
      x: number;
      y: number;
      at: number;
      moved: boolean;
    } | null = null;
    let swallow = false;
    // Where the pointer is, and the point it rests on.
    let over = false;
    let overX = 0;
    let overY = 0;
    let hover: Hit | null = null;
    // Names that show: how far each label has opened, and until when one
    // shows without the pointer on it.
    const labels = new Map<string, number>();
    const showUntil = new Map<string, number>();
    const pulses = new Map<string, number>();
    // A project being born: asked for, and started once it is in view.
    const births = new Map<string, { asked: number; start: number }>();
    const tags: {
      x: number;
      y: number;
      open: number;
      name: string;
      sub: string;
      tone: string;
      strength: number;
    }[] = [];
    let later: number | undefined;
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
    const hits: Hit[] = [];
    const find = (px: number, py: number): Hit | null => {
      if (small) return null;
      let found: Hit | null = null;
      let nearest = Infinity;
      // A work order first: its project's ring lies all around it.
      for (const point of hits) {
        if (!point.order) continue;
        const far = Math.hypot(point.x - px, point.y - py);
        if (far < Math.max(10, point.r + 6) && far < nearest) {
          nearest = far;
          found = point;
        }
      }
      if (found) return found;
      for (const point of hits) {
        if (!point.front || point.order) continue;
        const far = Math.hypot(point.x - px, point.y - py);
        if (far < Math.max(16, point.r + 8) && far < nearest) {
          nearest = far;
          found = point;
        }
      }
      return found;
    };
    const same = (a: Hit | null, b: Hit | null) => a?.id === b?.id && a?.order === b?.order;
    const canTurn = () => !small && now.current.only === undefined && inside < 0.2;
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
      tags.length = 0;
      // What just happened starts now. The bar's picture and the one of a
      // single project show none of it.
      const news = fresh.current;
      if (tiny || only !== undefined) {
        news.lit.length = 0;
        news.born.length = 0;
      }
      for (const id of news.lit) {
        if (!still) pulses.set(id, ms);
        showUntil.set(id, ms + 1500);
      }
      news.lit.length = 0;
      for (const id of news.born) {
        // With motion reduced the point is just there, with its name.
        if (still) showUntil.set(id, ms + 2500);
        else births.set(id, { asked: ms, start: 0 });
      }
      news.born.length = 0;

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
        fade.addColorStop(0, ink(rgb, strength));
        fade.addColorStop(1, ink(rgb, 0));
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
      // A project being born waits until its place is on the near side:
      // the globe turns to bring it round.
      let bring: Spot | undefined;
      for (const [id, birth] of births) {
        const spot = drawn.spots.find((candidate) => candidate.id === id);
        if (!spot) births.delete(id);
        else if (!birth.start) {
          const { lon, lat } = spot.place;
          const near =
            Math.sin(lat) * Math.sin(pitch) + Math.cos(lat) * Math.cos(lon + yaw) * Math.cos(pitch);
          if (near > 0.35 || target || ms - birth.asked > 1800) birth.start = ms;
          else bring ??= spot;
        } else if (ms - birth.start > 1000 && !showUntil.has(id)) {
          showUntil.set(id, ms + 2500);
        } else if (ms - birth.start > 1800) births.delete(id);
      }
      const gripped = Boolean(press?.moved);
      // She speaks: it turns. The pointer on a point, or a hand on the
      // globe, holds it.
      turning += ((speaking && !hover && !gripped && !bring ? 1 : 0) - turning) * pace(3);
      if (target && !gripped) {
        const way = -target.place.lon - yaw;
        yaw += Math.atan2(Math.sin(way), Math.cos(way)) * pace(3.2);
        pitch += (target.place.lat - 0.62 - pitch) * pace(3.2);
        glideYaw = glidePitch = 0;
      } else if (bring && !gripped) {
        const way = -bring.place.lon - yaw;
        yaw += Math.atan2(Math.sin(way), Math.cos(way)) * pace(3.2);
        pitch += (clamp(bring.place.lat - 0.3, -0.9, 0.9) - pitch) * pace(3.2);
        rest = pitch;
        glideYaw = glidePitch = 0;
      } else if (!gripped && !still) {
        // What a drag left of its speed, running out.
        if (glideYaw || glidePitch) {
          yaw += glideYaw * dt;
          pitch = clamp(pitch + glidePitch * dt, -TILT, TILT);
          rest = clamp(pitch, -0.9, 0.9);
          const left = Math.exp(-dt * 3.5);
          glideYaw = Math.abs(glideYaw) < 0.02 ? 0 : glideYaw * left;
          glidePitch = Math.abs(glidePitch) < 0.02 ? 0 : glidePitch * left;
        }
        yaw += dt * 0.08 * turning;
        pitch += (rest - pitch) * pace(1.2) * turning;
      }
      // Each name's label opens while it is wanted and closes after.
      const key = hover ? (hover.order ?? hover.id) : null;
      if (key && !labels.has(key)) labels.set(key, 0);
      for (const [id, until] of showUntil) {
        if (ms >= until) showUntil.delete(id);
        else if (!labels.has(id)) labels.set(id, 0);
      }
      for (const [id, open] of labels) {
        const wanted = id === key || showUntil.has(id);
        const next = still ? (wanted ? 1 : 0) : clamp(open + (wanted ? dt : -dt) / 0.2, 0, 1);
        if (next <= 0 && !wanted) labels.delete(id);
        else labels.set(id, next);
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
      globe = R;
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
            if (
              births.size &&
              (births.has(members[i]) || births.has(members[(i + 1) % members.length]))
            )
              continue;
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
          const birth = births.get(spot.id);
          // A project being born is not there until its ring has closed.
          const appear = !birth ? 1 : birth.start ? clamp((ms - birth.start - 800) / 250, 0, 1) : 0;
          if (birth?.start) born(at, (ms - birth.start) / 1000, front ? 1 : 0.5);
          const depth = (front ? 1 : 0.4) * mapLit * (held ? 1 : 1 - 0.5 * inside) * appear;
          const on = eased(spot.id, spot.lit);
          const tone = spot.waits ? amber : blue;
          const since = pulses.get(spot.id);
          if (since !== undefined) {
            // Named with others: a hexagon opens from it and fades.
            const gone = (ms - since) / 700;
            if (gone >= 1) pulses.delete(spot.id);
            else {
              halo(at.x, at.y, 16 * thick, tone, 0.5 * (1 - gone) * (front ? 1 : 0.5));
              x.strokeStyle = ink(tone, 0.9 * (1 - gone) * (front ? 1 : 0.5));
              x.lineWidth = thick;
              hexagon(x, at.x, at.y, lerp(5, 24, easeOut(gone)) * thick);
              x.stroke();
            }
          }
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
              // Inside the project its work orders are told apart.
              if (!held || inside < 0.6) continue;
              hits.push({
                id: spot.id,
                order: point.id,
                x: there.x,
                y: there.y,
                r: 2 * thick * grain,
                front: true,
              });
              const open = labels.get(point.id);
              if (open)
                tags.push({
                  x: there.x,
                  y: there.y,
                  open,
                  name: point.title,
                  sub: point.step,
                  tone: point.light === "waiting" ? amber : point.light === "running" ? blue : soft,
                  strength: 1,
                });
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
          if (appear > 0.5)
            hits.push({
              id: spot.id,
              x: at.x,
              y: at.y,
              r: held ? Math.max(r, ring * inside) : r,
              // Dragging brings the far side round; with motion reduced a
              // point there is still clicked through the globe.
              front: still || at.z > -0.15,
            });
          // Its name, where the pointer rests on it or it was just named or
          // born. Inside it, its card says the name.
          const open = labels.get(spot.id);
          if (open && !(held && inside > 0.5))
            tags.push({
              x: at.x,
              y: at.y,
              open,
              name: spot.name,
              sub: "",
              tone,
              strength: (front ? 1 : 0.55) * (1 - 0.5 * inside),
            });
          else if (shown?.project === spot.id && shown.mode === "mention" && inside < 0.2) {
            x.fillStyle = ink(bright, 0.95);
            x.font = `500 ${Math.max(11, Math.round(size * 0.04))}px ${colours.font}`;
            x.textAlign = "center";
            x.fillText(spot.name, clamp(tip.x, size * 0.2, size * 0.8), tip.y - 10 * thick);
          }
        }
      };

      // A project is born: a ray from her core to its place, points that
      // gather in a ring and close on it, and a hexagon that opens and fades.
      const born = (at: { x: number; y: number }, age: number, strength: number) => {
        const out = easeOut(age / 0.45);
        const ray = (1 - clamp((age - 0.5) / 0.45, 0, 1)) * strength;
        const hx = lerp(me.x, at.x, out);
        const hy = lerp(me.y, at.y, out);
        line(me.x, me.y, hx, hy, blue, 0.75 * ray, thick * 1.4);
        dot(hx, hy, 2.2 * thick, bright, ray);
        const gather = clamp((age - 0.3) / 0.6, 0, 1);
        if (gather > 0 && gather < 1) {
          const far = lerp(30, 0, gather * gather) * thick;
          for (let i = 0; i < 10; i++) {
            const a = (i / 10) * TURN + age * 3;
            dot(
              at.x + Math.cos(a) * far,
              at.y + Math.sin(a) * far,
              1.3 * thick,
              blue,
              Math.min(1, gather * 4) * strength,
            );
          }
        }
        const opened = clamp((age - 0.8) / 0.8, 0, 1);
        if (opened > 0 && opened < 1) {
          halo(at.x, at.y, 22 * thick, blue, 0.6 * (1 - opened) * strength);
          x.strokeStyle = ink(blue, 0.95 * (1 - opened) * strength);
          x.lineWidth = thick;
          hexagon(x, at.x, at.y, lerp(4, 34, easeOut(opened)) * thick);
          x.stroke();
        }
      };
      // A name along a thin line: a hexagon opens around the point, a line
      // draws out and across, and the name is uncovered along it.
      const tag = ({ x: px, y: py, open, name, sub, tone, strength }: (typeof tags)[number]) => {
        const p = easeOut(open);
        const around = 8 * thick;
        const opened = clamp(p / 0.4, 0, 1);
        x.strokeStyle = ink(tone, 0.9 * opened * strength);
        x.lineWidth = thick;
        hexagon(x, px, py, around * lerp(0.4, 1, opened));
        x.stroke();
        const big = Math.max(11, Math.round(size * 0.03));
        const little = Math.max(10, Math.round(size * 0.023));
        const fontBig = `500 ${big}px ${colours.font}`;
        const fontLittle = `${little}px ${colours.font}`;
        x.font = fontBig;
        let wide = x.measureText(name).width;
        if (sub) {
          x.font = fontLittle;
          wide = Math.max(wide, x.measureText(sub).width);
        }
        wide += 8 * thick;
        const rise = 16 * thick;
        // To the left where the point is on the right, or the name would
        // not fit.
        let side = px > size * 0.62 ? -1 : 1;
        if (side > 0 && px + around + rise + wide > size - 4) side = -1;
        if (side < 0 && px - around - rise - wide < 4) side = 1;
        // From the hexagon's upper corner, up and out.
        const sx = px + side * around * 0.87;
        const sy = py - around * 0.5;
        const up = clamp((p - 0.25) / 0.3, 0, 1);
        if (up <= 0) return;
        const ex = sx + side * rise;
        const ey = sy - rise;
        line(sx, sy, lerp(sx, ex, up), lerp(sy, ey, up), tone, 0.9 * strength);
        const across = clamp((p - 0.5) / 0.5, 0, 1) * wide;
        if (across <= 0) return;
        line(ex, ey, ex + side * across, ey, tone, 0.9 * strength);
        x.save();
        x.beginPath();
        x.rect(side > 0 ? ex : ex - across, ey - big * 1.7, across, big * 1.7 + little * 2);
        x.clip();
        x.textAlign = side > 0 ? "left" : "right";
        x.textBaseline = "alphabetic";
        x.font = fontBig;
        x.fillStyle = ink(bright, 0.95 * strength);
        x.fillText(name, ex + side * 4 * thick, ey - 5 * thick);
        if (sub) {
          x.font = fontLittle;
          x.fillStyle = ink(tone === soft ? soft : tone, strength);
          x.fillText(sub, ex + side * 4 * thick, ey + little + 3 * thick);
        }
        x.restore();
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
      for (const each of tags) tag(each);
      // The picture moved under a pointer that did not.
      if (over && !gripped) {
        hover = find(overX, overY);
        el.style.cursor = hover ? "pointer" : canTurn() ? "grab" : "";
      }
      // With motion reduced nothing draws by itself: drawn again as a name
      // that showed for a moment leaves.
      if (still && showUntil.size) {
        let soonest = Infinity;
        for (const until of showUntil.values()) soonest = Math.min(soonest, until);
        window.clearTimeout(later);
        later = window.setTimeout(() => paint(performance.now()), soonest - ms + 20);
      }
    };
    repaint.current = () => {
      if (still) paint(performance.now());
    };

    const hit = (event: MouseEvent) => {
      const box = el.getBoundingClientRect();
      return find(event.clientX - box.left, event.clientY - box.top);
    };
    const click = (event: MouseEvent) => {
      // The end of a drag is not a click.
      if (swallow) {
        swallow = false;
        return;
      }
      const at = hit(event);
      // A work order of the project the picture is inside of opens there.
      if (at?.order) {
        now.current.onOpen?.(at.id, at.order);
        return;
      }
      const found = at?.id ?? null;
      const alone = now.current.only !== undefined;
      // A second click on the project the picture is inside of opens it;
      // where the call is about that one project, it closes its card.
      if (found && found === clicked && !alone) now.current.onOpen?.(found);
      else if (found && found === clicked) clicked = null;
      else clicked = found;
      if (still) paint(performance.now());
    };
    const down = (event: PointerEvent) => {
      if (event.pointerType === "mouse" && event.button !== 0) return;
      swallow = false;
      glideYaw = glidePitch = 0;
      press = {
        id: event.pointerId,
        fromX: event.clientX,
        fromY: event.clientY,
        x: event.clientX,
        y: event.clientY,
        at: event.timeStamp,
        moved: false,
      };
    };
    const move = (event: PointerEvent) => {
      const box = el.getBoundingClientRect();
      over = true;
      overX = event.clientX - box.left;
      overY = event.clientY - box.top;
      // Let go where the canvas could not see it: no hand is on the globe.
      if (press && event.pointerType === "mouse" && event.buttons === 0) press = null;
      if (press && press.id === event.pointerId) {
        if (
          !press.moved &&
          canTurn() &&
          isDrag(event.clientX - press.fromX, event.clientY - press.fromY)
        ) {
          press.moved = true;
          // The drag goes on outside the picture.
          try {
            el.setPointerCapture(event.pointerId);
          } catch {
            // The pointer is gone already.
          }
        }
        if (press.moved) {
          const byYaw = (event.clientX - press.x) / globe;
          const byPitch = (event.clientY - press.y) / globe;
          const took = Math.max(0.008, (event.timeStamp - press.at) / 1000);
          yaw += byYaw;
          pitch = clamp(pitch + byPitch, -TILT, TILT);
          rest = clamp(pitch, -0.9, 0.9);
          glideYaw = clamp(lerp(glideYaw, byYaw / took, 0.5), -4, 4);
          glidePitch = clamp(lerp(glidePitch, byPitch / took, 0.5), -4, 4);
          press.x = event.clientX;
          press.y = event.clientY;
          press.at = event.timeStamp;
          hover = null;
          el.style.cursor = "grabbing";
          if (still) paint(performance.now());
          return;
        }
      }
      const found = find(overX, overY);
      const changed = !same(found, hover);
      hover = found;
      el.style.cursor = hover ? "pointer" : canTurn() ? "grab" : "";
      if (still && changed) paint(performance.now());
    };
    const up = (event: PointerEvent) => {
      if (!press || press.id !== event.pointerId) return;
      if (press.moved) {
        swallow = event.type === "pointerup";
        // Held still before letting go: it stays where it was put.
        if (still || event.timeStamp - press.at > 90) glideYaw = glidePitch = 0;
        el.style.cursor = canTurn() ? "grab" : "";
      }
      press = null;
      // A finger that lifts rests on nothing.
      if (event.pointerType !== "mouse") leave();
    };
    const leave = () => {
      over = false;
      if (!hover) return;
      hover = null;
      if (still) paint(performance.now());
    };
    if (clickable) {
      // A finger on the picture turns the globe; it does not scroll the page.
      el.style.touchAction = "none";
      el.addEventListener("click", click);
      el.addEventListener("pointerdown", down);
      el.addEventListener("pointermove", move);
      el.addEventListener("pointerup", up);
      el.addEventListener("pointercancel", up);
      el.addEventListener("pointerleave", leave);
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
      window.clearTimeout(later);
      resized.disconnect();
      el.removeEventListener("click", click);
      el.removeEventListener("pointerdown", down);
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", up);
      el.removeEventListener("pointerleave", leave);
    };
  }, [clickable]);

  return <canvas ref={canvas} className={className} aria-hidden="true" />;
}
