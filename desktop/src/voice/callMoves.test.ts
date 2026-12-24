import { describe, expect, it } from "vitest";
import type { CallMap } from "./callMap";
import { addedIds, bornIds, DRAG_PX, easeOut, isDrag, shortTitle } from "./callMoves";

const map = (projects: string[], chats: string[] = []): CallMap => ({
  projects: projects.map((id) => ({ id, name: id, orders: [], older: 0 })),
  groups: [],
  chats: chats.map((id) => ({ id, running: false })),
});

describe("bornIds", () => {
  it("names a project the map before did not have", () => {
    expect(bornIds(map(["a", "b"]), map(["a", "b", "c"]))).toEqual(["c"]);
  });
  it("names none on the first map or after an empty one", () => {
    expect(bornIds(null, map(["a"]))).toEqual([]);
    expect(bornIds(map([]), map(["a", "b"]))).toEqual([]);
  });
  it("names the first project of a map that had only chats", () => {
    expect(bornIds(map([], ["chat"]), map(["a"], ["chat"]))).toEqual(["a"]);
  });
  it("names none when nothing is new or one is gone", () => {
    expect(bornIds(map(["a", "b"]), map(["a", "b"]))).toEqual([]);
    expect(bornIds(map(["a", "b"]), map(["a"]))).toEqual([]);
  });
  it("names none when the whole map changed", () => {
    expect(bornIds(map(["a", "b"]), map(["x", "y"]))).toEqual([]);
    expect(bornIds(map(["a"]), map(["a", "p", "q", "r", "s"]))).toEqual([]);
  });
});

describe("addedIds", () => {
  it("gives what is new, once", () => {
    expect(addedIds(["a"], ["a", "b", "b", "c"])).toEqual(["b", "c"]);
    expect(addedIds(["a", "b"], ["b"])).toEqual([]);
    expect(addedIds([], [])).toEqual([]);
  });
});

describe("isDrag", () => {
  it("takes a press that hardly moved for a click", () => {
    expect(isDrag(0, 0)).toBe(false);
    expect(isDrag(3, -3)).toBe(false);
    expect(isDrag(DRAG_PX, 0)).toBe(false);
  });
  it("takes one that moved further for a drag, either way", () => {
    expect(isDrag(DRAG_PX + 1, 0)).toBe(true);
    expect(isDrag(0, -(DRAG_PX + 1))).toBe(true);
    expect(isDrag(4, 4)).toBe(true);
  });
});

describe("easeOut", () => {
  it("goes from 0 to 1 and stays inside", () => {
    expect(easeOut(-1)).toBe(0);
    expect(easeOut(0)).toBe(0);
    expect(easeOut(1)).toBe(1);
    expect(easeOut(2)).toBe(1);
    expect(easeOut(0.5)).toBeGreaterThan(0.5);
  });
});

describe("shortTitle", () => {
  it("keeps a short title and cuts a long one", () => {
    expect(shortTitle(" Add sign-in ")).toBe("Add sign-in");
    const cut = shortTitle("A very long work order title that goes on and on", 20);
    expect(cut.length).toBeLessThanOrEqual(20);
    expect(cut.endsWith("…")).toBe(true);
  });
});
