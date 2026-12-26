import { describe, expect, it } from "vitest";
import {
  cardOutline,
  edgePath,
  entranceDelays,
  graphColumns,
  graphEdges,
  graphLayout,
  graphRows,
  replayPath,
  replayPosition,
  withBefore,
  BEFORE,
  type GraphInput,
} from "./graphLayout";

const node = (id: string, fields: Partial<GraphInput> = {}): GraphInput => ({
  id,
  title: id,
  status: "done",
  ...fields,
});
const ids = (nodes: { nodes: GraphInput[] }[]) => nodes.map((c) => c.nodes.map((n) => n.id));

describe("graphColumns", () => {
  it("shares a column only between work that ran at the same time", () => {
    const columns = graphColumns([
      node("a", { start: 0, end: 10 }),
      node("b", { start: 20, end: 40 }),
      node("c", { start: 21, end: 30 }),
      node("d", { start: 22, end: 50 }),
      node("e", { start: 35, end: 60 }),
    ]);
    expect(ids(columns)).toEqual([["a"], ["b", "c", "d"], ["e"]]);
  });

  it("keeps running work open and puts what's left after it", () => {
    const columns = graphColumns([
      node("a", { start: 0, status: "running" }),
      node("b", { start: 1, status: "running" }),
      node("next", { status: "queued", after: "c" }),
      node("c", { status: "queued", after: "a" }),
      node("other", { status: "queued" }),
    ]);
    expect(ids(columns)).toEqual([["a", "b"], ["c", "other"], ["next"]]);
  });

  it("keeps queued work in its phase while later phases still run", () => {
    const columns = graphColumns([
      node("p0.1", { start: 0, end: 5, phase: 0 }),
      node("p0.2", { start: 1, status: "running", phase: 0 }),
      node("p1.1", { start: 6, status: "running", phase: 1 }),
      node("p0.3", { status: "queued", phase: 0, after: "p0.2" }),
    ]);
    expect(ids(columns)).toEqual([["p0.1", "p0.2"], ["p0.3"], ["p1.1"]]);
    expect(columns.map((c) => c.opens)).toEqual([0, undefined, 1]);
  });

  it("survives work that waits for itself in a loop", () => {
    const columns = graphColumns([
      node("a", { status: "queued", after: "b" }),
      node("b", { status: "queued", after: "a" }),
    ]);
    expect(columns.flatMap((c) => c.nodes)).toHaveLength(2);
  });

  it("opens a phase where the work moves on to it", () => {
    const columns = graphColumns([
      node("a", { start: 0, end: 1, phase: 0 }),
      node("b", { start: 2, end: 3, phase: 0 }),
      node("c", { start: 4, end: 5 }),
      node("d", { start: 6, end: 7, phase: 1 }),
    ]);
    expect(columns.map((c) => c.opens)).toEqual([0, undefined, undefined, 1]);
  });
});

describe("phases", () => {
  it("open once, even when earlier work comes back later", () => {
    const columns = graphColumns([
      node("a", { start: 0, end: 1, phase: 0 }),
      node("b", { start: 2, end: 3, phase: 1 }),
      node("c", { start: 4, end: 5, phase: 0 }),
      node("d", { start: 6, end: 7, phase: 1 }),
      node("e", { start: 8, end: 9, phase: 2 }),
    ]);
    expect(columns.map((c) => c.opens)).toEqual([0, 1, undefined, undefined, 2]);
  });

  it("split work of two phases that ran together into a row each", () => {
    const columns = graphColumns([
      node("a", { start: 0, end: 5, phase: 0 }),
      node("b", { start: 1, end: 5, phase: 1 }),
      node("c", { start: 2, end: 5, phase: 0 }),
    ]);
    expect(columns.map((c) => c.nodes.map((n) => n.id))).toEqual([["a", "c"], ["b"]]);
    expect(columns.map((c) => c.opens)).toEqual([0, 1]);
  });
});

describe("graphRows", () => {
  it("puts a work order one row above the highest of what it builds on", () => {
    // A diamond: B and C build on A, D on both.
    const rows = graphRows([
      node("d", { buildsOn: ["b", "c"] }),
      node("c", { buildsOn: ["a"] }),
      node("b", { buildsOn: ["a"] }),
      node("a"),
    ]);
    expect(ids(rows)).toEqual([["a"], ["b", "c"], ["d"]]);
    expect(rows.every((row) => row.opens === undefined)).toBe(true);
  });

  it("keeps work that builds on nothing on the first row, in the plan's order", () => {
    const rows = graphRows([
      node("late", { label: "P1.1", phase: 1 }),
      node("manual", { label: "Manual" }),
      node("second", { label: "P0.2", phase: 0 }),
      node("first", { label: "P0.1", phase: 0 }),
    ]);
    expect(ids(rows)).toEqual([["first", "second", "late", "manual"]]);
  });

  it("counts what a work order waits for, and ignores work not shown", () => {
    expect(ids(graphRows([node("b", { after: "a", buildsOn: ["gone"] }), node("a")]))).toEqual([
      ["a"],
      ["b"],
    ]);
  });

  it("survives work that builds on itself in a loop", () => {
    const rows = graphRows([node("a", { buildsOn: ["b"] }), node("b", { buildsOn: ["a"] })]);
    expect(rows.flatMap((row) => row.nodes)).toHaveLength(2);
  });
});

describe("graphEdges", () => {
  it("runs a full line only from the first a work order builds on", () => {
    const rows = graphRows([
      node("a"),
      node("b", { buildsOn: ["a"] }),
      node("c", { buildsOn: ["a"] }),
      node("d", { buildsOn: ["b", "c"], after: "b" }),
      node("e"),
    ]);
    expect(graphEdges(rows)).toEqual([
      { from: "a", to: "b" },
      { from: "a", to: "c" },
      { from: "b", to: "d" },
    ]);
  });
});

describe("graphLayout", () => {
  const columns = graphColumns([
    node("a", { start: 0, end: 1, phase: 0 }),
    node("b", { start: 2, end: 9, phase: 1 }),
    node("c", { start: 3, end: 9, phase: 1 }),
    node("d", { start: 10, end: 11 }),
  ]);

  it("draws a phase's line under its first row", () => {
    const layout = graphLayout(columns, 100);
    const y = (id: string) => layout.nodes.find((p) => p.node.id === id)!.y;
    const [p1, p0] = layout.phases;
    expect(p1.phase).toBe(1);
    expect(p1.y).toBeGreaterThan(y("b") + layout.cardHeight);
    expect(p1.y).toBeLessThan(y("a"));
    expect(p0).toMatchObject({ phase: 0 });
    expect(layout.height).toBe(p0.y);
  });

  it("turns a line clear of a phase's line", () => {
    const layout = graphLayout(columns, 100);
    const a = layout.nodes.find((p) => p.node.id === "a")!;
    const b = layout.nodes.find((p) => p.node.id === "b")!;
    const turn = b.y + layout.cardHeight + layout.gapY / 2;
    expect(edgePath(a, b, layout)).toContain(`${turn}`);
    expect(turn).toBeLessThan(layout.phases[0].y);
  });

  it("grows with the zoom", () => {
    expect(graphLayout(columns, 100).height).toBeGreaterThan(graphLayout(columns, 25).height * 3);
  });

  it("turns lines on the cards' radius, or runs them straight", () => {
    const layout = graphLayout(columns, 100);
    const a = layout.nodes.find((p) => p.node.id === "a")!;
    const b = layout.nodes.find((p) => p.node.id === "b")!;
    const c = layout.nodes.find((p) => p.node.id === "c")!;
    expect(edgePath(a, b, layout)).toContain("A6 6");
    expect(edgePath(a, c, layout)).toContain("A6 6");
    expect(edgePath(a, { ...a, y: 0 }, layout)).not.toContain("A");
  });
});

describe("entranceDelays", () => {
  const columns = graphColumns([
    node("a", { start: 0, end: 1 }),
    node("b", { start: 2, end: 9 }),
    node("c", { start: 3, end: 9 }),
    node("d", { start: 10, end: 11 }),
  ]);

  it("runs row by row, oldest first, a row sharing its start", () => {
    const delays = entranceDelays(columns, new Set(["a", "b", "c", "d"]));
    expect(delays.get("a")).toBe(0);
    expect(delays.get("b")).toBe(delays.get("c"));
    expect(delays.get("d")).toBeGreaterThan(delays.get("b")!);
  });

  it("starts at once with only the new work", () => {
    expect(entranceDelays(columns, new Set(["d"])).get("d")).toBe(0);
  });

  it("fits a long project in a few seconds", () => {
    const long = graphColumns(
      Array.from({ length: 100 }, (_, i) => node(`n${i}`, { start: i * 2, end: i * 2 + 1 })),
    );
    const delays = entranceDelays(long, new Set(long.flatMap((c) => c.nodes.map((n) => n.id))));
    expect(Math.max(...delays.values())).toBeLessThanOrEqual(8400);
  });
});

describe("cardOutline", () => {
  it("runs both ways round from the bottom middle to the top middle", () => {
    const columns = graphColumns([node("a", { start: 0, end: 1 })]);
    const layout = graphLayout(columns, 100);
    const [left, right] = cardOutline(layout.nodes[0], layout);
    const middle = layout.nodes[0].x + layout.cardWidth / 2;
    expect(left.startsWith(`M${middle} `)).toBe(true);
    expect(right.startsWith(`M${middle} `)).toBe(true);
    expect(left.endsWith(`H${middle}`)).toBe(true);
    expect(right.endsWith(`H${middle}`)).toBe(true);
  });
});

describe("the replay's scroll", () => {
  const columns = graphColumns(
    Array.from({ length: 20 }, (_, i) => node(`n${i}`, { start: i * 2, end: i * 2 + 1 })),
  );
  const layout = graphLayout(columns, 100);
  const delays = entranceDelays(columns, new Set(layout.nodes.map((p) => p.node.id)));
  const centre = (id: string) =>
    layout.nodes.find((p) => p.node.id === id)!.y + layout.cardHeight / 2;

  it("keeps what's still drawing above the middle", () => {
    const stops = replayPath(layout, delays, 5000);
    for (const card of layout.nodes) {
      const start = delays.get(card.node.id)!;
      const middle = replayPosition(stops, start + 500);
      expect(centre(card.node.id)).toBeLessThanOrEqual(middle + 0.01);
    }
  });

  it("keeps the newest row in sight in a short window", () => {
    const height = 300;
    const stops = replayPath(layout, delays, height);
    const start = delays.get("n10")!;
    expect(replayPosition(stops, start) - centre("n10")).toBeLessThanOrEqual(height * 0.35 + 0.01);
  });

  it("settles on the newest row", () => {
    const stops = replayPath(layout, delays, 900);
    expect(stops[stops.length - 1].y).toBeCloseTo(centre("n19"));
  });

  it("moves steadily between stops and holds at the ends", () => {
    const stops = [
      { at: 0, y: 100 },
      { at: 10, y: 0 },
    ];
    expect(replayPosition(stops, -5)).toBe(100);
    expect(replayPosition(stops, 5)).toBe(50);
    expect(replayPosition(stops, 20)).toBe(0);
    expect(replayPosition([], 5)).toBe(0);
  });
});

describe("the tree", () => {
  // a is the root; b and c are drawn on a; d builds on b and also needs c.
  const nodes = [
    node("a", { status: "done" }),
    node("b", { buildsOn: ["a"], status: "done" }),
    node("c", { buildsOn: ["a"], status: "running" }),
    node("d", { buildsOn: ["b", "c"], status: "waiting" }),
  ];

  it("draws each work order on the first it builds on", () => {
    const rows = graphRows(nodes);
    expect(rows.map((r) => r.nodes.map((n) => n.id))).toEqual([["a"], ["b", "c"], ["d"]]);
  });

  it("puts a card over the work drawn on it", () => {
    const layout = graphLayout(graphRows(nodes), 100);
    const x = (id: string) => layout.nodes.find((p) => p.node.id === id)!.x;
    expect(x("a")).toBeCloseTo((x("b") + x("c")) / 2);
    expect(x("d")).toBeCloseTo(x("b"));
  });

  it("dots what it also waits for, only while it waits", () => {
    expect(graphEdges(graphRows(nodes))).toEqual([
      { from: "a", to: "b" },
      { from: "a", to: "c" },
      { from: "b", to: "d" },
      { from: "c", to: "d", waits: true },
    ]);
    const started = nodes.map((n) => (n.id === "d" ? { ...n, start: 5 } : n));
    expect(graphEdges(graphRows(started)).some((e) => e.waits)).toBe(false);
    const merged = nodes.map((n) => (n.id === "c" ? { ...n, status: "done" as const } : n));
    expect(graphEdges(graphRows(merged)).some((e) => e.waits)).toBe(false);
  });

  it("packs branches without cards touching", () => {
    const wide = [
      node("r"),
      ...["x", "y", "z"].map((id) => node(id, { buildsOn: ["r"] })),
      ...["x1", "x2", "z1", "z2"].map((id) => node(id, { buildsOn: [id[0]] })),
    ];
    const layout = graphLayout(graphRows(wide), 100);
    const byRow = new Map<number, number[]>();
    for (const p of layout.nodes) byRow.set(p.y, [...(byRow.get(p.y) ?? []), p.x]);
    for (const xs of byRow.values()) {
      const sorted = [...xs].sort((a, b) => a - b);
      sorted
        .slice(1)
        .forEach((x, i) => expect(x - sorted[i]).toBeGreaterThanOrEqual(layout.cardWidth));
    }
  });

  it("breaks a loop the same way for rows, lines and places", () => {
    const loop = [
      node("a", { buildsOn: ["c"] }),
      node("b", { buildsOn: ["c"] }),
      node("c", { buildsOn: ["a"] }),
    ];
    const rows = graphRows(loop);
    const layout = graphLayout(rows, 100);
    const rowOf = new Map(rows.flatMap((r, i) => r.nodes.map((n) => [n.id, i] as const)));
    const spots = layout.nodes.map((p) => `${p.x},${p.y}`);
    expect(new Set(spots).size).toBe(spots.length);
    for (const edge of graphEdges(rows).filter((e) => !e.waits)) {
      expect(rowOf.get(edge.to)).toBe(rowOf.get(edge.from)! + 1);
    }
  });

  it("does not loop on work that builds on itself in a circle", () => {
    const loop = [node("p", { buildsOn: ["q"] }), node("q", { buildsOn: ["p"] })];
    expect(graphRows(loop).flatMap((r) => r.nodes)).toHaveLength(2);
    expect(() => graphLayout(graphRows(loop), 100)).not.toThrow();
  });
});

describe("withBefore", () => {
  it("puts an imported project's work on one card for what it came with", () => {
    const nodes = withBefore([
      node("a"),
      node("b", { buildsOn: ["a"] }),
      node("c", { after: "gone" }),
    ]);
    // Only work that builds on nothing here grows from the card.
    expect(ids(graphRows(nodes))).toEqual([[BEFORE], ["a", "c"], ["b"]]);
    expect(graphEdges(graphRows(nodes)).map((e) => `${e.from}>${e.to}`)).toEqual(
      expect.arrayContaining([`${BEFORE}>a`, `${BEFORE}>c`, "a>b"]),
    );
  });

  it("adds nothing while there is no work", () => {
    expect(withBefore([])).toEqual([]);
  });
});
