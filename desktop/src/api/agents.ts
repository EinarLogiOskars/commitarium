// Agents: provider accounts managed by the coordinator (ADR-016). Their
// credentials are connected through the desktop backend, never sent here.

import { request } from "./client";
import type { Agent, AgentModels, AgentProvider, AgentProviders } from "./types";

export const listAgents = (): Promise<Agent[]> => request("/api/v1/agents");

export const createAgent = (name: string, provider: AgentProvider): Promise<Agent> =>
  request("/api/v1/agents", { method: "POST", body: { name, provider } });

export const renameAgent = (id: string, name: string): Promise<Agent> =>
  request(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "PATCH", body: { name } });

export const deleteAgent = (id: string): Promise<void> =>
  request(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "DELETE" });

/** An agent whose usage limit has paused work, with when it resets. */
export interface AgentLimit {
  agent: string;
  resets_at?: string;
  waiting: number;
}

/** The agents at their usage limit right now. */
export const getAgentLimits = (): Promise<{ limits: AgentLimit[] }> =>
  request("/api/v1/agents/limits");

/** One of an agent's account usage limits, as it last reported while working. */
export interface UsageWindow {
  name: string;
  used_percent?: number;
  resets_at?: string;
  limited: boolean;
}

export interface AgentUsage {
  agent: string;
  windows: UsageWindow[];
  /** When the agent last reported; absent until it has worked. */
  observed_at?: string;
}

/** Each connected agent's latest usage report. */
export const getAgentUsage = (): Promise<{ agents: AgentUsage[] }> =>
  request("/api/v1/agents/usage");

/** The agents and models the coordinator suggests for new work (ADR-027):
 * a form starts from them, and the user may change them. Refused with
 * no_agent_available, in plain words, when no agent can take work. */
export interface WorkSuggestion {
  agent_providers: AgentProviders;
  agent_models: AgentModels;
  /** Why these agents, in plain words. */
  reason: string;
}

export const getWorkSuggestion = (): Promise<WorkSuggestion> =>
  request("/api/v1/work-choice/suggestion");
