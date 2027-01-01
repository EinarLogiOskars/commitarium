import { describe, expect, it } from "vitest";
import type { AssistantAction, AssistantMessage, AssistantQuestion } from "../api/assistant";
import {
  answerText,
  buildPlanAsk,
  buildPlanTitle,
  cardResultLine,
  cardStatusLabel,
  heldCards,
  passedOverQuestions,
  pickedByKey,
  pinnedCard,
} from "./chatCards";

const card = (fields: Partial<AssistantAction>): AssistantAction =>
  ({
    id: "act_1",
    message_id: "msg_1",
    type: "build_plan",
    status: "proposed",
    title: "",
    ...fields,
  }) as AssistantAction;

describe("the plan a Build it card names", () => {
  const wrote = card({ id: "w", type: "update_plan", status: "applied", title: "Sharing" });

  it("is the project's plan with the card's ID", () => {
    const titles = new Map([["prj_shop/plan-1", "Sharing links"]]);
    expect(buildPlanTitle(card({ plan_id: "plan-1" }), [], titles, "prj_shop")).toBe(
      "Sharing links",
    );
    // Another project's plan of the same ID is not it.
    expect(buildPlanTitle(card({ plan_id: "plan-1" }), [], titles, "prj_blog")).toBe("");
  });

  it("is the plan its own reply wrote while the card names none yet", () => {
    const offer = card({ message_id: "msg_1" });
    expect(buildPlanTitle(offer, [wrote, offer], new Map(), "prj_shop")).toBe("Sharing");
    expect(buildPlanTitle(card({ message_id: "msg_2" }), [wrote], new Map(), "prj_shop")).toBe("");
  });

  it("is the plan this chat wrote last under that ID, else the card's own title", () => {
    const first = { ...wrote, plan_id: "plan-1" };
    const revised = { ...wrote, id: "r", message_id: "msg_3", plan_id: "plan-1", title: "Share" };
    const failed = { ...revised, id: "f", status: "failed" as const, title: "Lost" };
    const offer = card({ plan_id: "plan-1", title: "The sharing plan" });
    expect(buildPlanTitle(offer, [first, revised, failed], new Map(), "prj_shop")).toBe("Share");
    expect(buildPlanTitle(offer, [], new Map(), "prj_shop")).toBe("The sharing plan");
  });

  it("borrows no title from an update_plan that did not write a plan", () => {
    const offer = card({ message_id: "msg_1", title: "" });
    for (const status of ["failed", "dismissed", "proposed"] as const) {
      expect(buildPlanTitle(offer, [{ ...wrote, status }, offer], new Map(), "prj_shop")).toBe("");
    }
    // Nor from the plan the same reply wrote for another project.
    const elsewhere = { ...wrote, project_id: "prj_blog" };
    const here = card({ message_id: "msg_1", project_id: "prj_shop" });
    expect(buildPlanTitle(here, [elsewhere, here], new Map(), "prj_shop")).toBe("");
  });

  it("is asked in a line, with or without a title", () => {
    expect(buildPlanAsk("Sharing")).toBe("Build the plan “Sharing”");
    expect(buildPlanAsk("")).toBe("Build the plan");
  });
});

describe("a question's answer", () => {
  const question: AssistantQuestion = {
    id: "q1",
    text: "Who is it for?",
    options: ["Me", "My team"],
    suggested: 1,
  };

  it("is open until answered", () => {
    expect(answerText(question)).toBeNull();
  });

  it("is the chosen option, or what the user wrote", () => {
    expect(answerText({ ...question, answer: { option: 1, text: "", answered_at: "" } })).toBe(
      "My team",
    );
    expect(answerText({ ...question, answer: { text: "My family", answered_at: "" } })).toBe(
      "My family",
    );
  });
});

describe("questions passed over", () => {
  const message = (id: string, role: AssistantMessage["role"], asks = false): AssistantMessage => ({
    id,
    role,
    text: "",
    occurred_at: "",
    ...(asks ? { questions: [{ id: "q1", text: "Who?", options: ["A", "B"], suggested: 0 }] } : {}),
  });

  it("are those the user wrote after", () => {
    const passed = passedOverQuestions([
      message("m1", "user"),
      message("m2", "assistant", true),
      message("m3", "event"),
      message("m4", "user"),
      message("m5", "assistant", true),
      message("m6", "event"),
    ]);
    expect([...passed]).toEqual(["m2"]);
  });
});

describe("a question's number keys", () => {
  it("pick an option, or Something else after them", () => {
    expect(pickedByKey("1", 3)).toBe(0);
    expect(pickedByKey("3", 3)).toBe(2);
    expect(pickedByKey("4", 3)).toBe(3);
    expect(pickedByKey("5", 3)).toBeNull();
    expect(pickedByKey("0", 3)).toBeNull();
    expect(pickedByKey("a", 3)).toBeNull();
  });
});

describe("heldCards", () => {
  const message = (id: string, role: "user" | "assistant") =>
    ({ id, role, text: "" }) as AssistantMessage;
  const card = (id: string, message_id: string, type: AssistantAction["type"]) =>
    ({ id, message_id, type, status: "proposed" }) as AssistantAction;
  const messages = [message("m1", "assistant"), message("m2", "user"), message("m3", "assistant")];

  it("replaces an older card of a kind there is one of at a time", () => {
    const held = heldCards(
      messages,
      [card("a", "m1", "create_app"), card("b", "m3", "create_app")],
      false,
    );
    expect(held.get("a")).toMatch(/Replaced/);
    expect(held.has("b")).toBe(false);
  });

  it("keeps the Build it cards of two plans, and replaces an older one for the same plan", () => {
    const build = (id: string, message_id: string, plan_id: string) => ({
      ...card(id, message_id, "build_plan"),
      plan_id,
    });
    const two = heldCards(
      messages,
      [build("a", "m1", "plan-a"), build("b", "m3", "plan-b")],
      false,
    );
    expect(two.size).toBe(0);
    const same = heldCards(
      messages,
      [build("a", "m1", "plan-a"), build("b", "m3", "plan-a")],
      false,
    );
    expect(same.get("a")).toMatch(/Replaced/);
    expect(same.has("b")).toBe(false);
  });

  it("keeps work orders side by side", () => {
    const held = heldCards(
      messages,
      [card("a", "m1", "create_work_order"), card("b", "m3", "create_work_order")],
      false,
    );
    expect(held.size).toBe(0);
  });

  it("holds a card while Mayka answers a message written after it", () => {
    const asked = messages.slice(0, 2);
    expect(heldCards(asked, [card("a", "m1", "create_app")], true).get("a")).toMatch(/Waiting/);
    expect(heldCards(asked, [card("a", "m1", "create_app")], false).size).toBe(0);
  });
});

describe("pinnedCard", () => {
  const message = (id: string, role: "user" | "assistant" | "event") =>
    ({ id, role, text: "" }) as AssistantMessage;
  const card = (id: string, message_id: string, status: AssistantAction["status"] = "proposed") =>
    ({ id, message_id, type: "create_work_order", status }) as AssistantAction;

  it("leaves a card under the chat's last message where it is", () => {
    const messages = [message("m1", "user"), message("m2", "assistant"), message("e1", "event")];
    expect(pinnedCard(messages, [card("a", "m2")])).toBeNull();
  });

  it("pins the oldest waiting card once the chat has moved past it", () => {
    const messages = [
      message("m1", "assistant"),
      message("m2", "user"),
      message("m3", "assistant"),
      message("m4", "user"),
      message("m5", "assistant"),
    ];
    const pinned = pinnedCard(messages, [
      card("settled", "m1", "applied"),
      card("b", "m3"),
      card("a", "m1"),
      card("latest", "m5"),
    ]);
    expect(pinned?.action.id).toBe("a");
    expect(pinned?.count).toBe(2);
  });
});

describe("what became of a card", () => {
  it("says Mayka withdrew it, and why", () => {
    const withdrawn = card({
      type: "create_work_order",
      status: "dismissed",
      withdrawn: true,
      result: "The button is already blue.",
    });
    expect(cardStatusLabel(withdrawn)).toBe("Withdrawn");
    expect(cardResultLine(withdrawn)).toBe("Mayka withdrew this: The button is already blue.");
    expect(cardResultLine(card({ status: "dismissed", withdrawn: true }))).toBe(
      "Mayka withdrew this.",
    );
  });

  it("reads as before for every other card", () => {
    expect(cardStatusLabel(card({ status: "dismissed" }))).toBe("Dismissed");
    expect(cardStatusLabel(card({ status: "applied" }))).toBe("Done");
    expect(cardStatusLabel(card({ status: "applied", settled: true }))).toBe("No longer needed");
    expect(cardResultLine(card({ status: "applied", result: "Already started." }))).toBe(
      "Already started.",
    );
    expect(cardResultLine(card({ status: "dismissed" }))).toBe("");
  });

  it("no longer waits above the message box", () => {
    const messages = [
      { id: "msg_1", role: "assistant" },
      { id: "msg_2", role: "user" },
    ] as AssistantMessage[];
    expect(pinnedCard(messages, [card({ status: "proposed" })])?.count).toBe(1);
    expect(pinnedCard(messages, [card({ status: "dismissed", withdrawn: true })])).toBeNull();
  });
});
