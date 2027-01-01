import { describe, expect, it } from "vitest";
import type { AssistantAction } from "../api/assistant";
import { groupTurn } from "./appliedSummary";
import {
  appliedLine,
  dropRepeats,
  eventLine,
  settledLine,
  foldQuiet,
  groupLine,
  orderLine,
  repeatKey,
  runSummary,
  staysInView,
  type QuietEntry,
  type QuietLine,
} from "./quietLines";

const action = (fields: Partial<AssistantAction>): AssistantAction =>
  ({
    id: fields.id ?? `act_${fields.title}`,
    message_id: "msg_1",
    type: "create_work_order",
    status: "applied",
    title: "",
    work_order_id: "",
    priority: 0,
    ...fields,
  }) as AssistantAction;

const quiet = (line: QuietLine, node: string): QuietEntry<string> => ({ quiet: line, node });
const block = (node: string): QuietEntry<string> => ({ block: node });
const nodes = (entries: QuietEntry<string>[]) =>
  entries.map((entry) => ("quiet" in entry ? entry.node : entry.block));

describe("event lines", () => {
  it("say how each went", () => {
    expect(eventLine("The brief for “Import and export CSV” is ready.")).toMatchObject({
      tone: "info",
      kind: "brief-ready",
      briefFor: "import and export csv",
    });
    expect(eventLine("Autopilot is on: finish P1 (6 items).")).toMatchObject({
      tone: "info",
      kind: "autopilot",
    });
    expect(eventLine("“Sort” merged.")).toMatchObject({ tone: "done", kind: "merged" });
    // Words in the work's title do not colour the line.
    expect(
      eventLine(
        `"Fix the photo estimate failing with 'could not reach Claude'" has its plan ready.`,
      ).tone,
    ).toBe("info");
    expect(eventLine(`"Fix the upload that failed" is blocked: the tests did not pass.`).tone).toBe(
      "needs",
    );
    expect(eventLine(`"Tidy the list" could not be merged.`).tone).toBe("failed");
    expect(eventLine(`In “Shop” (p1): "Fix the upload that failed" has its plan ready.`).tone).toBe(
      "info",
    );
    expect(
      eventLine(`Autopilot queued "Fix the upload that failed": it starts once “Sort” has merged.`)
        .tone,
    ).toBe("info");
    expect(eventLine("The research on “Why the build failed” is back.").tone).toBe("info");
    // What Mayka noted is no failure, whatever words the note holds.
    expect(eventLine("Remembered: The dashboard couldn't reach the apps.")).toMatchObject({
      tone: "info",
    });
    expect(eventLine("“Sort” is ready to merge and waits for the user's approval.").tone).toBe(
      "needs",
    );
    expect(eventLine("“Sort” is waiting for the user: a question.").tone).toBe("needs");
    expect(
      eventLine("Autopilot left “Sort” for you: it uses Opus, which needs your approval.").tone,
    ).toBe("needs");
    expect(eventLine("“Sort” failed: tests failed.").tone).toBe("failed");
    expect(eventLine("Autopilot queued “Sort”: it starts once “Filter” has merged.").kind).toBe(
      "autopilot",
    );
    expect(
      eventLine("Mayka picks up what the project still needs: starting the waiting work orders."),
    ).toMatchObject({ tone: "info", kind: "note" });
  });
});

describe("applied lines", () => {
  it("say what Mayka set going, and their kind", () => {
    expect(
      appliedLine(action({ type: "accept_brief", title: "Import and export CSV" })),
    ).toMatchObject({
      tone: "done",
      kind: "brief",
      text: "Accepted the brief: Import and export CSV",
      accepts: "import and export csv",
    });
    expect(
      appliedLine(action({ type: "start_autopilot", result: "Autopilot is on: finish P1." })),
    ).toMatchObject({ tone: "done", kind: "autopilot", text: "Autopilot is on: finish P1." });
    expect(
      appliedLine(action({ type: "set_say", result: "Noted: Deploy after each change." })),
    ).toMatchObject({ tone: "done", kind: "note", text: "Noted: Deploy after each change." });
    expect(appliedLine(action({ type: "set_say", status: "proposed" }))).toMatchObject({
      tone: "busy",
      text: "Noting how much Mayka does here…",
    });
    expect(appliedLine(action({ type: "start_work_order", title: "Sort" }))).toMatchObject({
      tone: "done",
      kind: "started",
      text: "Started: Sort",
    });
    expect(
      appliedLine(action({ type: "start_work_order", title: "Sort", status: "failed" })).tone,
    ).toBe("failed");
    expect(
      appliedLine(action({ type: "research", title: "CSV libraries", status: "applied" }), true),
    ).toMatchObject({
      tone: "info",
      text: "Started looking up: CSV libraries",
    });
  });

  it("note the packages Mayka approved or declined for a work order", () => {
    const result = "Approved the system packages libcairo2 for “Export to PDF”.";
    expect(appliedLine(action({ type: "approve_packages", result }))).toMatchObject({
      tone: "done",
      kind: "work",
      text: result,
    });
    expect(appliedLine(action({ type: "approve_packages", status: "proposed" }))).toMatchObject({
      tone: "busy",
      text: "Approving the packages the work asked for…",
    });
    expect(appliedLine(action({ type: "decline_packages", status: "failed" }))).toMatchObject({
      tone: "failed",
      text: "Declining the packages the work asked for…",
    });
  });

  it("keep a helper's line still while it works: the strip shows it running", () => {
    const deck = action({ type: "delegate", title: "Pitch deck" });
    const working = appliedLine(deck, true);
    expect(working).toMatchObject({
      tone: "done",
      kind: "helper",
      text: "Briefed a helper: Pitch deck",
    });
    expect(working.live).toBeUndefined();
    const done = appliedLine(deck);
    expect(done).toMatchObject({ tone: "done", text: "Briefed a helper: Pitch deck" });
    expect(done.live).toBeUndefined();
  });

  it("say the plan a reply wrote, and open it", () => {
    expect(
      appliedLine(
        action({ type: "update_plan", result: "Wrote the plan “Sharing”.", plan_id: "plan-1" }),
      ),
    ).toMatchObject({ text: "Wrote the plan “Sharing”.", opensPlan: "plan-1", tone: "done" });
    expect(appliedLine(action({ type: "update_plan", status: "proposed" }))).toMatchObject({
      text: "Writing the plan…",
      tone: "busy",
    });
  });

  it("count a turn's work orders as one line", () => {
    const starts = ["A", "B", "C"].map((title) =>
      action({ type: "start_work_order", title, work_order_id: `fea_${title}` }),
    );
    const [piece] = groupTurn(starts, () => true);
    expect(piece.kind).toBe("group");
    if (piece.kind !== "group") return;
    expect(groupLine(piece)).toMatchObject({
      tone: "done",
      kind: "started",
      count: 3,
      text: "Started 3 work orders",
    });
  });
});

describe("repeats", () => {
  it("compare without counts in brackets or the closing stop", () => {
    expect(repeatKey("Autopilot is on: finish P1 (6 items).")).toBe(
      repeatKey("Autopilot is on: finish P1."),
    );
  });

  it("drop a brief's ready note when its acceptance follows", () => {
    const entries = [
      quiet(eventLine("The brief for “CSV” is ready."), "ready CSV"),
      quiet(eventLine("The brief for “Sort” is ready."), "ready Sort"),
      block("Mayka: accepting"),
      quiet(appliedLine(action({ type: "accept_brief", title: "CSV" })), "accepted CSV"),
    ];
    expect(nodes(dropRepeats(entries))).toEqual(["ready Sort", "Mayka: accepting", "accepted CSV"]);
  });

  it("show a line once when a note says again what was applied", () => {
    const entries = [
      block("Mayka: turning autopilot on"),
      quiet(
        appliedLine(action({ type: "start_autopilot", result: "Autopilot is on: finish P1." })),
        "applied",
      ),
      quiet(eventLine("Autopilot is on: finish P1 (6 items)."), "event"),
      block("You: thanks"),
      // A later message starts afresh: the same line there shows again.
      quiet(eventLine("Autopilot is on: finish P1 (6 items)."), "again"),
    ];
    expect(nodes(dropRepeats(entries))).toEqual([
      "Mayka: turning autopilot on",
      "applied",
      "You: thanks",
      "again",
    ]);
  });

  it("keep repeated lines that need the user", () => {
    const waiting = eventLine("“Sort” is waiting for the user.");
    const entries = [quiet(waiting, "one"), quiet(waiting, "two")];
    expect(nodes(dropRepeats(entries))).toEqual(["one", "two"]);
  });
});

describe("folding", () => {
  const accepted = (title: string) =>
    appliedLine(action({ type: "accept_brief", title, id: `acc_${title}` }));
  const started = groupLine(
    groupTurn(
      ["A", "B", "C"].map((title) =>
        action({ type: "start_work_order", title, work_order_id: `fea_${title}` }),
      ),
      () => true,
    )[0] as Extract<ReturnType<typeof groupTurn>[number], { kind: "group" }>,
  );

  it("folds a run between two messages into one summary", () => {
    const segments = foldQuiet([
      block("Mayka"),
      quiet(accepted("A"), "a"),
      quiet(accepted("B"), "b"),
      quiet(accepted("C"), "c"),
      quiet(started, "started"),
      block("You"),
    ]);
    expect(segments.map((segment) => segment.kind)).toEqual(["block", "run", "block"]);
    const run = segments[1];
    if (run.kind !== "run") return;
    expect(run.summary).toBe("Accepted 3 briefs · started 3 work orders");
    expect(run.tone).toBe("done");
    expect(run.lines.map((line) => line.node)).toEqual(["a", "b", "c", "started"]);
  });

  it("leaves a run of one as its line", () => {
    const segments = foldQuiet([block("Mayka"), quiet(accepted("A"), "a"), block("You")]);
    expect(segments[1]).toMatchObject({ kind: "line", node: "a" });
  });

  it("keeps lines that need the user, failed, or are under way in view", () => {
    const segments = foldQuiet([
      quiet(accepted("A"), "a"),
      quiet(accepted("B"), "b"),
      quiet(eventLine("“A” is ready to merge and waits for the user's approval."), "approve"),
      quiet(eventLine("“B” merged."), "merged"),
      quiet(eventLine("“C” failed."), "failed"),
    ]);
    expect(
      segments.map((segment) =>
        segment.kind === "run" ? `run(${segment.lines.length})` : segment.node,
      ),
    ).toEqual(["run(2)", "approve", "merged", "failed"]);
  });

  it("keeps a pinned line, the latest written plan, in view", () => {
    const plan = { ...appliedLine(action({ type: "update_plan" })), pinned: true };
    const segments = foldQuiet([
      quiet(accepted("A"), "a"),
      quiet(plan, "plan"),
      quiet(accepted("B"), "b"),
    ]);
    expect(segments.map((segment) => segment.kind)).toEqual(["line", "line", "line"]);
  });
});

describe("a run's summary", () => {
  it("names each kind once, in order, and counts", () => {
    expect(
      runSummary([
        eventLine("The brief for “A” is ready."),
        eventLine("Autopilot is on: finish P1 (6 items)."),
        eventLine("The brief for “B” is ready."),
      ]),
    ).toBe("2 briefs ready · autopilot update");
  });

  it("names at most three kinds", () => {
    expect(
      runSummary([
        eventLine("“A” merged."),
        appliedLine(action({ type: "start_work_order", title: "B" })),
        appliedLine(action({ type: "research", title: "C" })),
        appliedLine(action({ type: "update_plan" })),
        eventLine("Vision written."),
      ]),
    ).toBe("1 merged · started 1 work order · looked something up · 2 more");
  });
});

describe("orderLine", () => {
  it("is under way, needs the user, done, or where it stands", () => {
    const flags = { running: false, waiting: false, done: false };
    expect(orderLine("FSRS", "Planning", { ...flags, running: true }).tone).toBe("busy");
    expect(orderLine("FSRS", "Waits for you", { ...flags, waiting: true }).tone).toBe("needs");
    expect(orderLine("FSRS", "Done", { ...flags, done: true })).toMatchObject({
      tone: "done",
      kind: "order",
      text: "FSRS · Done",
    });
    expect(orderLine("FSRS", "", flags)).toMatchObject({ tone: "info", text: "FSRS" });
  });
});

describe("a helper's question", () => {
  it("is Mayka's to answer, so it folds away with the routine lines", () => {
    const line = eventLine(
      "The brief writer for “Manage my plants” asks: Should this wait for the foundation?",
    );
    expect(line).toMatchObject({ tone: "info", kind: "helper-ask" });
    expect(staysInView(line)).toBe(false);
    expect(eventLine("The vision writer asks: Which comes first?").kind).toBe("helper-ask");
  });

  it("does not hide a note that waits for the user", () => {
    expect(eventLine("“Sort” waits for your approval.").tone).toBe("needs");
  });

  it("is counted in a folded run's summary", () => {
    const ask = eventLine("The stack designer asks: Postgres or SQLite?");
    expect(runSummary([ask, ask])).toBe("Helpers asked Mayka 2 things");
  });
});

describe("settledLine", () => {
  it("takes the colour off a note the chat has moved on from, so it folds", () => {
    const failed = eventLine("The run for “Add search” failed.");
    const needs = eventLine("“Add search” needs you: approve the merge.");
    expect(failed.tone).toBe("failed");
    expect(needs.tone).toBe("needs");
    for (const line of [failed, needs]) {
      expect(staysInView(line)).toBe(true);
      expect(settledLine(line)).toEqual({ ...line, tone: "info" });
      expect(staysInView(settledLine(line))).toBe(false);
    }
  });

  it("leaves routine lines as they are", () => {
    const merged = eventLine("“Add search” merged.");
    expect(settledLine(merged)).toBe(merged);
  });
});
