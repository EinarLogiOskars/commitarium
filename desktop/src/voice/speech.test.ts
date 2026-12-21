import { describe, expect, it } from "vitest";
import { Reader, clauses, echoes, speakable } from "./speech";

describe("speakable", () => {
  it("takes out what a voice would stumble on", () => {
    expect(speakable("## Plan\n- **First**, see [the page](https://x.test/a).\n- Then `run` it.")).toBe(
      "Plan First, see the page. Then run it.",
    );
    expect(speakable("Here:\n```\nlet a = 1;\n```\nDone.")).toBe("Here: Done.");
    expect(speakable("See https://example.com/x for more")).toBe("See a link for more");
  });
});

describe("Reader", () => {
  it("says each sentence once it is whole", () => {
    const reader = new Reader();
    expect(reader.next("I'll look", false)).toEqual([]);
    expect(reader.next("I'll look at it. The bui", false)).toEqual(["I'll look at it."]);
    expect(reader.next("I'll look at it. The build passed. Nex", false)).toEqual(["The build passed."]);
    expect(reader.next("I'll look at it. The build passed. Next is the login page", true)).toEqual([
      "Next is the login page",
    ]);
  });

  it("does not split a version number or stop at a cut-off snapshot", () => {
    const reader = new Reader();
    expect(reader.next("It is 0.24.0 now…", false)).toEqual([]);
    expect(reader.next("It is 0.24.0 now.", true)).toEqual(["It is 0.24.0 now."]);
  });

  it("starts over when she writes again after working", () => {
    const reader = new Reader();
    expect(reader.next("Let me check. ", false)).toEqual(["Let me check."]);
    expect(reader.next("It passed. ", false)).toEqual(["It passed."]);
  });

  it("carries on in a finished reply after the words already said", () => {
    const reader = new Reader();
    expect(reader.next("It passed. All of the checks are green now. ", false)).toHaveLength(2);
    expect(
      reader.next("Let me check.\n\nIt passed. All of the checks are green now. Shall I merge it?", true),
    ).toEqual(["Shall I merge it?"]);
  });

  it("says a reply that was never shown while written", () => {
    const reader = new Reader();
    expect(reader.next("Done. It is merged.", true)).toEqual(["Done.", "It is merged."]);
  });
});

describe("echoes", () => {
  const said = ["Sorry, I didn't quite catch that.", "Tell me a bit more about what you'd like it to do."];

  it("knows her own words coming back", () => {
    expect(echoes("Sorry, I", said)).toBe(true);
    expect(echoes("tell me a bit more about", said)).toBe(true);
    expect(echoes("or I didn't quite catch", said)).toBe(true);
  });

  it("lets the user's own words through", () => {
    expect(echoes("No wait", said)).toBe(false);
    expect(echoes("I'd like a to-do app", said)).toBe(false);
    expect(echoes("catch me later", said)).toBe(false);
    expect(echoes("Hi", [])).toBe(false);
  });
});

describe("clauses", () => {
  it("leaves an ordinary sentence whole", () => {
    expect(clauses("The build passed, and I merged it.")).toEqual(["The build passed, and I merged it."]);
  });

  it("says a long sentence in parts, none of them short", () => {
    const long =
      "I also looked at why the reminders arrived late: the server was counting in the wrong time zone, so I have written a small fix, and it is ready for you to look at, now or later.";
    const parts = clauses(long);
    expect(parts.join(" ")).toBe(long);
    expect(parts.length).toBeGreaterThan(1);
    for (const part of parts) expect(part.length).toBeGreaterThanOrEqual(50);
  });
});
