import { describe, expect, it } from "vitest";
import type { ChatSummary } from "../api/assistant";
import { archivedOf } from "./ArchivedChats";

const chat = (id: string, used_at: string, archived?: boolean): ChatSummary => ({
  id,
  scope: "prj_a",
  title: id,
  status: "idle",
  archived,
  used_at,
  created_at: used_at,
  updated_at: used_at,
});

describe("archivedOf", () => {
  it("keeps only the archived chats of every place, the latest used first", () => {
    const lists = [
      [chat("open", "2026-12-03"), chat("old", "2026-12-01", true)],
      [chat("new", "2026-12-20", true)],
      [],
    ];
    expect(archivedOf(lists).map((c) => c.id)).toEqual(["new", "old"]);
  });
});
