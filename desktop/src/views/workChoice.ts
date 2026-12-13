// The agents and models a work order runs on (ADR-027). The coordinator
// suggests them; the user (or Mayka) chooses.

import type { AgentModels, AgentProviders } from "../api/types";

/** The agents and models a work order runs on. */
export interface WorkChoice {
  agent_providers: AgentProviders;
  agent_models: AgentModels;
}

/** Whether a work order already names its agents and models. */
export function choiceMade(providers?: AgentProviders, models?: AgentModels): boolean {
  return !!providers?.lead_agent && !!models?.lead;
}
