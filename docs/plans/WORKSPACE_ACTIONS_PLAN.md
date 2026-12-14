# Mayka sets up workspaces (0.19.0)

Agreed 2026-12-14. Workspaces (0.17.0, [ONE_MAYKA_PLAN.md](ONE_MAYKA_PLAN.md)
Decision 3) group related projects, such as an API and its UIs, with a chat
of their own. Today Mayka knows of them only inside a workspace chat. When
the user describes an app that should be split, or a project that has grown
into several, she can neither say so nor set it up: only the user can create
a workspace or move projects.

This plan gives her the knowledge everywhere and the actions to act on it.
She judges when a workspace fits; the instructions say what workspaces are
and what she can do, not when to split ([trust the model](../adr/0041-one-mayka-with-her-own-say.md)).

## Decisions

1. **She knows workspaces in every chat, in Developer mode,** where the
   app shows workspaces. The top-level chat and every
   project chat get a short description: what a workspace is (related
   projects with a chat of their own, which sees them all, reads their code
   and lets work in one wait for another), and the actions below. No list of
   when to split. Her state names each project's workspace, so she can
   move them.

2. **`create_workspace`** (`title`, optional `project_ids`), always waits for
   the user's approval, as it moves projects.
   - **Top level:** creates the workspace, moves the named projects in, and
     moves this chat into the workspace's chats, as `create_app` moves a chat
     into its new project. She then proposes the workspace's new projects
     there with `create_app` or `plan_project`, which already make them
     members.
   - **Project chat:** creates the workspace and moves this project in (with
     any others named). The chat stays the project's.
   - **Workspace chat:** refused; workspaces do not nest.

3. **A project chat in a workspace may add a sibling.** `create_app` and
   `plan_project`, refused in a project chat today, are allowed when the
   project is in a workspace: the new project joins that workspace, and the
   chat stays with its project. Together with 2 this lets her turn one
   project into a workspace without leaving its chat.

4. **`move_project`** (`project_id`, `workspace_id`, empty to move out),
   always waits for approval.
   - **Top level:** any project, any workspace.
   - **Project chat:** this project only, into a workspace or out.
   - **Workspace chat:** one of its projects out, or a project outside it in.
   Moving changes no chats, and a cross-project `after` that points at a
   project moving out stays, as it does when the user moves it.

5. **`delete_workspace`** (`workspace_id`), always waits for approval, from
   the top level or the workspace's own chat. As when the user deletes one,
   its projects stay (moved out) and only the workspace's chats go, the chat
   she proposed it in included. It is refused while one of those chats is
   working.

6. **Splitting a project needs no action of its own.** It is these actions
   plus work orders she already has, and the instructions describe it in a
   few lines:
   - the project joins a workspace (2 or 4);
   - the new project is created in it (3, or `create_app` in the workspace
     chat), its brief naming what it takes over from its sibling, which its
     agents read in their read-only copy;
   - a work order on the old project removes what moved and uses the new
     one, with `after` on the new project's work (`after_when deployed` when
     it needs it live).
   If live testing shows this is not enough, a `split_project` action
   follows in its own slice.

7. **Approval.** All three new actions are hard limits: they wait for the
   user whatever the say, also when the user asked for them in words, like
   the other moves and removals (ADR-0041 hard limits).
   The card says plainly what moves where and, for a deletion, which chats
   go.

8. **The app follows the chat.** When `create_workspace` moves the top-level
   chat, the app opens it in the workspace, as it does after `create_app`.
   The cards for the new actions name the workspace and the projects.

## Slices

- **WA1** This plan.
- **WA2 Coordinator.** The three action types and their validation, the
  per-scope rules (2–5), hard limits, applying them through the existing
  group routes, moving a top-level chat into a workspace, and `create_app` /
  `plan_project` from a project chat in a workspace. Tests.
- **WA3 Mayka and the app.** Her instructions in every scope (1, 6), the
  cards in the app, and following the moved chat.
- **WA4 Live test** on the homelab: an app described as API plus two UIs
  from the top level; a project turned into a workspace from its own chat;
  a split; moving out; deleting a workspace.
