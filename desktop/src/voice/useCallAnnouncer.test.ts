import { describe, expect, it } from "vitest";
import type { AttentionItem } from "../api/types";
import { announcement, whatLanded } from "./useCallAnnouncer";

const item = (over: Partial<AttentionItem>): AttentionItem =>
  ({
    id: "auto_merge_completed:fea_1",
    project_name: "Wish Lists",
    feature_title: "Build the foundation",
    title: "Work order merged",
    detail: "Automatic merge completed after all gates passed.",
    ...over,
  }) as AttentionItem;

describe("what she says of what landed", () => {
  it("gives her the facts alone", () => {
    expect(whatLanded([item({ detail: "" })])).toBe(
      "In Wish Lists, “Build the foundation”: work order merged.",
    );
  });

  it("tells one thing with its detail, and that there is more to ask", () => {
    expect(announcement([item({})])).toBe(
      "Hey, just to let you know. In Wish Lists, “Build the foundation”: work order merged. " +
        "Automatic merge completed after all gates passed. Ask me if you want to hear more.",
    );
  });

  it("tells several briefly and leaves the rest to the inbox", () => {
    const said = announcement([
      item({}),
      item({ feature_title: "", title: "Deploy failed" }),
      item({ project_name: "Our Week" }),
      item({}),
      item({}),
    ]);
    expect(said).toContain("In Wish Lists: deploy failed.");
    expect(said).toContain("And 2 more things landed; the inbox has them.");
    expect(said).not.toContain("Automatic merge");
  });
});
