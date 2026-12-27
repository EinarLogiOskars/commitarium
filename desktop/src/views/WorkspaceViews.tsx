import { useState } from "react";
import { ApiError } from "../api/client";
import { renameGroup, setGroupSay, type Group } from "../api/groups";
import type { Project } from "../api/types";
import { ASSISTANT_CHANGED } from "./chatEvents";
import { MemorySection } from "./MemorySection";

// A workspace's own views in the chat shell (ONE_MAYKA_PLAN.md, Decision 3):
// its card beside its chats, and its settings in the centre.

/** Beside a workspace's chat: its projects, each opening its own chats. */
export function WorkspaceCard({
  members,
  onOpenProject,
  onOpenSettings,
}: {
  members: Project[];
  onOpenProject: (projectId: string) => void;
  onOpenSettings: () => void;
}) {
  return (
    <section className="shell-card">
      <h2 className="shell-card__head">Workspace</h2>
      <p className="muted shell-card__text">
        Mayka sees every project here in full and acts on each, naming the one she means.
      </p>
      {members.length === 0 ? (
        <p className="muted shell-card__text">
          No projects yet. Move one in from its menu in the sidebar, or from its settings.
        </p>
      ) : (
        <ul className="workspace-card__projects">
          {members.map((p) => (
            <li key={p.id}>
              <button className="shell-card__link" onClick={() => onOpenProject(p.id)}>
                {p.name}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="shell-card__links">
        <button className="shell-card__link" onClick={onOpenSettings}>
          Workspace settings
        </button>
      </div>
    </section>
  );
}

/** A workspace's settings: its name, Mayka's say there, and Delete. */
export function WorkspaceSettings({
  group,
  onUpdated,
  onDelete,
}: {
  group: Group;
  onUpdated: (group: Group) => void;
  /** Asks to delete it; the shell confirms. */
  onDelete: () => void;
}) {
  return (
    <>
      <h1 className="workspace-settings__title">{group.name}</h1>
      {/* Each field starts from what is stored, again once it changes
          elsewhere: a rename from the sidebar, or words Mayka kept. */}
      <WorkspaceName key={group.name} group={group} onUpdated={onUpdated} />
      <WorkspaceSay key={group.say_words ?? ""} group={group} onUpdated={onUpdated} />
      <MemorySection
        key={group.id}
        scope={group.id}
        intro="Facts Mayka keeps about this workspace as a whole. She reads them in its chat and its projects' chats."
      />
      <section className="panel">
        <h2>Delete workspace</h2>
        <p className="muted">
          Its projects stay, moved out of it, with their own chats. The workspace&apos;s own chats
          are deleted.
        </p>
        <button className="danger" onClick={onDelete}>
          Delete workspace
        </button>
      </section>
    </>
  );
}

function WorkspaceName({ group, onUpdated }: { group: Group; onUpdated: (g: Group) => void }) {
  const [name, setName] = useState(group.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const changed = name.trim() !== "" && name.trim() !== group.name;
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      onUpdated(await renameGroup(group.id, name.trim()));
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section className="panel">
      <h2>Name</h2>
      {error && <div className="banner banner--error">{error}</div>}
      <form
        className="row"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed) void save();
        }}
      >
        <input
          value={name}
          maxLength={120}
          aria-label="Workspace name"
          onChange={(e) => setName(e.target.value)}
          disabled={busy}
        />
        <button className="primary" type="submit" disabled={busy || !changed}>
          {busy ? "Saving…" : "Rename"}
        </button>
      </form>
    </section>
  );
}

// Mayka's say in the workspace: her words on how the user likes her to
// work, which every project here reads beside its own.
function WorkspaceSay({ group, onUpdated }: { group: Group; onUpdated: (g: Group) => void }) {
  const [words, setWords] = useState(group.say_words ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      onUpdated(await setGroupSay(group.id, words.trim()));
      window.dispatchEvent(new Event(ASSISTANT_CHANGED));
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const wordsChanged = words.trim() !== (group.say_words ?? "").trim();
  return (
    <section className="panel">
      <h2>How Mayka works here</h2>
      {error && <div className="banner banner--error">{error}</div>}
      <p className="muted">
        What you ask Mayka for, she finishes. What she thinks of herself, she asks you about first.
      </p>
      <label className="workspace-settings__words">
        In her words
        <textarea
          rows={4}
          maxLength={2000}
          value={words}
          placeholder='Such as "ask me before every merge" or "deploy after each change"'
          onChange={(e) => setWords(e.target.value)}
          disabled={busy}
        />
      </label>
      <div className="row">
        <button className="primary" onClick={() => void save()} disabled={busy || !wordsChanged}>
          {busy ? "Saving…" : "Save words"}
        </button>
      </div>
      <p className="muted note">
        Every project here reads these words beside its own. You can also tell Mayka in the
        workspace&apos;s chat; she keeps it here.
      </p>
    </section>
  );
}

function describe(e: unknown): string {
  return e instanceof ApiError ? e.message : String(e);
}
