import { useEffect, useState } from "react";
import { ApiError } from "../api/client";
import { addMemory, deleteMemory, listMemories, saveMemory, type Memory } from "../api/memory";

// What Mayka remembers in one scope (MAYKA_MEMORY_PLAN.md, Decision 8): each
// memory with when and how she kept it, to fix or delete, and room to add
// one. Wrong memories must be easy to fix.
export function MemorySection({ scope, intro }: { scope: string; intro: string }) {
  const [memories, setMemories] = useState<Memory[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let live = true;
    listMemories(scope)
      .then((listed) => live && setMemories(listed))
      .catch((e) => live && setError(describe(e)));
    return () => {
      live = false;
    };
  }, [scope, attempt]);

  const run = async (work: () => Promise<void>) => {
    setError(null);
    try {
      await work();
    } catch (e) {
      setError(describe(e));
    }
  };

  return (
    <section className="panel memory">
      <h2>What Mayka remembers</h2>
      <p className="muted">{intro}</p>
      {error && <div className="banner banner--error">{error}</div>}
      {memories === null && error && (
        <button
          onClick={() => {
            setError(null);
            setAttempt((n) => n + 1);
          }}
        >
          Try again
        </button>
      )}
      {memories === null && !error && <p className="muted">Loading…</p>}
      {memories !== null && memories.length === 0 && !adding && (
        <p className="muted">Nothing yet. She keeps decisions and preferences as you talk.</p>
      )}
      {memories !== null && memories.length > 0 && (
        <ul className="memory__list">
          {memories.map((memory) =>
            editing === memory.id ? (
              <li key={memory.id} className="memory__item">
                <MemoryForm
                  initial={memory}
                  onCancel={() => setEditing(null)}
                  onSave={(title, detail) =>
                    run(async () => {
                      const saved = await saveMemory(scope, memory.id, title, detail);
                      setMemories(
                        (all) => all?.map((m) => (m.id === saved.id ? saved : m)) ?? null,
                      );
                      setEditing(null);
                    })
                  }
                />
              </li>
            ) : (
              <li key={memory.id} className="memory__item">
                <div className="memory__text">
                  <span className="memory__title">{memory.title}</span>
                  {memory.detail && <span className="memory__detail">{memory.detail}</span>}
                  <span className="muted memory__meta">
                    {keptBy(memory)} · {new Date(memory.updated_at).toLocaleDateString()}
                    {memory.review && " · its work closed, may no longer hold"}
                  </span>
                </div>
                <div className="memory__buttons">
                  <button onClick={() => setEditing(memory.id)}>Edit</button>
                  <button
                    className="danger"
                    onClick={() =>
                      void run(async () => {
                        await deleteMemory(scope, memory.id);
                        setMemories((all) => all?.filter((m) => m.id !== memory.id) ?? null);
                      })
                    }
                  >
                    Delete
                  </button>
                </div>
              </li>
            ),
          )}
        </ul>
      )}
      {adding ? (
        <MemoryForm
          onCancel={() => setAdding(false)}
          onSave={(title, detail) =>
            run(async () => {
              const added = await addMemory(scope, title, detail);
              setMemories((all) => [added, ...(all ?? []).filter((m) => m.id !== added.id)]);
              setAdding(false);
            })
          }
        />
      ) : (
        memories !== null && <button onClick={() => setAdding(true)}>Add a memory</button>
      )}
    </section>
  );
}

function MemoryForm({
  initial,
  onSave,
  onCancel,
}: {
  initial?: Memory;
  onSave: (title: string, detail: string) => Promise<void>;
  onCancel: () => void;
}) {
  const [title, setTitle] = useState(initial?.title ?? "");
  const [detail, setDetail] = useState(initial?.detail ?? "");
  const [busy, setBusy] = useState(false);
  return (
    <form
      className="memory__form"
      onSubmit={(e) => {
        e.preventDefault();
        if (!title.trim()) return;
        setBusy(true);
        void onSave(title.trim(), detail.trim()).finally(() => setBusy(false));
      }}
    >
      <input
        value={title}
        maxLength={160}
        placeholder="The fact, in one line"
        aria-label="Memory"
        autoFocus
        onChange={(e) => setTitle(e.target.value)}
        disabled={busy}
      />
      <textarea
        value={detail}
        maxLength={800}
        rows={2}
        placeholder="Why, or what else matters (optional)"
        aria-label="Detail"
        onChange={(e) => setDetail(e.target.value)}
        disabled={busy}
      />
      <div className="row">
        <button className="primary" type="submit" disabled={busy || !title.trim()}>
          {busy ? "Saving…" : "Save"}
        </button>
        <button type="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function keptBy(memory: Memory): string {
  switch (memory.by) {
    case "user":
      return "You wrote it";
    case "librarian":
      return "Kept from a chat";
    default:
      return "Mayka kept it";
  }
}

function describe(e: unknown): string {
  return e instanceof ApiError ? e.message : String(e);
}
