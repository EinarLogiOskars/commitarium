import { useCallback, useEffect, useState } from "react";
import { ApiError } from "../api/client";
import { deleteChat, listChats, restoreChat, type ChatSummary } from "../api/assistant";
import { Overlay } from "./Overlay";

/** Where a chat lives: its scope, and that place's name as the sidebar has it. */
export interface ChatPlace {
  scope: string;
  name: string;
}

// A scope's first chat is "main" in every scope, so a chat is told by both.
const keyOf = (chat: ChatSummary) => `${chat.scope}/${chat.id}`;

/** The archived chats among every place's chats, the latest used first. */
export function archivedOf(lists: ChatSummary[][]): ChatSummary[] {
  return lists
    .flat()
    .filter((chat) => chat.archived)
    .sort((a, b) => b.used_at.localeCompare(a.used_at));
}

// The archived chats of every project, workspace and the top level: hidden
// from the sidebar, each to restore as it was or delete for good.
export function ArchivedChats({
  places,
  onRestored,
  onClose,
}: {
  places: ChatPlace[];
  onRestored: (chat: ChatSummary) => void;
  onClose: () => void;
}) {
  const [chats, setChats] = useState<ChatSummary[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  // Delete asks once more, on the row itself.
  const [confirming, setConfirming] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const scopes = places.map((place) => place.scope).join(" ");

  const load = useCallback(async () => {
    const lists = await Promise.all(
      scopes
        .split(" ")
        .filter(Boolean)
        .map((scope) => listChats(scope, true).catch(() => [])),
    );
    setChats(archivedOf(lists));
  }, [scopes]);

  useEffect(() => {
    void load();
  }, [load]);

  const act = async (chat: ChatSummary, what: () => Promise<unknown>, then?: () => void) => {
    setBusy(keyOf(chat));
    setError(null);
    try {
      await what();
      setChats((current) => current?.filter((c) => keyOf(c) !== keyOf(chat)) ?? null);
      then?.();
    } catch (e) {
      setError(
        e instanceof ApiError && e.status === 409
          ? "Mayka is still answering in this chat. Try again once she has finished."
          : e instanceof Error
            ? e.message
            : String(e),
      );
    } finally {
      setBusy(null);
      setConfirming(null);
    }
  };

  const nameOf = (scope: string) => places.find((place) => place.scope === scope)?.name ?? "";

  return (
    <Overlay title="Archived chats" onClose={onClose}>
      <div className="archived">
        {chats === null && <p className="muted">Loading…</p>}
        {chats?.length === 0 && (
          <p className="muted">
            No archived chats. Archive a chat from its menu to hide it without deleting it.
          </p>
        )}
        {error && <p className="chat-view__error">{error}</p>}
        <ul className="archived__list">
          {chats?.map((chat) => (
            <li key={keyOf(chat)} className="archived__row">
              <div className="archived__text">
                <span className="archived__title">{chat.title || "New chat"}</span>
                <span className="muted archived__place">
                  {[nameOf(chat.scope), new Date(chat.used_at).toLocaleDateString()]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </div>
              <div className="archived__actions">
                <button
                  className="ghost"
                  disabled={busy !== null}
                  onClick={() =>
                    void act(
                      chat,
                      () => restoreChat(chat.scope, chat.id),
                      () => onRestored(chat),
                    )
                  }
                >
                  Restore
                </button>
                {confirming === keyOf(chat) ? (
                  <button
                    className="danger"
                    disabled={busy !== null}
                    onClick={() => void act(chat, () => deleteChat(chat.scope, chat.id))}
                  >
                    Delete for good
                  </button>
                ) : (
                  <button
                    className="ghost"
                    disabled={busy !== null}
                    onClick={() => setConfirming(keyOf(chat))}
                  >
                    Delete
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
      </div>
    </Overlay>
  );
}
