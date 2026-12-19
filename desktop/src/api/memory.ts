import { request } from "./client";

// Mayka's memory (MAYKA_MEMORY_PLAN.md): short facts she keeps across chats
// and sessions, in the user's own scope ("you"), a workspace's, or a
// project's. The user sees and fixes them here.

export interface Memory {
  id: string;
  scope: string;
  title: string;
  detail?: string;
  /** The work order it concerns, if any. */
  about?: string;
  /** The chat it came from. */
  chat?: string;
  /** Who kept it: Mayka in a turn, her librarian, or the user. */
  by: "mayka" | "librarian" | "user";
  /** Its work order closed: it may no longer hold. */
  review?: boolean;
  created_at: string;
  updated_at: string;
}

/** The scope of what Mayka remembers about the user, across projects. */
export const YOU = "you";

const base = (scope: string) => `/api/v1/assistant/memory/${encodeURIComponent(scope)}`;

export const listMemories = (scope: string): Promise<Memory[]> =>
  request<{ memories: Memory[] }>(base(scope)).then((r) => r.memories);

export const addMemory = (scope: string, title: string, detail: string): Promise<Memory> =>
  request<Memory>(base(scope), { method: "POST", body: { title, detail } });

export const saveMemory = (
  scope: string,
  id: string,
  title: string,
  detail: string,
): Promise<Memory> =>
  request<Memory>(`${base(scope)}/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: { title, detail },
  });

export const deleteMemory = (scope: string, id: string): Promise<void> =>
  request<void>(`${base(scope)}/${encodeURIComponent(id)}`, { method: "DELETE" });
