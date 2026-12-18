# Mayka's memory

Agreed 2026-12-18. Mayka runs inside a provider session (Claude Code or
Codex) that Commitarium resumes turn after turn and replaces every 30 turns,
on an agent or model change, or when a chat moves. Today:

- Her rules go only into a session's first message. Later turns say
  "Continue as Mayka … following the same rules", so when the provider
  compacts a long session the rules are summarised with everything else.
- Every turn sends the full state and about fifteen instruction blocks again,
  though most never change. A session carries many near-identical copies.
  That costs tokens, brings compaction sooner, and old copies can mislead.
- A new session reads the rules, her notes (one block per scope) and the
  last 16 messages, each cut at 2,000 characters. Anything older that is not
  in her notes is gone.
- Claude Code may load its own memory and `CLAUDE.md` files, which we
  neither see nor control.

The split this plan keeps: **the provider owns the context inside a session,
Commitarium owns memory across sessions.** They must not both do memory.

Steps are in order of impact for effort. Each is its own PR.

## Decisions

1. **A stable system prompt.** Her rules and every instruction block that
   does not change from turn to turn go into the provider's system prompt,
   sent with every call: `--append-system-prompt` for Claude Code,
   `developerInstructions` on thread start and resume for Codex. Compaction
   never touches it, and it caches. The worker contract gets a
   `system_prompt` field next to `instructions`. Blocks that do change (the
   plan while planning, focus, outputs) stay in the turn.

2. **One memory: ours.** Mayka's Claude Code runs without its own auto
   memory and without user or project `CLAUDE.md` files (settings sources
   and an explicit setting; `--bare` is not an option, as it also changes
   sign-in). Codex likewise skips `AGENTS.md` and its own memory if it
   loads them. Agents on work orders are unchanged: there the project's own
   files are meant to be read.

3. **Only changes per turn.** A session's first turn sends the full state.
   Later turns send what changed since the state the session last saw, as
   changed lines ("state unchanged" when nothing did), plus recent actions
   and the message. The chat keeps the last state sent and the session it
   was sent in; a retry or a new session sends it whole again. Her lookup
   tool (7) can read the full state at any time.

4. **A handover note at each session change.** Before a session is
   replaced, the librarian (6; its first form, writing only the note, comes
   with this step) writes a short note: what was decided, where
   the chat is heading, what is open, what the user cares about. The next
   session starts from the rules, her memory, the note and the recent
   messages. A chat moved into a project gets its note too.

5. **Memory with scopes and an index.** Memories are short facts with a
   title, a line of detail, a date, and the scope they belong to:
   - **you**, across all projects and apps (preferences, how you work);
   - **workspace**;
   - **project** (decisions and why, direction, what was tried and dropped).

   A memory can point at a work order or vision item; when that closes the
   memory is marked for review instead of going stale quietly. A session
   starts with the index for its scopes (titles only, capped), and she reads
   a memory's detail when she needs it. Today's notes become memories.
   Memory holds only what is not recorded elsewhere: work orders, the
   vision, the code, the project's decision records (ADR-042) and git
   history are read from the source, not copied.

   She saves directly when the user asks ("remember that we deploy on
   Mondays") or states a lasting preference, with a `remember` action through
   her act tool (taken, with a line in the chat), and `forget` likewise.

6. **The librarian.** A background job on the user's cheapest model tier
   for Mayka's agent. It reads the turns since it last read (the messages and
   her actions, not tool output or state), the memory index and the last
   handover note, and:
   1. lists candidates worth keeping and writes the handover note;
   2. decides each candidate against existing memories: add, update one,
      delete one, or nothing (the usual answer). Each decision is a fixed
      choice, behind a small interface, so a decision model could replace
      this step later.

   It runs when a session is replaced, when a chat has been idle an hour,
   and before a chat moves. It keeps a "read up to turn N" mark, so no turn
   is read twice. It never blocks a turn; if it fails, the next trigger
   covers the same turns.

7. **A lookup tool.** Mayka searches past chats, memories, decisions and
   work-order history of her scope with full-text search, with filters
   (kind, project, since). No embeddings or vector database; revisit only if
   search misses too much. Code and the project's docs she already reads in
   her checkout.

8. **Memory you can see and edit.** A Memory section on the project and
   workspace pages and one in Settings for "you", on desktop and phone:
   each memory with its date and where it came from, to edit or delete.
   Wrong memories must be easy to fix.

Later, only if needed: hints each turn from search once memory outgrows its
index, and a fast decision model for the librarian's step 2.

## Measuring it

Before step 1, record a baseline; after each step, run the same again.

- **Token use.** Per-turn usage is already stored per chat. A fixed script
  of 40 user messages on a throwaway project (questions, a work order, a
  change of mind, a deploy) run through the dev stack: total input tokens,
  cached share, turns until the provider compacts, and time to first reply
  word. Steps 1 and 3 should cut input tokens and raise the cached share.
- **Memory checks**, added to [MAYKA_SCENARIOS.md](../MAYKA_SCENARIOS.md)
  and run with the session length lowered so resets happen within a short
  chat:
  - *Across a reset:* a decision made early is known after two resets.
  - *Across chats:* a decision in one project chat is known in another chat
    of the same project.
  - *You scope:* a preference stated in project A applies in project B.
  - *Change of mind:* a reversed decision is remembered in its new form,
    and the old one is gone.
  - *Forget:* "forget that" removes it, and it is not used again.
  - *Not everything:* a passing remark ("I'm tired today") is not saved.
  - *No leaking:* a project fact does not appear in another project.
  - *Rules hold:* after many turns and a compaction, she still follows a
    hard limit (scenario "Hard limits").
- **Librarian checks** in Go tests with a fake worker: fixed transcripts
  and memory sets with the expected add, update, delete or nothing, so the
  plumbing is tested in CI. Its judgment is checked by the scenarios above.

Live runs spend the user's subscription, so they run by hand, not in CI.

## Order

| PR | Steps | What it gives |
|---|---|---|
| A | 1, 2, 3 | Lean turns: stable rules, one memory system, no repeated state |
| B | 4 | Continuity across resets |
| C | 5, 6 | Memory she keeps, filled by the librarian |
| D | 8 | Memory you can see and fix |
| E | 7 | Looking things up instead of remembering |
