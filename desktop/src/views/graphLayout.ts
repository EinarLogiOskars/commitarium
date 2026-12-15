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
}

export interface GraphColumn {
  nodes: GraphInput[];
  /** The phase this column opens, when it starts one. */
  opens?: number;
}

export interface GraphEdge {
  from: string;
  to: string;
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

/** The tree's rows, bottom first: a work order's row is one above the
 * highest of what it builds on, and work that builds on nothing is on the
 * first. Within a row, the plan's order: P0 work on the left. */
export function graphRows(nodes: GraphInput[]): GraphColumn[] {
  const ids = new Set(nodes.map((n) => n.id));
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const depth = new Map<string, number>();
  const depthOf = (node: GraphInput, seen: Set<string>): number => {
    const known = depth.get(node.id);
    if (known !== undefined) return known;
    // Work that builds on itself in a loop stops at the loop.
    if (seen.has(node.id)) return -1;
    const next = new Set(seen).add(node.id);
    const below = buildsOn(node, ids).map((id) => depthOf(byId.get(id)!, next));
    const at = Math.max(-1, ...below) + 1;
    depth.set(node.id, at);
    return at;
  };
  const rows: GraphInput[][] = [];
  for (const node of nodes) {
    const at = depthOf(node, new Set());
    while (rows.length <= at) rows.push([]);
    rows[at].push(node);
  }
  return rows
    .filter((row) => row.length > 0)
    .map((row) => ({
      nodes: [...row].sort((a, b) => {
        const [pa, ia] = planPlace(a);
        const [pb, ib] = planPlace(b);
        return (
          pa - pb ||
          ia - ib ||
          (a.start ?? Infinity) - (b.start ?? Infinity) ||
          a.id.localeCompare(b.id)
        );
      }),
    }));
}

/** A line runs from each work order to what builds on it, and only there. */
export function graphEdges(columns: GraphColumn[]): GraphEdge[] {
  const nodes = columns.flatMap((c) => c.nodes);
  const ids = new Set(nodes.map((n) => n.id));
  return nodes.flatMap((node) => buildsOn(node, ids).map((from) => ({ from, to: node.id })));
}

export const ZOOMS = [25, 50, 75, 100] as const;
export type Zoom = (typeof ZOOMS)[number];

const CARD_WIDTH = 340;
const CARD_HEIGHT = 128;
const GAP_X = 72;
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

/** One line's way across one gap between rows. */
export interface Run {
  fromX: number;
  toX: number;
  turn: number;
}

/** Where a line that skips rows passes one of them. */
export interface LanePoint {
  id: string;
  x: number;
  /** The top of the row it passes. */
  y: number;
}

export interface GraphLayout {
  nodes: PlacedNode[];
  /** For a line that skips rows, by "from>to", where it passes each row
   * between, from the lower row up. */
  lanes: Map<string, LanePoint[]>;
  /** Each line's run across one gap, by "lower>upper" (a card's or lane's
   * ID): where it leaves the lower, where it enters the upper, and the height
   * it turns at, each its own, so no two lines merge. */
  runs: Map<string, Run>;
  phases: PlacedPhase[];
  cardWidth: number;
  cardHeight: number;
  gapY: number;
  width: number;
  height: number;
}

/** How many times the rows are reordered, up and down, to untangle lines. */
const SWEEPS = 4;
/** The room between two lines' turns in a gap, at full size. */
const TRACK = 20;
/** The room between two lines leaving or entering a card, at full size. */
const PORT = 24;
/** A gap grows for at most this many turns; more share its room. */
const MAX_TRACKS = 8;
/** A line that moves less than this sideways across a gap counts as
 * straight. */
const STRAIGHT = 2;

/** The newest work sits on top and the graph grows upwards, row by row, each
 * centred. A line that skips rows gets a lane of its own in each row it
 * passes, and each row is ordered beside what it connects to, so lines
 * cross as little as they can (a layered drawing). A phase opens with a line
 * under its first row. Sizes follow the zoom, rather than scaling the page,
 * so text stays sharp and a card can show less as it shrinks. */
export function graphLayout(columns: GraphColumn[], zoom: Zoom): GraphLayout {
  const scale = zoom / 100;
  const cardWidth = CARD_WIDTH * scale;
  const cardHeight = Math.max(CARD_HEIGHT * scale, 18);
  const gapX = GAP_X * scale;
  const gapY = GAP_Y * scale;
  const laneWidth = gapX / 2;

  const rowOf = new Map<string, number>();
  columns.forEach((column, r) => column.nodes.forEach((n) => rowOf.set(n.id, r)));
  const rows: { id: string; lane: boolean }[][] = columns.map((c) =>
    c.nodes.map((n) => ({ id: n.id, lane: false })),
  );
  const above = new Map<string, string[]>();
  const below = new Map<string, string[]>();
  const link = (lower: string, upper: string) => {
    above.set(lower, [...(above.get(lower) ?? []), upper]);
    below.set(upper, [...(below.get(upper) ?? []), lower]);
  };
  const laneIds = new Map<string, { id: string; row: number }[]>();
  for (const edge of graphEdges(columns)) {
    const from = rowOf.get(edge.from)!;
    const to = rowOf.get(edge.to)!;
    if (to <= from) continue;
    const passes: { id: string; row: number }[] = [];
    for (let row = from + 1; row < to; row++) {
      const id = `lane:${edge.from}>${edge.to}:${row}`;
      rows[row].push({ id, lane: true });
      passes.push({ id, row });
    }
    const chain = [edge.from, ...passes.map((p) => p.id), edge.to];
    chain.slice(1).forEach((id, i) => link(chain[i], id));
    if (passes.length) laneIds.set(`${edge.from}>${edge.to}`, passes);
  }

  const centres = (row: { id: string; lane: boolean }[]) => {
    const widths = row.map((item) => (item.lane ? laneWidth : cardWidth));
    const used = widths.reduce((a, b) => a + b, 0) + Math.max(row.length - 1, 0) * gapX;
    const at = new Map<string, number>();
    let x = -used / 2;
    row.forEach((item, i) => {
      at.set(item.id, x + widths[i] / 2);
      x += widths[i] + gapX;
    });
    return { at, used };
  };
  const reorder = (r: number, by: Map<string, string[]>, other: number) => {
    const theirs = centres(rows[other]).at;
    const mine = centres(rows[r]).at;
    const weight = (id: string) => {
      const next = (by.get(id) ?? []).flatMap((n) => (theirs.has(n) ? [theirs.get(n)!] : []));
      return next.length ? next.reduce((a, b) => a + b, 0) / next.length : mine.get(id)!;
    };
    const order = rows[r].map((item, i) => ({ item, i, w: weight(item.id) }));
    order.sort((a, b) => a.w - b.w || a.i - b.i);
    rows[r] = order.map((o) => o.item);
  };
  for (let sweep = 0; sweep < SWEEPS; sweep++) {
    for (let r = 1; r < rows.length; r++) reorder(r, below, r - 1);
    for (let r = rows.length - 2; r >= 0; r--) reorder(r, above, r + 1);
  }

  const width = Math.max(cardWidth, ...rows.map((row) => centres(row).used));
  const byId = new Map(columns.flatMap((c) => c.nodes.map((n) => [n.id, n] as const)));
  const nodes: PlacedNode[] = [];
  const phases: PlacedPhase[] = [];
  const laneAt = new Map<string, LanePoint>();
  const runs = new Map<string, Run>();
  // Each line leaves a card at its own point along the top and enters one at
  // its own along the bottom, in the order of where it goes, and turns at
  // its own height in the gap, which grows to fit them all.
  const centreOf = new Map<string, number>();
  rows.forEach((row) => {
    const { at } = centres(row);
    row.forEach((item) => centreOf.set(item.id, width / 2 + at.get(item.id)!));
  });
  const isLane = new Set(rows.flatMap((row) => row.filter((i) => i.lane).map((i) => i.id)));
  const port = (id: string, others: string[], other: string) => {
    if (isLane.has(id) || others.length < 2) return centreOf.get(id)!;
    const sorted = [...others].sort((a, b) => centreOf.get(a)! - centreOf.get(b)!);
    const step = Math.min(PORT * scale, (cardWidth * 0.8) / (others.length - 1));
    return centreOf.get(id)! + (sorted.indexOf(other) - (others.length - 1) / 2) * step;
  };
  const crossed = new Map<number, ReturnType<typeof crossingOf>>();
  const crossing = (r: number) => {
    if (!crossed.has(r)) crossed.set(r, crossingOf(r));
    return crossed.get(r)!;
  };
  const crossingOf = (r: number) =>
    r < 0
      ? []
      : rows[r]
          .flatMap((item) => (above.get(item.id) ?? []).map((upper) => ({ lower: item.id, upper })))
          .map((pair) => ({
            ...pair,
            fromX: port(pair.lower, above.get(pair.lower)!, pair.upper),
            toX: port(pair.upper, below.get(pair.upper)!, pair.lower),
          }))
          // Lines going right turn higher the further left they start, lines
          // going left the further right, so turns cross no other line's
          // rise; straight ones need no turn.
          .sort((a, b) => order(a) - order(b));
  const order = (line: { fromX: number; toX: number }) => {
    const span = 1e6;
    if (line.toX > line.fromX + STRAIGHT) return line.fromX;
    if (line.toX < line.fromX - STRAIGHT) return 2 * span - line.fromX;
    return span;
  };
  const turning = (r: number) =>
    crossing(r).filter((line) => Math.abs(line.toX - line.fromX) > STRAIGHT);
  const gapAbove = (r: number) =>
    Math.max(gapY, (Math.min(turning(r).length, MAX_TRACKS) + 1) * TRACK * scale);
  let y = 0;
  for (let r = rows.length - 1; r >= 0; r--) {
    const { at } = centres(rows[r]);
    for (const item of rows[r]) {
      const x = width / 2 + at.get(item.id)!;
      if (item.lane) laneAt.set(item.id, { id: item.id, x, y });
      else nodes.push({ node: byId.get(item.id)!, x: x - cardWidth / 2, y });
    }
    y += cardHeight;
    const gap = r > 0 ? gapAbove(r - 1) : gapY;
    if (r > 0) {
      const lines = turning(r - 1);
      for (const line of crossing(r - 1)) {
        const i = lines.indexOf(line);
        runs.set(`${line.lower}>${line.upper}`, {
          fromX: line.fromX,
          toX: line.toX,
          turn: i < 0 ? y + gap / 2 : y + (gap * (i + 1)) / (lines.length + 1),
        });
      }
    }
    y += gap;
    const opens = columns[r].opens;
    if (opens !== undefined) {
      phases.push({ phase: opens, y });
      y += gapY;
    }
  }
  const lanes = new Map(
    [...laneIds].map(([key, passes]) => [key, passes.map((p) => laneAt.get(p.id)!)] as const),
  );
  return {
    nodes,
    lanes,
    runs,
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

/** The line from a card's top up to a newer card's bottom. Across a phase line
 * the lines gather under it, cross it as one up the middle, and spread again
 * above it. */
export function edgePath(from: PlacedNode, to: PlacedNode, layout: GraphLayout): string {
  const startX = from.x + layout.cardWidth / 2;
  const startY = from.y;
  const endX = to.x + layout.cardWidth / 2;
  const endY = to.y + layout.cardHeight;
  const upper = endY + layout.gapY / 2;
  const lanes = layout.lanes.get(`${from.node.id}>${to.node.id}`) ?? [];
  const stations = [from.node.id, ...lanes.map((lane) => lane.id), to.node.id];
  const first = layout.runs.get(`${stations[0]}>${stations[1]}`);
  if (first) {
    // Across each gap on its own run, and straight up through its own lane
    // in each row it passes.
    const points: [number, number][] = [[first.fromX, startY]];
    stations.slice(1).forEach((upper, i) => {
      const run = layout.runs.get(`${stations[i]}>${upper}`)!;
      const lane = lanes[i];
      points.push([run.fromX, run.turn], [run.toX, run.turn]);
      points.push([run.toX, lane ? lane.y : endY]);
    });
    return roundedLine(points);
  }
  if (startY - endY <= layout.gapY * 1.5) {
    return roundedLine([
      [startX, startY],
      [startX, upper],
      [endX, upper],
      [endX, endY],
    ]);
  }
  const lower = startY - layout.gapY / 2;
  const middle = layout.width / 2;
  return roundedLine([
    [startX, startY],
    [startX, lower],
    [middle, lower],
    [middle, upper],
    [endX, upper],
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
