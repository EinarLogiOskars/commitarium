import { describe, expect, it } from "vitest";
import { planNotifications, seenIds } from "./notifications";
import type { AttentionItem, AttentionKind } from "../api/types";

// The coordinator sets `notify`; a fixture without one is quiet.
function item(
  overrides: Partial<AttentionItem> & { id: string; kind: AttentionKind },
): AttentionItem {
  return {
    severity: "warning",
    actionable: true,
    project_id: "prj_one",
    project_name: "One",
    feature_id: "fea_one",
    feature_title: "Ship it",
    title: "Needs you",
    detail: "A decision is waiting.",
    updated_at: "2026-09-23T12:00:00Z",
    ...overrides,
  };
}

describe("planNotifications", () => {
  it("adopts the opening snapshot silently", () => {
    const items = [
      item({ id: "run_wait:run_one:clarification:t1", kind: "clarification", notify: "attention" }),
    ];
    expect(planNotifications({ items, seen: new Set(), foreground: null, primed: false })).toEqual(
      [],
    );
  });

  it("notifies once for a newly appeared item", () => {
    const items = [
      item({ id: "run_wait:run_one:clarification:t1", kind: "clarification", notify: "attention" }),
    ];
    const first = planNotifications({ items, seen: new Set(), foreground: null, primed: true });
    expect(first).toHaveLength(1);
    expect(first[0].event_id).toBe("run_wait:run_one:clarification:t1");
    expect(first[0].kind).toBe("attention");

    const again = planNotifications({
      items,
      seen: seenIds(items),
      foreground: null,
      primed: true,
    });
    expect(again).toEqual([]);
  });

  it("stays quiet while the same state persists across many polls", () => {
    const items = [
      item({
        id: "environment:env_one:requested:t1",
        kind: "environment_approval",
        notify: "attention",
      }),
    ];
    let seen = new Set<string>(seenIds(items));
    for (let poll = 0; poll < 5; poll += 1) {
      expect(planNotifications({ items, seen, foreground: null, primed: true })).toEqual([]);
      seen = seenIds(items);
    }
  });

  it("notifies again when a retry fails a second time", () => {
    const first = [
      item({
        id: "environment:env_one:failed:t1",
        kind: "environment_failed",
        notify: "failure",
        severity: "error",
      }),
    ];
    const retried = [
      item({
        id: "environment:env_one:failed:t2",
        kind: "environment_failed",
        notify: "failure",
        severity: "error",
      }),
    ];
    const planned = planNotifications({
      items: retried,
      seen: seenIds(first),
      foreground: null,
      primed: true,
    });
    expect(planned).toHaveLength(1);
    expect(planned[0].kind).toBe("failure");
  });

  it("suppresses the work order the user is already looking at", () => {
    const items = [
      item({
        id: "run_wait:run_one:merge_gate:t1",
        kind: "merge_approval",
        notify: "attention",
        feature_id: "fea_one",
      }),
      item({
        id: "run_wait:run_two:clarification:t1",
        kind: "clarification",
        notify: "attention",
        feature_id: "fea_two",
      }),
    ];
    const planned = planNotifications({
      items,
      seen: new Set(),
      foreground: "fea_one",
      primed: true,
    });
    expect(planned.map((p) => p.feature_id)).toEqual(["fea_two"]);
  });

  it("keeps ordinary progress quiet", () => {
    const items: AttentionItem[] = [
      item({ id: "validation:job_one:running", kind: "validation_running", actionable: false }),
      item({ id: "validation:job_one:pending", kind: "validation_pending" }),
      item({ id: "environment:env_one:provisioning:t1", kind: "environment_provisioning" }),
      item({ id: "run_wait:run_one:paused:t1", kind: "paused" }),
    ];
    expect(planNotifications({ items, seen: new Set(), foreground: null, primed: true })).toEqual(
      [],
    );
  });

  it("stays quiet while autopilot handles a blocker and notifies once it gives up", () => {
    const handling = [
      item({
        id: "autopilot:run_wait:run_one:blocker:t1",
        kind: "autopilot_handling",
        actionable: false,
      }),
    ];
    expect(
      planNotifications({ items: handling, seen: new Set(), foreground: null, primed: true }),
    ).toEqual([]);
    const gaveUp = [
      item({ id: "run_wait:run_one:blocker:t1", kind: "blocker", notify: "attention" }),
    ];
    const planned = planNotifications({
      items: gaveUp,
      seen: seenIds(handling),
      foreground: null,
      primed: true,
    });
    expect(planned.map((p) => p.event_id)).toEqual(["run_wait:run_one:blocker:t1"]);
  });

  it("notifies once when autopilot has not finished a blocker in time", () => {
    const handling = [
      item({
        id: "autopilot:run_wait:run_one:blocker:t1",
        kind: "autopilot_handling",
        actionable: false,
      }),
    ];
    const stalled = [
      item({
        id: "autopilot-stalled:run_wait:run_one:blocker:t1",
        kind: "autopilot_stalled",
        notify: "attention",
        title: "Autopilot hasn't finished this yet",
      }),
    ];
    const planned = planNotifications({
      items: stalled,
      seen: seenIds(handling),
      foreground: null,
      primed: true,
    });
    expect(planned.map((p) => [p.event_id, p.kind])).toEqual([
      ["autopilot-stalled:run_wait:run_one:blocker:t1", "attention"],
    ]);
    expect(
      planNotifications({ items: stalled, seen: seenIds(stalled), foreground: null, primed: true }),
    ).toEqual([]);
  });

  it("categorizes failures and automatic merges apart from attention", () => {
    const items = [
      item({ id: "run_failed:run_one", kind: "run_failed", notify: "failure", severity: "error" }),
      item({
        id: "validation:job_one:failed",
        kind: "validation_failed",
        notify: "failure",
        severity: "error",
      }),
      item({
        id: "auto_merge_completed:fea_one",
        kind: "auto_merge_completed",
        notify: "auto_merge",
        severity: "info",
        actionable: false,
      }),
    ];
    const planned = planNotifications({ items, seen: new Set(), foreground: null, primed: true });
    expect(planned.map((p) => p.kind)).toEqual(["failure", "failure", "auto_merge"]);
  });

  it("follows the coordinator's notify, not the kind", () => {
    const items = [
      item({ id: "run_wait:run_one:clarification:t1", kind: "clarification", notify: undefined }),
      item({
        id: "recovery-exhausted:run_wait:run_two:blocker:t1",
        kind: "recovery_exhausted",
        notify: "attention",
        feature_id: "fea_two",
      }),
    ];
    const planned = planNotifications({ items, seen: new Set(), foreground: null, primed: true });
    expect(planned.map((p) => [p.event_id, p.kind])).toEqual([
      ["recovery-exhausted:run_wait:run_two:blocker:t1", "attention"],
    ]);
  });

  it("clamps text to what the native command accepts", () => {
    const items = [
      item({
        id: "run_failed:run_one",
        kind: "run_failed",
        notify: "failure",
        project_name: "P".repeat(200),
        detail: "D".repeat(900),
      }),
    ];
    const [planned] = planNotifications({
      items,
      seen: new Set(),
      foreground: null,
      primed: true,
    });
    const encoder = new TextEncoder();
    expect(encoder.encode(planned.title).length).toBeLessThanOrEqual(120);
    expect(encoder.encode(planned.body).length).toBeLessThanOrEqual(500);
    expect(planned.title.endsWith("…")).toBe(true);
  });

  it("measures the native limits in bytes, not characters", () => {
    const items = [
      item({
        id: "run_failed:run_one",
        kind: "run_failed",
        notify: "failure",
        title: "Keyrsla".padEnd(10, "!"),
        project_name: "þ".repeat(200),
        detail: "þ".repeat(600),
      }),
    ];
    const [planned] = planNotifications({
      items,
      seen: new Set(),
      foreground: null,
      primed: true,
    });
    const encoder = new TextEncoder();
    expect(encoder.encode(planned.title).length).toBeLessThanOrEqual(120);
    expect(encoder.encode(planned.body).length).toBeLessThanOrEqual(500);
  });

  it("carries navigation identifiers for the click target", () => {
    const items = [
      item({
        id: "run_wait:run_one:clarification:t1",
        kind: "clarification",
        notify: "attention",
        project_id: "prj_two",
        feature_id: "fea_nine",
      }),
    ];
    const [planned] = planNotifications({
      items,
      seen: new Set(),
      foreground: null,
      primed: true,
    });
    expect(planned.project_id).toBe("prj_two");
    expect(planned.feature_id).toBe("fea_nine");
  });
});
