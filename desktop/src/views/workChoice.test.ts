import { describe, expect, it } from "vitest";
import { choiceMade } from "./workChoice";
import { pickModel } from "./useModels";
import { assistantGuidance } from "./setupGuidance";
import type { Agent, AgentProvider } from "../api/types";

// The ranking of agents and the default models are the coordinator's
// (GET /api/v1/work-choice/suggestion, suggested_model); its Go tests cover
// them. The app keeps what the user chose.

const agent = (id: string, provider: AgentProvider): Agent => ({
  id,
  name: id,
  provider,
  created_at: "2026-10-13T11:00:00Z",
  updated_at: "2026-10-13T11:00:00Z",
});

describe("the user's choice of agents and models", () => {
  it("counts as made once the lead's agent and model are named", () => {
    expect(choiceMade(undefined, undefined)).toBe(false);
    expect(
      choiceMade(
        { lead: "codex", reviewer: "claude", lead_agent: "", reviewer_agent: "" },
        { lead: "gpt-6-luna", reviewer: "" },
      ),
    ).toBe(false);
    expect(
      choiceMade(
        { lead: "codex", reviewer: "claude", lead_agent: "codex", reviewer_agent: "claude" },
        { lead: "gpt-6-luna", reviewer: "claude-sonnet-5-5" },
      ),
    ).toBe(true);
  });

  it("keeps a model the agent offers, else takes the suggested one, else the first", () => {
    const models = [
      { id: "claude-fable-5-1", display_name: "Fable" },
      { id: "claude-sonnet-5-5", display_name: "Sonnet" },
    ];
    expect(pickModel(models, "claude-fable-5-1", "claude-sonnet-5-5")).toBe("claude-fable-5-1");
    expect(pickModel(models, "gpt-6-luna", "claude-sonnet-5-5")).toBe("claude-sonnet-5-5");
    expect(pickModel(models, "gpt-6-luna", "gone")).toBe("claude-fable-5-1");
    expect(pickModel([], "gpt-6-luna", "claude-sonnet-5-5")).toBe("");
  });
});

describe("what the assistant needs set up", () => {
  const settings = { agent: "codex", model: "gpt-6-luna" };
  it("asks for an agent first, then for the assistant's choice", () => {
    expect(assistantGuidance(null, settings)).toBeNull();
    expect(assistantGuidance([], settings)).toBe("add_agent");
    expect(assistantGuidance([agent("claude", "claude")], { agent: "", model: "" })).toBe(
      "set_up_assistant",
    );
    // An agent that was removed is no longer a choice.
    expect(assistantGuidance([agent("claude", "claude")], settings)).toBe("set_up_assistant");
    expect(assistantGuidance([agent("codex", "codex")], settings)).toBeNull();
  });
});
