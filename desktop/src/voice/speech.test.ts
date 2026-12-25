import { describe, expect, it } from "vitest";
import { Reader, calledFor, clauses, echoes, mostlyHers, speakable } from "./speech";

describe("speakable", () => {
  it("takes out what a voice would stumble on", () => {
    expect(
      speakable("## Plan\n- **First**, see [the page](https://x.test/a).\n- Then `run` it."),
    ).toBe("Plan First, see the page. Then run it.");
    expect(speakable("Here:\n```\nlet a = 1;\n```\nDone.")).toBe("Here: Done.");
    expect(speakable("See https://example.com/x for more")).toBe("See a link for more");
  });
});

describe("Reader", () => {
  it("says each sentence once it is whole", () => {
    const reader = new Reader();
    expect(reader.next("I'll look", false)).toEqual([]);
    expect(reader.next("I'll look at it. The bui", false)).toEqual(["I'll look at it."]);
    expect(reader.next("I'll look at it. The build passed. Nex", false)).toEqual([
      "The build passed.",
    ]);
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
      reader.next(
        "Let me check.\n\nIt passed. All of the checks are green now. Shall I merge it?",
        true,
      ),
    ).toEqual(["Shall I merge it?"]);
  });

  it("says the last sentence before she turns to work, and does not repeat it", () => {
    const reader = new Reader();
    expect(reader.next("Sure. Let me check the deploy logs.", false)).toEqual(["Sure."]);
    expect(reader.settled()).toEqual(["Let me check the deploy logs."]);
    expect(reader.settled()).toEqual([]);
    expect(reader.next("The deploy failed on a missing key. ", false)).toEqual([
      "The deploy failed on a missing key.",
    ]);
    expect(
      reader.next(
        "Sure. Let me check the deploy logs.\n\nThe deploy failed on a missing key. Shall I add it?",
        true,
      ),
    ).toEqual(["Shall I add it?"]);
  });

  it("does not hand over half a sentence as settled", () => {
    const reader = new Reader();
    reader.next("Let me che", false);
    expect(reader.settled()).toEqual([]);
  });

  it("says what was left when she starts over", () => {
    const reader = new Reader();
    expect(reader.next("Let me check", false)).toEqual([]);
    expect(reader.next("It passed. ", false)).toEqual(["Let me check", "It passed."]);
  });

  it("says a reply that was never shown while written", () => {
    const reader = new Reader();
    expect(reader.next("Done. It is merged.", true)).toEqual(["Done.", "It is merged."]);
  });
});

describe("Reader, a reply's first words", () => {
  it("says a short opening before its sentence is whole", () => {
    const reader = new Reader();
    expect(reader.next("Great, the wall tablet", false)).toEqual(["Great,"]);
    expect(reader.next("Great, the wall tablet design is next. Before", false)).toEqual([
      "the wall tablet design is next.",
    ]);
  });
  it("splits the opening off a first sentence that arrives whole", () => {
    const reader = new Reader();
    const reply =
      "Okay, I am cleaning up the plan now and will tell you when the new one is ready. Then we go on.";
    expect(reader.next(reply, true)).toEqual([
      "Okay,",
      "I am cleaning up the plan now and will tell you when the new one is ready.",
      "Then we go on.",
    ]);
  });
  it("leaves a short first sentence and a later comma alone", () => {
    const reader = new Reader();
    expect(reader.next("Yes, I can. What next, then? ", false)).toEqual([
      "Yes, I can.",
      "What next, then?",
    ]);
  });
});

describe("echoes", () => {
  const said = [
    "Sorry, I didn't quite catch that.",
    "Tell me a bit more about what you'd like it to do.",
  ];

  it("knows her own words coming back while she speaks", () => {
    expect(echoes("Sorry, I", said, true)).toBe(true);
    expect(echoes("tell me a bit more about", said, true)).toBe(true);
    expect(echoes("or I didn't quite catch that", said, true)).toBe(true);
    expect(echoes("tell me a big more about what you'd like", said, true)).toBe(true);
    expect(echoes("Names", ["Tell me if someone's name should change."], true)).toBe(true);
  });

  it("lets the user's own words through", () => {
    expect(echoes("No wait", said, true)).toBe(false);
    expect(echoes("I'd like a to-do app", said, true)).toBe(false);
    expect(echoes("don't catch that yet", said, true)).toBe(false);
    expect(echoes("Hi", [], true)).toBe(false);
  });

  it("takes a short answer in her words once she has stopped", () => {
    expect(echoes("merge it", ["Shall I merge it?"], false)).toBe(false);
    expect(echoes("Hi", ["Hi, I'm here."], false)).toBe(false);
    expect(echoes("shall I merge it", ["Shall I merge it?"], false)).toBe(true);
  });
});

describe("mostlyHers", () => {
  const said = ["Great, the Home Dashboard is built.", "One part is still open."];

  it("takes her voice misheard for hers", () => {
    expect(mostlyHers("great the home dash", said)).toBe(true);
    expect(mostlyHers("great the home dashboard is bill", said, 0.6)).toBe(true);
  });

  it("takes the user's words for theirs", () => {
    expect(mostlyHers("no wait stop", said)).toBe(false);
    expect(mostlyHers("sorry what about groceries", said)).toBe(false);
    // Short words everyone says do not make it hers.
    expect(mostlyHers("what is the plan", said)).toBe(false);
    // Too far from her words to tell by them.
    expect(mostlyHers("the health bachelor is built", said)).toBe(false);
    expect(mostlyHers("hello", [])).toBe(false);
  });
});

describe("clauses", () => {
  it("leaves an ordinary sentence whole", () => {
    expect(clauses("The build passed, and I merged it.")).toEqual([
      "The build passed, and I merged it.",
    ]);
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

describe("calledFor", () => {
  it("takes the request out of a remark that calls her by name", () => {
    expect(calledFor("Hey Mayka, what is running?")).toBe("what is running?");
    expect(calledFor("Micah deploy the shop")).toBe("deploy the shop");
    expect(calledFor("Okay, Mica. Start it.")).toBe("Start it.");
    expect(calledFor("Hey, Mayka!")).toBe("");
    expect(calledFor("Hey. Mayka, start it")).toBe("start it");
    expect(calledFor("- Hey Mayka… what's up")).toBe("what's up");
  });

  it("leaves a remark that is not for her", () => {
    expect(calledFor("So I told Mayka to deploy it")).toBeNull();
    expect(calledFor("Hey, can you pass the salt?")).toBeNull();
    expect(calledFor("Mikael said so")).toBeNull();
    expect(calledFor("Mayka's deploy failed again")).toBeNull();
  });
});
