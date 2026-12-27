import { describe, expect, it } from "vitest";
import type { PlanRecord, Vision, VisionPlan } from "../api/types";
import {
  builtDecisions,
  checkPlanMessage,
  groupByTopic,
  selectPlan,
  shownPlans,
  sliceRows,
  topicOf,
  unbuiltPlans,
  writtenSlices,
} from "./visionPlans";

const plan = (over: Partial<VisionPlan> = {}): VisionPlan => ({
  statement: "Keep stock in step.",
  confidence: "high",
  guesses: [],
  priorities: [
    {
      level: 0,
      items: [
        { id: "read", title: "Read stock", description: "", feature_id: "ftr_read" },
        {
          id: "digest",
          title: "Digest",
          description: "",
          document: "docs/plans/digest.md",
          items: [
            { id: "send", title: "Send it", description: "", document: "docs/plans/digest.md" },
          ],
        },
      ],
    },
  ],
  ...over,
});

const vision = (over: Partial<Vision> = {}): Vision => ({
  project_id: "prj_shop",
  plan: plan(),
  source: "assistant",
  revision: 1,
  updated_at: "2026-10-02T00:00:00Z",
  ...over,
});

const record = (id: string, over: Partial<PlanRecord> = {}): PlanRecord => ({
  id,
  title: id,
  status: "built",
  stale: false,
  goal: "g",
  decisions: [],
  open_questions: [],
  items: [],
  uses: [],
  slices: [],
  written_at: "2026-10-01T00:00:00Z",
  updated_at: "2026-10-01T00:00:00Z",
  ...over,
});

const unbuilt = (id: string, written: string, over: Partial<PlanRecord> = {}): PlanRecord =>
  record(id, { status: "not_started", written_at: written, updated_at: written, ...over });

describe("groupByTopic", () => {
  it("files lines under their topic in checklist order, Other last, each once", () => {
    const groups = groupByTopic([
      "look: dark theme",
      "Sync nightly",
      "purpose: two shops",
      "Look: dark theme",
      "round: a digest",
      "colour: plum",
    ]);
    expect(groups.map((g) => [g.label, g.lines])).toEqual([
      ["Purpose", ["two shops"]],
      ["This round", ["a digest"]],
      ["Look & feel", ["dark theme"]],
      ["Other", ["Sync nightly", "colour: plum"]],
    ]);
    expect(topicOf("Stack: Go")).toBe("stack");
    expect(groupByTopic([])).toEqual([]);
  });
});

describe("the plans the Vision page lists", () => {
  it("puts those not started first, newest first, then the built ones as kept", () => {
    const plans = [
      record("first", { title: "Initial plan" }),
      unbuilt("sharing", "2026-11-01T00:00:00Z"),
      record("round-2"),
      unbuilt("export", "2026-12-01T00:00:00Z"),
    ];
    const shown = shownPlans(plans, vision());
    expect(shown.map((p) => p.id)).toEqual(["export", "sharing", "first", "round-2"]);
    expect(unbuiltPlans(plans).map((p) => p.id)).toEqual(["export", "sharing"]);
    expect(selectPlan(shown, "sharing")?.id).toBe("sharing");
    expect(selectPlan(shown, null)).toBeUndefined();
    expect(selectPlan(shown, "gone")).toBeUndefined();
  });

  it("lists a project's plans before it has a vision", () => {
    const shown = shownPlans([unbuilt("first", "2026-11-01T00:00:00Z")], null);
    expect(shown.map((p) => [p.id, p.status])).toEqual([["first", "not_started"]]);
    expect(shownPlans([], null)).toEqual([]);
  });

  it("reads an Initial plan from a vision written without one", () => {
    const [waiting, initial] = shownPlans([unbuilt("sharing", "2026-11-01T00:00:00Z")], vision());
    expect(waiting.id).toBe("sharing");
    expect(initial).toMatchObject({
      id: "initial",
      title: "Initial plan",
      status: "built",
      derived: true,
      goal: "Keep stock in step.",
      slices: ["read", "digest", "send"],
    });
    // Not once a plan was built, nor for a vision with only its goal.
    expect(shownPlans([record("first")], vision()).map((p) => p.id)).toEqual(["first"]);
    expect(shownPlans([], vision({ plan: plan({ priorities: [] }) }))).toEqual([]);
  });

  it("takes the vision's decisions from its built plans only, each once", () => {
    expect(
      builtDecisions([
        record("a", { decisions: ["x", "y"] }),
        unbuilt("b", "2026-11-01T00:00:00Z", { decisions: ["not yet"] }),
        record("c", { decisions: ["y", "z"] }),
      ]),
    ).toEqual(["x", "y", "z"]);
  });

  it("numbers an unbuilt plan's slices as its document does", () => {
    expect(
      writtenSlices([
        { priority: 0, title: "Share link", description: "d" },
        {
          priority: 1,
          title: "Digest",
          description: "",
          items: [{ title: "Send it", description: "s" }],
        },
      ]).map((s) => [s.label, s.title, s.later, s.sub]),
    ).toEqual([
      ["1", "Share link", false, false],
      ["2", "Digest", true, false],
      ["2.1", "Send it", true, true],
    ]);
    expect(writtenSlices([])).toEqual([]);
  });

  it("labels a built plan's slices in build-plan order", () => {
    expect(sliceRows(plan(), ["send", "read", "gone"]).map((r) => r.label)).toEqual([
      "P0.1",
      "P0.2.1",
    ]);
  });

  it("asks Mayka to check a stale plan by its title", () => {
    expect(checkPlanMessage("Sharing")).toMatch(/^Check the plan “Sharing” against the code/);
  });
});
