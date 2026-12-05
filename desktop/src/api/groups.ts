import { request } from "./client";
import type { AssistantMode, Project } from "./types";

// Workspaces (ONE_MAYKA_PLAN.md, Decision 3): a layer above projects with
// chats of its own and a say its projects follow. The UI says Workspace; the
// API calls it a group (grp_…), as "workspace" already means an agent's
// checkout.

export interface Group {
  id: string;
  name: string;
  assistant_mode: AssistantMode;
  /** Her words for the workspace; absent when none. */
  say_words?: string;
  created_at: string;
  updated_at: string;
}

/** Whether a chat scope is a workspace's. */
export const isGroupScope = (scope: string) => scope.startsWith("grp_");

const groupPath = (id: string) => `/api/v1/groups/${encodeURIComponent(id)}`;

export const listGroups = (): Promise<Group[]> => request("/api/v1/groups");

export const getGroup = (id: string): Promise<Group> => request(groupPath(id));

export const createGroup = (name: string): Promise<Group> =>
  request("/api/v1/groups", { method: "POST", body: { name } });

export const renameGroup = (id: string, name: string): Promise<Group> =>
  request(`${groupPath(id)}/name`, { method: "PUT", body: { name } });

/** Sets the workspace's level, her words ("" clears them), or both. */
export const setGroupSay = (
  id: string,
  say: { assistant_mode?: AssistantMode; words?: string },
): Promise<Group> => request(`${groupPath(id)}/say`, { method: "PUT", body: say });

/** Deletes the workspace: its projects stay, moved out; its chats go. */
export const deleteGroup = (id: string): Promise<void> =>
  request(groupPath(id), { method: "DELETE" });

/** Moves a project into a workspace, or out of any with null. */
export const moveProjectToGroup = (projectId: string, groupId: string | null): Promise<Project> =>
  request(`/api/v1/projects/${encodeURIComponent(projectId)}/group`, {
    method: groupId ? "PUT" : "DELETE",
    ...(groupId ? { body: { group_id: groupId } } : {}),
  });
