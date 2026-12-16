import { describe, expect, it } from "vitest";
import { edgeSwipe, sideSwipe } from "./swipe";

describe("edgeSwipe", () => {
  const width = 400;
  it("opens from the left edge moving right", () => {
    expect(edgeSwipe({ x: 5, y: 300 }, { x: 80, y: 310 }, width)).toBe("left");
  });
  it("opens from the right edge moving left", () => {
    expect(edgeSwipe({ x: 395, y: 300 }, { x: 320, y: 300 }, width)).toBe("right");
  });
  it("ignores swipes that start away from an edge", () => {
    expect(edgeSwipe({ x: 100, y: 300 }, { x: 200, y: 300 }, width)).toBeNull();
  });
  it("ignores short moves and scrolling", () => {
    expect(edgeSwipe({ x: 5, y: 300 }, { x: 30, y: 300 }, width)).toBeNull();
    expect(edgeSwipe({ x: 5, y: 300 }, { x: 70, y: 420 }, width)).toBeNull();
  });
  it("ignores a move back off the screen", () => {
    expect(edgeSwipe({ x: 5, y: 300 }, { x: -60, y: 300 }, width)).toBeNull();
  });
});

describe("sideSwipe", () => {
  it("counts a sideways swipe in the given direction", () => {
    expect(sideSwipe({ x: 300, y: 100 }, { x: 200, y: 110 }, "left")).toBe(true);
    expect(sideSwipe({ x: 100, y: 100 }, { x: 200, y: 110 }, "right")).toBe(true);
  });
  it("ignores the other direction, short moves and scrolling", () => {
    expect(sideSwipe({ x: 300, y: 100 }, { x: 200, y: 100 }, "right")).toBe(false);
    expect(sideSwipe({ x: 300, y: 100 }, { x: 280, y: 100 }, "left")).toBe(false);
    expect(sideSwipe({ x: 300, y: 100 }, { x: 220, y: 300 }, "left")).toBe(false);
  });
});
