import { describe, expect, it } from "vitest";
import { orderLabel, pinchedZoom } from "./WorkGraph";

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

describe("orderLabel", () => {
  it("shows a planned work order's place, whoever made it", () => {
    expect(orderLabel("P1.2", "assistant", true)).toBe("P1.2");
    expect(orderLabel("P1.2", "user", true)).toBe("P1.2");
  });

  it("marks the user's own work Manual and Mayka's work outside the plan Extra", () => {
    expect(orderLabel(undefined, "user", true)).toBe("Manual");
    expect(orderLabel(undefined, "assistant", true)).toBe("Extra");
  });

  it("calls nothing Extra where there is no plan to be outside of", () => {
    expect(orderLabel(undefined, "assistant", false)).toBeUndefined();
    expect(orderLabel(undefined, undefined, true)).toBeUndefined();
  });
});
