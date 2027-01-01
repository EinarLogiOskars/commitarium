import { describe, expect, it } from "vitest";
import { keptSummary, spaceChoices, spaceLabel } from "./backupSpace";

const GB = 1_000_000_000;

describe("the space for backups", () => {
  it("offers a few sizes, and the one set now when it is none of them", () => {
    expect(spaceChoices(GB).map(spaceLabel)).toEqual([
      "1 GB",
      "2 GB",
      "5 GB",
      "10 GB",
      "20 GB",
      "50 GB",
    ]);
    expect(spaceChoices(3 * GB).map(spaceLabel)).toContain("3 GB");
    expect(spaceChoices(500_000_000).map(spaceLabel)[0]).toBe("500 MB");
  });

  it("says how many backups are kept and what they take", () => {
    expect(keptSummary([])).toBe("No backups yet.");
    expect(keptSummary([204_000_000])).toBe("1 backup kept, 204 MB.");
    expect(keptSummary([204_000_000, 204_000_000, 204_000_000])).toBe(
      "3 backups kept, 612 MB in all.",
    );
    expect(keptSummary([800_000_000, 700_000_000])).toBe("2 backups kept, 1.5 GB in all.");
  });
});
