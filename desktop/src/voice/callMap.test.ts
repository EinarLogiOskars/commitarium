import { describe, expect, it } from "vitest";
import type { Feature } from "../api/types";
import {
  buildMap,
  callFocus,
  callNamed,
  placeMap,
  SHOWN_ORDERS,
  type CallMap,
  waitWays,
} from "./callMap";

const feature = (
  id: string,
  state: Feature["state"],
  updated: string,
  more: Partial<Feature> = {},
) => ({ id, project_id: "prj_a", title: id, state, updated_at: updated, ...more }) as Feature;

describe("buildMap", () => {
  it("lights each work order by what it is doing, what waits and runs first", () => {
    const map = buildMap(
      [{ id: "prj_a", name: "Tidewatch", group_id: "grp_1" }],
      [{ id: "grp_1", name: "Harbour" }],
      new Map([
        [
          "prj_a",
          [
            feature("done", "completed", "2026-01-05"),
            feature("open", "ready", "2026-01-04"),
            feature("runs", "implementing", "2026-01-03"),
            feature("waits", "planning", "2026-01-02"),
            feature("gone", "cancelled", "2026-01-06"),
            feature("own", "implementing", "2026-01-07", { background: true }),
          ],
        ],
      ]),
      [{ feature_id: "runs" }],
      [
        {
          feature_id: "waits",
          kind: "merge_approval",
          title: "Merge approval",
          detail: "",
          run_id: "run_1",
        },
      ],
      [
        { id: "old", status: "idle", archived: true, used_at: "2026-01-01" },
        { id: "loose", status: "running", used_at: "2026-01-02" },
      ],
      (order) => order.state,
    );
    expect(map.projects[0].group).toBe("grp_1");
    expect(map.projects[0].orders.map((order) => [order.id, order.light])).toEqual([
      ["waits", "waiting"],
      ["runs", "running"],
      ["open", "open"],
      ["done", "done"],
    ]);
    const wait = map.projects[0].orders[0].wait;
    expect(wait?.title).toBe("Merge approval");
    expect(wait && waitWays(wait)).toEqual([{ how: "merge", label: "Merge" }]);
    expect(waitWays({ kind: "clarification", title: "", detail: "", run: "run_1" })).toEqual([]);
    expect(map.chats).toEqual([{ id: "loose", running: true }]);
  });

  it("keeps the newest work orders as points and counts the rest", () => {
    const many = Array.from({ length: SHOWN_ORDERS + 7 }, (_, i) =>
      feature(`f${i}`, "completed", `2026-01-${String(i).padStart(3, "0")}`),
    );
    const map = buildMap(
      [{ id: "prj_a", name: "A" }],
      [],
      new Map([["prj_a", many]]),
      [],
      [],
      [],
      () => "",
    );
    expect(map.projects[0].orders).toHaveLength(SHOWN_ORDERS);
    expect(map.projects[0].older).toBe(7);
    expect(map.projects[0].orders[0].id).toBe(`f${SHOWN_ORDERS + 6}`);
  });
});

describe("placeMap", () => {
  const map: CallMap = {
    groups: [{ id: "grp_1", name: "One" }],
    projects: ["a", "b", "c", "d", "e", "f"].map((name, i) => ({
      id: `prj_${name}`,
      name,
      group: i < 3 ? "grp_1" : undefined,
      orders: [],
      older: 0,
    })),
    chats: [
      { id: "cht_1", running: false },
      { id: "cht_2", running: false },
    ],
  };
  const gap = (a: { lon: number; lat: number }, b: { lon: number; lat: number }) =>
    Math.acos(
      Math.sin(a.lat) * Math.sin(b.lat) +
        Math.cos(a.lat) * Math.cos(b.lat) * Math.cos(a.lon - b.lon),
    );

  it("gives everything the same place every time, whatever the order", () => {
    const again = placeMap({ ...map, projects: [...map.projects].reverse() });
    expect([...placeMap(map).projects].sort()).toEqual([...again.projects].sort());
  });

  it("keeps a workspace's projects together and no two points on each other", () => {
    const { projects, chats } = placeMap(map);
    const all = [...projects.values(), ...chats.values()];
    for (let i = 0; i < all.length; i++)
      for (let j = i + 1; j < all.length; j++) expect(gap(all[i], all[j])).toBeGreaterThan(0.15);
    const together = ["prj_a", "prj_b", "prj_c"].map((id) => projects.get(id)!);
    expect(gap(together[0], together[1])).toBeLessThan(1);
    expect(gap(together[1], together[2])).toBeLessThan(1);
  });
});

describe("callFocus", () => {
  const projects = [
    { id: "prj_1", name: "Tidewatch" },
    { id: "prj_2", name: "Order desk" },
    { id: "prj_3", name: "Go" },
  ];

  it("goes inside the project her step names, by id or by name", () => {
    expect(callFocus(projects, "commitarium-act read prj_2 plan", "", false)).toEqual({
      project: "prj_2",
      mode: "work",
    });
    expect(callFocus(projects, "projects/tidewatch/README.md", "prj_2", false)).toEqual({
      project: "prj_1",
      mode: "work",
    });
  });

  it("turns to the project she chose, by id or name, and opens it when asked", () => {
    expect(callFocus(projects, "", "prj_2", false)).toEqual({ project: "prj_2", mode: "mention" });
    expect(callFocus(projects, "", "Tidewatch", true)).toEqual({ project: "prj_1", mode: "work" });
  });

  it("turns to nothing she did not choose, or does not have", () => {
    expect(callFocus(projects, "", "", true)).toBeNull();
    expect(callFocus(projects, "", "prj_9", false)).toBeNull();
  });
});

describe("callNamed", () => {
  const projects = [
    { id: "prj_s", name: "Shop" },
    { id: "prj_a", name: "Shop admin" },
    { id: "prj_3", name: "Go" },
    { id: "prj_1", name: "Tidewatch" },
  ];

  it("finds every project her words name, whole names only", () => {
    expect(callNamed(projects, "Tidewatch is done, and the shop is building.")).toEqual([
      "prj_s",
      "prj_1",
    ]);
    expect(callNamed(projects, "The tidewatchers will go on.")).toEqual([]);
    expect(callNamed(projects, "")).toEqual([]);
  });
});
