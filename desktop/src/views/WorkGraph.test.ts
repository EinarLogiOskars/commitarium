import { describe, expect, it } from "vitest";
import { pinchedZoom } from "./WorkGraph";

describe("pinchedZoom", () => {
  it("steps to the level nearest the pinch", () => {
    expect(pinchedZoom(75, 1)).toBe(75);
    expect(pinchedZoom(75, 1.4)).toBe(100);
    expect(pinchedZoom(75, 0.6)).toBe(50);
    expect(pinchedZoom(50, 0.3)).toBe(25);
  });

  it("stops at the smallest and largest levels", () => {
    expect(pinchedZoom(25, 0.1)).toBe(25);
    expect(pinchedZoom(100, 5)).toBe(100);
  });
});
