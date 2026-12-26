// The project's work as a tech tree (TECH_TREE_PLAN.md, T2): each work order
// sits a row above the work it builds on, and a line means "needs that
// first", nothing else. The replay grows the tree row by row, from its roots.

export type GraphStatus = "done" | "running" | "waiting" | "idle" | "queued";

export interface GraphInput {
  id: string;
  title: string;
  status: GraphStatus;
  /** When its first run started; absent until it does. */
  start?: number;
  /** When its last run ended; absent until it does. */
  end?: number;
  /** The vision phase it delivers, if any. */
  phase?: number;
  /** Its place in the plan, as P3.2. */
  label?: string;
  /** The work order it waits for. */
  after?: string;
  /** The work orders it builds on. */
  buildsOn?: string[];
  /** The card for what was there before any work order: no work order. */
  root?: boolean;
}

/** The ID of the card an imported project's work grows from. */
export const BEFORE = "before-commitarium";

/** The work of a project that arrived with code already written, growing
 * from one "Before Commitarium" card: all that builds on no other work
 * order here builds on it. */
export function withBefore(nodes: GraphInput[]): GraphInput[] {
  if (nodes.length === 0) return nodes;
  const ids = new Set(nodes.map((n) => n.id));
  return [
    { id: BEFORE, title: "Before Commitarium", status: "done", root: true },
    ...nodes.map((node) =>
      buildsOn(node, ids).length > 0 ? node : { ...node, buildsOn: [BEFORE] },
    ),
  ];
}

export interface GraphColumn {
  nodes: GraphInput[];
  /** The phase this column opens, when it starts one. */
  opens?: number;
}

export interface GraphEdge {
  from: string;
  to: string;
  /** A dotted line: work it also waits for, drawn only while it waits. */
  waits?: boolean;
}

/** Work that ran at the same time shares a column: a work order joins the
 * column when it started before all of that column's work had ended. Work yet
 * to start follows the work it waits for, or the last column. */
export function graphColumns(nodes: GraphInput[]): GraphColumn[] {
  const started = nodes
    .filter((n) => n.start !== undefined)
    .sort((a, b) => a.start! - b.start! || a.id.localeCompare(b.id));
  const columns: GraphInput[][] = [];
  let openUntil = -Infinity;
  for (const node of started) {
    const end = node.end ?? Infinity;
    if (columns.length > 0 && node.start! < openUntil) {
      columns[columns.length - 1].push(node);
      openUntil = Math.min(openUntil, end);
    } else {
      columns.push([node]);
      openUntil = end;
    }
  }

  const columnOf = new Map<string, number>();
  columns.forEach((column, i) => column.forEach((n) => columnOf.set(n.id, i)));
  const waiting = nodes.filter((n) => n.start === undefined);
  const firstFree = columns.length;
  // A column with work still running is still open: what waits joins it.
  const open = (at: number) => at < firstFree && columns[at].some((n) => n.end === undefined);
  // A queued chain unrolls in order, whichever way the list had it. Work
  // waiting on running work joins the column after it while that one is
  // still open, so it stays beside its own phase rather than above the
  // phases that started meanwhile.
  const place = (node: GraphInput, seen: Set<string>): number => {
    const known = columnOf.get(node.id);
    if (known !== undefined) return known;
    const follows = node.after ? nodes.find((n) => n.id === node.after) : undefined;
    const next =
      follows && !seen.has(follows.id) ? place(follows, new Set(seen).add(node.id)) + 1 : firstFree;
    const at = open(next) ? next : Math.max(next, firstFree);
    columnOf.set(node.id, at);
    return at;
  };
  for (const node of waiting) {
    const at = place(node, new Set());
    while (columns.length <= at) columns.push([]);
    columns[at].push(node);
  }

  // Work of two phases that ran together splits into a row per phase, the
  // earlier phase first, so each phase keeps its own line.
  const split = columns.flatMap((column) => {
    const byPhase = new Map<number, GraphInput[]>();
    for (const n of column) {
      const phase = n.phase ?? -Infinity;
      byPhase.set(phase, [...(byPhase.get(phase) ?? []), n]);
    }
    return [...byPhase.entries()].sort(([a], [b]) => a - b).map(([, nodes]) => nodes);
  });

  // A phase opens once, when the work first reaches it. Work from an earlier
  // phase done later stays where it ran, and its label says where it belongs.
  const result: GraphColumn[] = [];
  let reached = -Infinity;
  for (const column of split.filter((c) => c.length > 0)) {
    const phases = column.flatMap((n) => (n.phase === undefined ? [] : [n.phase]));
    const highest = phases.length ? Math.max(...phases) : undefined;
    const opens = highest !== undefined && highest > reached ? highest : undefined;
    if (opens !== undefined) reached = opens;
    result.push({ nodes: column, opens });
  }
  return result;
}

/** What a work order builds on among `ids`: its builds_on, and what it
 * waits for. */
function buildsOn(node: GraphInput, ids: Set<string>): string[] {
  const named = [...(node.buildsOn ?? []), ...(node.after ? [node.after] : [])];
  return [...new Set(named)].filter((id) => id !== node.id && ids.has(id));
}

/** Its place in the plan, P3.2, as numbers to sort by; work outside the plan
 * goes last. */
function planPlace(node: GraphInput): [number, number] {
  const match = /^P(\d+)\.(\d+)$/.exec(node.label ?? "");
  if (match) return [Number(match[1]), Number(match[2])];
  return [node.phase ?? Infinity, Infinity];
}

/** The one work order each is drawn on, by ID: the first it builds on
 * (Mayka names the best fitting first), unless that would make a loop. */
export function graphParents(nodes: GraphInput[]): Map<string, string> {
  const ids = new Set(nodes.map((n) => n.id));
  const parents = new Map<string, string>();
  const reaches = (from: string, target: string) => {
    for (let at: string | undefined = from, steps = 0; at && steps <= nodes.length; steps++) {
      if (at === target) return true;
      at = parents.get(at);
    }
    return false;
  };
  // One fixed order, whatever order the nodes come in, so a loop breaks the
  // same way for the rows, the lines and the places.
  for (const node of [...nodes].sort(byPlan)) {
    const parent = buildsOn(node, ids).find((id) => !reaches(id, node.id));
    if (parent) parents.set(node.id, parent);
  }
  return parents;
}

/** The tree's rows, bottom first: a work order sits a row above the one it
 * is drawn on, and work that builds on nothing is on the first. Within a
 * row, the plan's order: P0 work on the left. */
export function graphRows(nodes: GraphInput[]): GraphColumn[] {
  const parents = graphParents(nodes);
  const depth = new Map<string, number>();
  const depthOf = (id: string, steps = 0): number => {
    const known = depth.get(id);
    if (known !== undefined) return known;
    const parent = parents.get(id);
    const at = parent && steps <= nodes.length ? depthOf(parent, steps + 1) + 1 : 0;
    depth.set(id, at);
    return at;
  };
  const rows: GraphInput[][] = [];
  for (const node of nodes) {
    const at = depthOf(node.id);
    while (rows.length <= at) rows.push([]);
    rows[at].push(node);
  }
  return rows.filter((row) => row.length > 0).map((row) => ({ nodes: [...row].sort(byPlan) }));
}

function byPlan(a: GraphInput, b: GraphInput): number {
  const [pa, ia] = planPlace(a);
  const [pb, ib] = planPlace(b);
  return (
    pa - pb || ia - ib || (a.start ?? Infinity) - (b.start ?? Infinity) || a.id.localeCompare(b.id)
  );
}

/** Not started yet: what it waits for still matters. */
const waiting = (node: GraphInput) => node.start === undefined && node.status !== "done";

/** A full line from each work order to what is drawn on it; a dotted one to
 * a work order from anything else it waits for, while it waits and that work
 * is not done. */
export function graphEdges(columns: GraphColumn[]): GraphEdge[] {
  const nodes = columns.flatMap((c) => c.nodes);
  const ids = new Set(nodes.map((n) => n.id));
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const parents = graphParents(nodes);
  return nodes.flatMap((node) => {
    const parent = parents.get(node.id);
    const builds: GraphEdge[] = parent ? [{ from: parent, to: node.id }] : [];
    const waits = waiting(node)
      ? buildsOn(node, ids)
          .filter((id) => id !== parent && byId.get(id)?.status !== "done")
          .map((from) => ({ from, to: node.id, waits: true }))
      : [];
    return [...builds, ...waits];
  });
}

export const ZOOMS = [25, 50, 75, 100] as const;
export type Zoom = (typeof ZOOMS)[number];

const CARD_WIDTH = 340;
const CARD_HEIGHT = 128;
const GAP_X = 48;
const GAP_Y = 72;
/** The cards' corner radius, which the lines between them turn on too. */
const RADIUS = 6;

export interface PlacedNode {
  node: GraphInput;
  x: number;
  y: number;
}

export interface PlacedPhase {
  phase: number;
  /** The line under the phase's first work. */
  y: number;
}

export interface GraphLayout {
  nodes: PlacedNode[];
  phases: PlacedPhase[];
  cardWidth: number;
  cardHeight: number;
  gapY: number;
  width: number;
  height: number;
}

/** Each card's place across, in card widths: every work order centred over
 * the work drawn on it, and branches packed as close as they go without
 * touching on any row (a tidy tree). */
function treeSlots(columns: GraphColumn[]): Map<string, number> {
  const nodes = columns.flatMap((c) => c.nodes);
  const parents = graphParents(nodes);
  const rowOf = new Map<string, number>();
  columns.forEach((column, r) => column.nodes.forEach((n) => rowOf.set(n.id, r)));
  const children = new Map<string, string[]>();
  const roots: string[] = [];
  for (const column of columns) {
    for (const node of column.nodes) {
      const parent = parents.get(node.id);
      if (parent && rowOf.has(parent)) {
        children.set(parent, [...(children.get(parent) ?? []), node.id]);
      } else roots.push(node.id);
    }
  }
  type Shape = { at: Map<string, number>; edge: Map<number, [number, number]> };
  const pack = (shapes: Shape[]): Shape => {
    const at = new Map<string, number>();
    const edge = new Map<number, [number, number]>();
    for (const shape of shapes) {
      let shift = 0;
      if (at.size > 0) {
        shift = -Infinity;
        for (const [row, [low]] of shape.edge) {
          const placed = edge.get(row);
          if (placed) shift = Math.max(shift, placed[1] + 1 - low);
        }
        if (shift === -Infinity)
          shift = Math.max(...[...edge.values()].map(([, high]) => high)) + 1;
      }
      for (const [id, x] of shape.at) at.set(id, x + shift);
      for (const [row, [low, high]] of shape.edge) {
        const placed = edge.get(row);
        edge.set(
          row,
          placed
            ? [Math.min(placed[0], low + shift), Math.max(placed[1], high + shift)]
            : [low + shift, high + shift],
        );
      }
    }
    return { at, edge };
  };
  const shapeOf = (id: string, steps = 0): Shape => {
    const kids = steps > nodes.length ? [] : (children.get(id) ?? []);
    const below = pack(kids.map((kid) => shapeOf(kid, steps + 1)));
    const centre = kids.length
      ? (below.at.get(kids[0])! + below.at.get(kids[kids.length - 1])!) / 2
      : 0;
    const at = new Map([...below.at].map(([k, x]) => [k, x - centre] as const));
    at.set(id, 0);
    const edge = new Map(
      [...below.edge].map(
        ([row, [low, high]]) => [row, [low - centre, high - centre] as [number, number]] as const,
      ),
    );
    const row = rowOf.get(id)!;
    const own = edge.get(row);
    edge.set(row, own ? [Math.min(own[0], 0), Math.max(own[1], 0)] : [0, 0]);
    return { at, edge };
  };
  const all = pack(roots.map((root) => shapeOf(root)));
  const least = Math.min(0, ...all.at.values());
  return new Map([...all.at].map(([id, x]) => [id, x - least] as const));
}

/** The newest work sits on top and the graph grows upwards as a tree: each
 * work order over the work it is drawn on, widening where work branches
 * and narrowing where a branch ends. A phase opens with a line under its
 * first row. Sizes follow the zoom, rather than scaling the page, so text
 * stays sharp and a card can show less as it shrinks. */
export function graphLayout(columns: GraphColumn[], zoom: Zoom): GraphLayout {
  const scale = zoom / 100;
  const cardWidth = CARD_WIDTH * scale;
  const cardHeight = Math.max(CARD_HEIGHT * scale, 18);
  const gapX = GAP_X * scale;
  const gapY = GAP_Y * scale;
  const slots = treeSlots(columns);
  const across = Math.max(0, ...slots.values());
  const width = across * (cardWidth + gapX) + cardWidth;
  const nodes: PlacedNode[] = [];
  const phases: PlacedPhase[] = [];
  let y = 0;
  for (const row of [...columns].reverse()) {
    for (const node of row.nodes) {
      nodes.push({ node, x: slots.get(node.id)! * (cardWidth + gapX), y });
    }
    y += cardHeight + gapY;
    if (row.opens !== undefined) {
      phases.push({ phase: row.opens, y });
      y += gapY;
    }
  }
  return {
    nodes,
    phases,
    cardWidth,
    cardHeight,
    gapY,
    width,
    height: Math.max(y - gapY, cardHeight),
  };
}

/** Corners as round as the cards' on a line of straight runs. */
function roundedLine(points: [number, number][]): string {
  const line = points.filter(([x, y], i) => {
    const [px, py] = points[i - 1] ?? [NaN, NaN];
    return x !== px || y !== py;
  });
  const turns = line.filter(([x, y], i) => {
    const before = line[i - 1];
    const after = line[i + 1];
    if (!before || !after) return true;
    return !((before[0] === x && x === after[0]) || (before[1] === y && y === after[1]));
  });
  let path = `M${turns[0][0]} ${turns[0][1]}`;
  for (let i = 1; i < turns.length; i++) {
    const [x, y] = turns[i];
    const [px, py] = turns[i - 1];
    const next = turns[i + 1];
    if (!next) {
      path += `L${x} ${y}`;
      break;
    }
    const inLength = Math.hypot(x - px, y - py);
    const outLength = Math.hypot(next[0] - x, next[1] - y);
    const r = Math.min(RADIUS, inLength / 2, outLength / 2);
    const inX = Math.sign(x - px);
    const inY = Math.sign(y - py);
    const outX = Math.sign(next[0] - x);
    const outY = Math.sign(next[1] - y);
    const sweep = inX * outY - inY * outX > 0 ? 1 : 0;
    path += `L${x - inX * r} ${y - inY * r}A${r} ${r} 0 0 ${sweep} ${x + outX * r} ${y + outY * r}`;
  }
  return path;
}

/** The line from a card's top up to the bottom of a card drawn on it,
 * turning halfway across the gap, so a card's branches leave it together. A
 * dotted line, to work that also waits for it, turns nearer the waiting
 * card and enters it off-centre, apart from the full lines. */
export function edgePath(
  from: PlacedNode,
  to: PlacedNode,
  layout: GraphLayout,
  waits = false,
): string {
  const startX = from.x + layout.cardWidth / 2;
  const endX = to.x + layout.cardWidth / 2 + (waits ? layout.cardWidth / 4 : 0);
  if (from.y <= to.y) {
    // What it waits for sits level with it or above: down into its top.
    const turn = to.y - layout.gapY / 4;
    return roundedLine([
      [startX, from.y + layout.cardHeight],
      [startX, turn],
      [endX, turn],
      [endX, to.y],
    ]);
  }
  const endY = to.y + layout.cardHeight;
  const turn = endY + layout.gapY * (waits ? 0.25 : 0.5);
  return roundedLine([
    [startX, from.y],
    [startX, turn],
    [endX, turn],
    [endX, endY],
  ]);
}

/** The card's border as two lines from its bottom middle, around each side to
 * its top middle, where they meet. */
export function cardOutline(card: PlacedNode, layout: GraphLayout): [string, string] {
  const left = card.x;
  const right = card.x + layout.cardWidth;
  const top = card.y;
  const bottom = card.y + layout.cardHeight;
  const middle = card.x + layout.cardWidth / 2;
  const r = RADIUS;
  return [
    `M${middle} ${bottom}H${left + r}A${r} ${r} 0 0 1 ${left} ${bottom - r}` +
      `V${top + r}A${r} ${r} 0 0 1 ${left + r} ${top}H${middle}`,
    `M${middle} ${bottom}H${right - r}A${r} ${r} 0 0 0 ${right} ${bottom - r}` +
      `V${top + r}A${r} ${r} 0 0 0 ${right - r} ${top}H${middle}`,
  ];
}

/** How long a card takes to draw in: its line, then its border. */
export const DRAW_MS = 960;
/** How long its text then takes to fade in. */
export const TEXT_MS = 290;
const FINISH_MS = DRAW_MS + TEXT_MS;
/** How far above the middle of the view the newest row may get, as a share of
 * the view's height. */
const VIEW_REACH = 0.35;
/** How long a whole-project replay may take, however long the project. */
const REPLAY_MS = 8400;

/** When each of `ids` starts drawing in, oldest row first: a row starts as the
 * one before it closes, so a chain builds in one movement. */
export function entranceDelays(columns: GraphColumn[], ids: Set<string>): Map<string, number> {
  const rows = columns
    .map((column) => column.nodes.filter((n) => ids.has(n.id)))
    .filter((row) => row.length > 0);
  const step = Math.min(DRAW_MS, REPLAY_MS / Math.max(rows.length, 1));
  const delays = new Map<string, number>();
  rows.forEach((row, i) => row.forEach((n) => delays.set(n.id, i * step)));
  return delays;
}

/** One stop of a replay's scroll: at this time, this height in the middle. */
export interface ScrollStop {
  at: number;
  y: number;
}

/** The replay's path. The middle of the view reaches a row only once that row
 * has finished drawing, so whatever is still drawing sits above it, however
 * quickly the rows come. In a short window the view keeps up enough for the
 * newest row to stay in sight. */
export function replayPath(
  layout: GraphLayout,
  delays: Map<string, number>,
  viewHeight: number,
): ScrollStop[] {
  const rows = new Map<number, number>();
  for (const card of layout.nodes) {
    const delay = delays.get(card.node.id);
    if (delay !== undefined) rows.set(delay, card.y + layout.cardHeight / 2);
  }
  const ordered = [...rows].sort(([a], [b]) => a - b);
  if (ordered.length === 0) return [];
  const finished = ordered.map(([at, y]) => ({ at: at + FINISH_MS, y }));
  const reach = viewHeight * VIEW_REACH;
  const stops = ordered.map(([at, y]) => ({
    at,
    y: Math.min(replayPosition(finished, at), y + reach),
  }));
  return [...stops, finished[finished.length - 1]];
}

/** Where a replay's scroll is at a moment, moving steadily between stops. */
export function replayPosition(stops: ScrollStop[], time: number): number {
  const next = stops.findIndex((stop) => stop.at >= time);
  if (next <= 0) return stops[next === 0 ? 0 : stops.length - 1]?.y ?? 0;
  const from = stops[next - 1];
  const to = stops[next];
  return from.y + ((to.y - from.y) * (time - from.at)) / (to.at - from.at);
}
