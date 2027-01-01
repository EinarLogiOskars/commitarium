# Coordinator API

The coordinator listens on `http://127.0.0.1:28080` when started through Docker
Compose. Every route but `GET /health` needs `Authorization: Bearer <token>`,
with the owner token from `.commitarium/internal/coordinator-token`
(COORDINATOR_ACCESS_PLAN.md); agents' run tokens open only their own work
order's artifact reads and plan-step transitions.
Exposing this API beyond the host loopback interface is unsupported.

## Routes

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/health` | Process health |
| `GET` | `/api/v1/attention` | Read one cross-project review-inbox and notification snapshot |
| `GET` | `/api/v1/models` | List persisted exact model catalogs for each provider role |
| `POST` | `/api/v1/models/refresh` | Refresh model catalogs from provider workers now |
| `GET` | `/api/v1/work-choice/suggestion` | Suggest agents and models for new work, which the user or the assistant may change |
| `POST` | `/api/v1/projects/{projectID}/preview-fix-session` | Open a session that fixes a failing preview with the user, on the suggested agent |
| `POST` | `/api/v1/projects/{projectID}/bring-in` | Store the patch of the user's local commits and start the work order that applies it, once per commit |
| `POST` | `/api/v1/projects/{projectID}/linked-repository/pull` | Pull from the linked repository; when main has diverged, ask Mayka to merge, once per commit |
| `GET` | `/api/v1/projects/{projectID}/usage` | Total a project's token usage and cost, by model and work order |
| `GET` | `/api/v1/model-guide` | Read the model guide: each model's tier, official or the user's |
| `PUT` | `/api/v1/model-guide/overrides/{model}` | Rate a model for the user |
| `DELETE` | `/api/v1/model-guide/overrides/{model}` | Return a model to the official guide |
| `POST` | `/api/v1/projects` | Create a project |
| `PUT` | `/api/v1/project-imports/{importID}` | Import committed Git history into a new private Forgejo-backed project |
| `GET` | `/api/v1/projects` | List projects for switching/selecting |
| `GET` | `/api/v1/projects/{projectID}` | Retrieve a project |
| `DELETE` | `/api/v1/projects/{projectID}` | Irreversibly delete a project and all project-owned internal artifacts |
| `GET` | `/api/v1/projects/{projectID}/repository-overview` | Read the internal repository's default-branch head, root tree, and optional README |
| `GET` | `/api/v1/projects/{projectID}/handoff` | Describe the canonical project head and ordered completed work for trusted-host synchronization |
| `GET` | `/api/v1/projects/{projectID}/merged-versions` | List the versions merged work left on the default branch, newest first, for the deploy page |
| `PUT` | `/api/v1/projects/{projectID}/agent-providers` | Select the default lead and reviewer providers for future work orders |
| `PUT` | `/api/v1/projects/{projectID}/agent-settings` | Atomically select default providers and exact models for future work orders |
| `PUT` | `/api/v1/projects/{projectID}/merge-policy` | Select the default merge behavior for future work orders |
| `PUT` | `/api/v1/projects/{projectID}/autonomy-policy` | Select the default phase checkpoint behavior for future work orders |
| `POST` | `/api/v1/projects/{projectID}/forgejo-repository` | Create or repair the project's private internal repository |
| `PUT` | `/api/v1/projects/{projectID}/forgejo-repository` | Verify and bind the project's internal repository |
| `GET` | `/api/v1/toolchain-presets` | List curated stacks with explicit runtime versions |
| `GET` | `/api/v1/projects/{projectID}/toolchain` | Read the project's effective runtime toolchain |
| `PUT` | `/api/v1/projects/{projectID}/toolchain` | Replace the project's internal runtime toolchain |
| `POST` | `/api/v1/projects/{projectID}/toolchain/detect` | Quickly suggest a toolchain from the repository root |
| `POST` | `/api/v1/projects/{projectID}/toolchain/assistant-sessions` | Start a stack-design or repository-verification conversation on a selected worker/model |
| `GET` | `/api/v1/projects/{projectID}/toolchain/assistant-sessions/{sessionID}` | Poll a stack assistant conversation |
| `POST` | `/api/v1/projects/{projectID}/toolchain/assistant-sessions/{sessionID}/messages` | Answer the setup assistant's question |
| `POST` | `/api/v1/projects/{projectID}/toolchain/assistant-sessions/{sessionID}/apply` | Apply the assistant's exact proposal as the project toolchain |
| `POST` | `/api/v1/projects/{projectID}/features` | Create a draft feature with optional per-order setting overrides |
| `GET` | `/api/v1/projects/{projectID}/features` | List the project's features by recent activity |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}` | Retrieve a feature |
| `PATCH` | `/api/v1/projects/{projectID}/features/{featureID}` | Rename a work order or session |
| `DELETE` | `/api/v1/projects/{projectID}/features/{featureID}` | Delete a work order and its isolated internal artifacts |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/messages` | Start a session's next agent turn |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/finish` | Finish a session: commit its work and enter the merge gate |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/transitions` | Apply an explicit feature transition |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/events` | Retrieve durable workflow history |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/events/stream` | Replay and stream workflow history with SSE |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/artifacts/{kind}` | Read the current durable handoff brief, goal draft, or implementation plan |
| `PUT` | `/api/v1/projects/{projectID}/features/{featureID}/artifacts/handoff_brief` | Replace the editable handoff brief using optimistic concurrency |
| `GET` | `/api/v1/agents` | List agents (provider accounts) |
| `POST` | `/api/v1/agents` | Add an agent |
| `PATCH` | `/api/v1/agents/{agentID}` | Rename an agent |
| `DELETE` | `/api/v1/agents/{agentID}` | Remove an agent no project or active work order uses |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/assistant` | Start (or return) the draft work order's clarification with the project assistant |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/assistant` | Read the clarification conversation and status |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/assistant/messages` | Reply to the assistant |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/accept` | Accept the handoff brief: `draft` → `ready` |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/reopen` | Reopen a ready work order for more clarification: `ready` → `draft` |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/implementation-plan/steps/{stepID}/transitions` | Record implementation-plan step progress |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/runs` | Start the configured workflow asynchronously |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/runs` | List the feature's run history and sessions |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/usage` | Total provider token usage for the feature by session role |
| `PUT` | `/api/v1/projects/{projectID}/features/{featureID}/workspace` | Reconcile the pinned planning checkout after goal acceptance |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/workspace` | Retrieve the durable checkout, reserved branch, and optional PR identity |
| `GET` | `/api/v1/projects/{projectID}/features/{featureID}/handoff` | Retrieve exact completed Git identities for trusted-host synchronization |
| `GET` | `/api/v1/runs/{runID}` | Retrieve run state and its ordered sessions |
| `POST` | `/api/v1/runs/{runID}/planning/reviewer` | Start the persistent reviewer with the lead's exact proposal |
| `POST` | `/api/v1/runs/{runID}/planning/round` | Continue the lead/reviewer discussion until plan submission or its safety limit |
| `POST` | `/api/v1/runs/{runID}/implementation` | Resume the same lead to implement and publish, or recheck its existing terminal publication |
| `POST` | `/api/v1/runs/{runID}/merge` | Merge the exact revision approved by both agents |
| `POST` | `/api/v1/runs/{runID}/pause` | Stop automatic handoffs at the next safe provider-turn boundary |
| `POST` | `/api/v1/runs/{runID}/resume` | Remove a run pause and dispatch its retained automatic checkpoint when applicable |
| `POST` | `/api/v1/runs/{runID}/recover` | Reconcile a recovery blocker, then optionally continue or replace its fenced conversation |
| `POST` | `/api/v1/runs/{runID}/reopen` | Reopen a failed run as a recovery blocker at its last turn |
| `POST` | `/api/v1/agents/{agentID}/logged-in` | Continue the runs that paused on the agent's expired login |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/return-to-ready` | Stop a started work order and return it to Ready, keeping its brief |
| `POST` | `/api/v1/projects/{projectID}/features/{featureID}/close` | Close a work order without merging it, keeping its history |
| `PUT` | `/api/v1/projects/{id}/name` | Rename a project or app (`{"name"}`, at most 120 characters); its repository keeps its own name |
| `PUT` | `/api/v1/projects/{id}/app` | Mark a project as an app (`{"app": true}`) or a project only; projects answer `app`. A project that changes kind takes that kind's level of the assistant's say |
| `GET` | `/api/v1/groups` | List the workspaces (groups, `grp_…`; ONE_MAYKA_PLAN.md Decision 3), each with `id`, `name`, `say_words` (absent when none), `created_at`, `updated_at` |
| `POST` | `/api/v1/groups` | Create a workspace (`{"name"}`, at most 120 characters) |
| `GET` | `/api/v1/groups/{id}` | Read a workspace |
| `PUT` | `/api/v1/groups/{id}/name` | Rename a workspace (`{"name"}`) |
| `PUT` | `/api/v1/groups/{id}/say` | Set the workspace's say (W3, ADR-044): `{"words": "…"}` (at most 2000 bytes; `""` clears them), Mayka's words on how the user likes her to work. Every member's chat reads them beside the project's own. Answers the workspace |
| `DELETE` | `/api/v1/groups/{id}` | Delete a workspace: its projects stay, moved out, and only its own chats go; `409 assistant_busy` while one of its chats still answers |
| `PUT` | `/api/v1/projects/{id}/group` | Move a project into a workspace (`{"group_id"}`), out of any other it was in; answers the project, whose `group_id` names its workspace (absent when in none). Its chats stay its own. A level the project set stays; one it did not set follows the new workspace's |
| `DELETE` | `/api/v1/projects/{id}/group` | Move a project out of its workspace; answers the project |
| `POST` | `/api/v1/runs/{runID}/interventions` | Queue a user message for the lead or reviewer and stop at the next safe boundary |
| `POST` | `/api/v1/attachments/{owner}` | Store a file attached to a message (see [Message attachments](#message-attachments)) |
| `GET` | `/api/v1/attachments/{owner}/{name}` | Read an attached file itself |
| `GET` | `/api/v1/runs/{runID}/planning/messages` | Retrieve the ordered lead/reviewer planning messages |
| `GET` | `/api/v1/runs/{runID}/planning/messages/stream` | Replay and stream ordered planning messages with SSE |
| `GET` | `/api/v1/sessions/{sessionID}` | Retrieve a session |
| `GET` | `/api/v1/sessions/{sessionID}/events` | Retrieve durable observable session activity |
| `GET` | `/api/v1/sessions/{sessionID}/events/stream` | Replay and stream observable session activity with SSE |
| `POST` | `/api/v1/sessions/{sessionID}/commands` | Send an idempotent message or supported control to a session |

## Global attention snapshot

`GET /api/v1/attention` assembles the cross-project state used by the desktop
review inbox and notification poller. Clients do not need to list every project,
feature, run, environment request, and validation job themselves.

```json
{
  "generated_at": "2026-09-23T12:00:00Z",
  "items": [
    {
      "id": "environment:env_example:requested:2026-09-23T11:59:00Z",
      "kind": "environment_approval",
      "severity": "warning",
      "actionable": true,
      "notify": "attention",
      "project_id": "prj_example",
      "project_name": "Example",
      "feature_id": "fea_example",
      "feature_title": "Add export",
      "run_id": "run_example",
      "environment_request_id": "env_example",
      "title": "Environment approval needed",
      "detail": "Install jq to run the repository checks.",
      "updated_at": "2026-09-23T11:59:00Z"
    }
  ],
  "running": [
    {
      "project_id": "prj_example",
      "project_name": "Example",
      "feature_id": "fea_running",
      "feature_title": "Improve search",
      "run_id": "run_running",
      "updated_at": "2026-09-23T11:58:00Z"
    }
  ]
}
```

Current kinds are `clarification`, `phase_checkpoint`, `round_cap`, `blocker`,
`paused`, `merge_approval`, `environment_approval`,
`environment_provisioning`, `environment_failed`, `validation_pending`,
`validation_running`, `validation_failed`, `run_failed`,
`auto_merge_completed`, `usage_limit`, `retrying`, `implementation_held`,
`merge_queued`, `autopilot_handling`, `autopilot_stalled`, and
`recovery_exhausted`. Severity is `info`, `warning`, or `error`.

`notify` is the coordinator's decision on whether an item interrupts the
user, so every client notifies alike. It is set with the kind:

| `notify` | Kinds |
|---|---|
| `attention` | `clarification`, `phase_checkpoint`, `round_cap`, `blocker`, `merge_approval`, `environment_approval`, `autopilot_stalled`, `recovery_exhausted` |
| `failure` | `environment_failed`, `validation_failed`, `run_failed` |
| `auto_merge` | `auto_merge_completed` |
| omitted (quiet) | `paused`, `environment_provisioning`, `validation_pending`, `validation_running`, `usage_limit`, `retrying`, `implementation_held`, `merge_queued`, `autopilot_handling` |

Quiet kinds are ordinary progress, the user's own doing, or go on by
themselves. Clients notify each item `id` at most once, skip items present
when they first load, and keep the user's own per-category switches; an item
moving to a new kind (`autopilot_handling` to `autopilot_stalled`, say) gets a
new `id`, so it notifies once in its new state.

An active environment request replaces the run's generic blocker so the inbox
does not show two cards for one cause. At the merge gate, the newest pending,
running, or failed validation attempt similarly replaces the generic merge
card. Actionable items sort first by newest activity. Up to 25 of the newest
automatic-merge completions are included as non-actionable notification/history
items. Item IDs remain stable for one observed condition and change when the
same resource enters a materially new status, so clients should deduplicate
notifications by `id`.

`running` is a separate newest-first projection of the newest run for each
non-terminal feature whose status is `running`. These entries are not attention
items and do not appear in the review inbox; the desktop uses them to explain
which provider turns could be interrupted by a stop-stack quit. Both `items`
and `running` are empty arrays when no matching records exist.

The response is a polling snapshot, not a durable event log. It returns
`500 attention_unavailable` if any required project, feature, run, environment,
or validation read fails, rather than silently presenting a partial inbox.

## Idempotency

Feature transitions, feature-artifact mutations, run starts, planning, implementation, merge, recovery,
run-control actions, run interventions, project deletion, project-repository repair, session
commands, goal acceptance, and setup-assistant mutations require an
`Idempotency-Key` header. Retrying the
same operation with the same key returns the existing durable result. Reusing a
key for a different operation returns `409 Conflict` with the
`idempotency_conflict` error code.

Project creation accepts an `Idempotency-Key` and clients should always send
one. It derives a stable project identity from that key, so a retry after an
interruption resumes creation of the same private repository. Reusing the key
with different project settings returns `409 idempotency_conflict`. The header
remains optional for compatibility with older clients.

Run IDs are stable opaque values derived from the start request's idempotency
key. Only a `ready` feature can admit a new run, but a retry remains valid
after that run has advanced the feature.

## Project settings

`POST /api/v1/projects` accepts an optional `recovery_policy`:

```json
{"name":"Example","recovery_policy":"approval_required"}
```

Supported values are `approval_required` and `automatic`. Omitting the field
uses `approval_required`. Project create and retrieval responses include the
effective policy.

Project creation also accepts an optional `merge_policy`. Supported values are
`require_user_approval` and `auto_after_gates`; omission uses
`require_user_approval`. Replace the default for future work orders with:

```http
PUT /api/v1/projects/prj_example/merge-policy
Content-Type: application/json

{"merge_policy":"auto_after_gates"}
```

Every new work order captures either its supplied override or this project
default, and its run snapshots that captured effective value. Changing the
project never changes an existing work order or whether its active or
recovering workflow will merge automatically. Project, feature, and run
responses expose their effective `merge_policy`.

Project creation also accepts an optional `autonomy_policy`. Supported values
are `review_each_phase` and `run_to_completion`; omission uses the safer
`review_each_phase` default. Replace the default for future work orders with:

```http
PUT /api/v1/projects/prj_example/autonomy-policy
Content-Type: application/json

{"autonomy_policy":"run_to_completion"}
```

Every new work order captures either its supplied override or this project
default, and its run snapshots that captured effective value. Changing the
project does not alter an existing work order or its active or historical run.
Project, feature, and run responses expose their effective `autonomy_policy`.

With `review_each_phase`, the run waits after goal acceptance, after the lead's
first planning proposal, after the reviewer's first planning response, and
after publication of the agreed plan. The user continues those phases with the
existing planning, reviewer, round, and implementation actions.

With `run_to_completion`, the coordinator calls those same durable actions
itself: after the user accepts the goal, it starts the lead's first planning
turn, starts the reviewer after the proposal, begins the alternating planning
loop after the first review response, and starts implementation after the
agreed plan is safely published. The existing implementation/review loop then
continues automatically. Goal clarification and the acceptance decision itself
always remain user-driven. Both modes always wait for a round limit, blocker,
recovery assessment, or required merge approval. Final merge behavior remains
governed only by `merge_policy`.

Planning and implementation review are each capped at ten complete two-agent
rounds. The cap is system-wide and not configurable: reaching it brings the
user in. Project and feature responses still return `dialogue_limits` with the
effective values, and older clients may still send `dialogue_limits` on
project or work-order creation; it is accepted and ignored. Runs keep the
limits they started with.

Projects also choose the provider for each independent role. Both fields are
required when `agent_providers` is supplied; omitting the object defaults both
roles to Codex:

```json
{
  "name": "Example",
  "agent_providers": {
    "lead": "codex",
    "reviewer": "claude"
  },
  "agent_models": {
    "lead": "gpt-5.6-sol",
    "reviewer": "claude-sonnet-5"
  }
}
```

Each value is either `codex` or `claude`, and any combination is valid.

Each role is played by an agent (ADR-016). `lead_agent` and `reviewer_agent`
name agents by ID, and the agent determines the provider, so `lead` and
`reviewer` may then be omitted; a provider sent with an agent must match it.
A provider sent without an agent names the agent migrated from that provider
profile (`codex` or `claude`). An unknown agent or a mismatched provider
returns `400 invalid_agent_providers`. Responses always carry all four fields:

```json
{"lead": "claude", "reviewer": "claude", "lead_agent": "claude-max", "reviewer_agent": "claude-api"}
```

One agent may play both roles: the lead and reviewer are separate sessions on
the agent's worker, under the Forgejo identities `<agent>-lead` and
`<agent>-reviewer`.

Deprecated (ADR-027): projects no longer choose agents or models. Project
creation and imports ignore `agent_providers` and `agent_models`; a new
project's response carries empty strings; and what the routes below store is
not used for any new work. They remain so older clients keep working.

Replace both stored choices with:

```http
PUT /api/v1/projects/prj_example/agent-providers
Content-Type: application/json

{"lead":"claude","reviewer":"codex"}
```

The response is the complete updated project. Missing or unknown values return
`400 invalid_agent_providers`; an unknown project returns
`404 project_not_found`. Every new work order captures either its supplied
complete override or both project choices, and its run copies those effective
feature choices when it starts. Later project edits therefore cannot move an
existing order or an active or recovering conversation to another provider,
profile, or billing mode. Project, feature, and run responses expose the
effective `agent_providers` object.

Provider selection is paired with an exact model ID for each role. Floating
aliases such as `latest`, `default`, `sonnet`, `opus`, and IDs ending in
`-latest` are rejected. Set both project defaults atomically with:

```http
PUT /api/v1/projects/prj_example/agent-settings
Content-Type: application/json

{
  "agent_providers": {"lead":"codex","reviewer":"claude"},
  "agent_models": {"lead":"gpt-5.6-sol","reviewer":"claude-sonnet-5"}
}
```

Both objects are complete replacements. Each model must be in the latest
successful catalog for that exact role worker. An unknown ID returns
`400 model_unavailable`; a role without a successful catalog returns
`503 model_catalog_unavailable`. Projects created before model selection may
return empty strings until these settings are saved. The older
`agent-providers` route remains compatible, but the combined route is the
normal UI preference action because it validates each provider/model pair.

### Available models

`GET /api/v1/models` returns the persisted last-successful catalog for each
provider and role. Models depend on the provider, not the account, so each
provider's catalog is answered by the first of its agents whose worker
responds (ADR-016); both roles share it. The coordinator refreshes the
catalogs on startup and every 30 minutes. A failed refresh preserves the last successful
`models` and `fetched_at` and adds `last_error`.

```json
{
  "catalogs": [{
    "provider": "codex",
    "role": "lead",
    "models": [{
      "id": "gpt-5.6-sol",
      "display_name": "GPT-5.6-Sol",
      "default_reasoning_effort": "low",
      "supported_reasoning_efforts": ["low","medium","high"]
    }],
    "fetched_at": "2026-09-14T12:00:00Z",
    "suggested_model": "gpt-5.6-sol"
  }]
}
```

`suggested_model` is the model a form starts from for that provider and role,
so every client picks the same default: with the model guide's tiers, the
first Strong model, else Frontier, else Light; without them, or when none is
rated so, the first the user need not approve (the assistant's `ask_before`),
as the provider lists its default first; the first model when every one needs
approval; empty for an empty catalog. The user may choose any listed model.

`POST /api/v1/models/refresh` performs the same read-only refresh immediately
and returns the complete catalog. It needs no body or idempotency key and starts
no provider turn. Codex workers use authenticated App Server `model/list`.
Claude Code has no supported headless list command, so each Claude worker
exposes its explicit comma-separated
`COMMITARIUM_CLAUDE_AVAILABLE_MODELS` configuration. The bundled exact catalog
is `claude-opus-5-5`, `claude-sonnet-5-5`, `claude-haiku-5-5`,
`claude-fable-5-1`, `claude-opus-5`, `claude-opus-4-8`, `claude-sonnet-5`, and
`claude-haiku-4-5-20251001`. Its entries include UI-friendly display names
such as `Claude Opus 4.8`; custom configured IDs use the ID as their display
name. No alias scraping, provider turn, or secret exposure is involved.

### Model guide

The official model guide ships with the coordinator (ADR-031): one entry per
exact model ID with a tier (`premium`, `frontier`, `strong`, `light`,
`avoid`) and a note. The user overrides tiers per model; nothing is inferred
from a model's name.

- `GET /api/v1/model-guide` answers `{"as_of", "models": [...]}` with every
  model the official guide lists, the user rated, or a connected agent
  offers. Each entry is `{"id", "tier", "note", "source", "official_tier",
  "official_changed"}`: `source` is `official`, `user`, or `unrated` (no
  tier); `official_changed` marks a user override whose official tier has
  changed since it was set.
- `PUT /api/v1/model-guide/overrides/{model}` with `{"tier"}` rates the model
  for the user and answers its entry; putting the tier it already has keeps
  it and clears `official_changed`. An invalid ID or tier returns
  `400 invalid_model_guide_request`.
- `DELETE /api/v1/model-guide/overrides/{model}` returns it to the official
  guide and answers its entry.

The assistant must ask the user before using a `premium` or unrated model.

## Projects and Forgejo repositories

`GET /api/v1/projects` returns all projects ordered by creation time and then
ID. It returns `[]` when none exist. This is the discovery endpoint an eventual
project switcher will use.

Ordinary project creation prepares a private Forgejo repository before it
returns. The repository starts with a deterministic empty root commit on
`main`, which makes it immediately cloneable without choosing a language or
adding a generated file to the user's source tree. A successful response has
`repository_status: "ready"` and a `forgejo_repository` object. If Forgejo is
temporarily unavailable, project creation returns
`503 repository_provisioning_unavailable`; the durable project remains visible
with `repository_status: "needs_setup"` and no repository object.

Retry creation with the same `Idempotency-Key`, or repair a visible unbound
project explicitly:

```http
POST /api/v1/projects/prj_example/forgejo-repository
Idempotency-Key: repair-prj-example-1
```

The repair body must be empty. It creates or verifies the same private
repository and empty default branch, protects that branch for the reviewed PR
workflow, atomically binds it, and returns the full project with
`repository_status: "ready"`. Calling it again after success is a no-op. It
never starts an agent or creates a work order. An unknown project
returns `404 project_not_found`; transient Forgejo, credential, Git, or storage
failure returns `503 repository_provisioning_unavailable` and leaves the
project in `needs_setup` for another retry.

### Importing an existing local repository

The trusted desktop host can open an existing local Git repository without
exposing its filesystem path to the coordinator or agent containers. It must
first require a clean working tree, determine the default branch, and create a
Git bundle containing the committed branches and tags. It then uploads that
bundle with portable project settings:

```http
PUT /api/v1/project-imports/open-commitarium-20260910
Content-Type: multipart/form-data; boundary=...

metadata = {
  "name": "Commitarium",
  "default_branch": "main",
  "recovery_policy": "approval_required",
  "merge_policy": "require_user_approval",
  "autonomy_policy": "review_each_phase",
  "dialogue_limits": {
    "planning_rounds": 6,
    "implementation_review_rounds": 6
  },
  "agent_providers": {
    "lead": "codex",
    "reviewer": "claude"
  },
  "agent_models": {
    "lead": "gpt-5.6-sol",
    "reviewer": "claude-sonnet-5"
  }
}
bundle = <Git bundle file>
```

The request must contain exactly one text field named `metadata` and one file
field named `bundle`. `recovery_policy`, `dialogue_limits`, `agent_providers`,
`agent_models`, `merge_policy`, and `autonomy_policy` have the same defaults
and validation as ordinary project creation. `default_branch` is
required and must exist in the bundle. The entire multipart request is limited
to 512 MiB.

On the first successful request, the coordinator creates a private repository
owned by its Forgejo service account, imports only the bundle's committed branch
and tag references, sets and protects the requested default branch, and inserts
an already-bound project. It returns `201 Created`, a project `Location`, and
the same complete project representation used by the project detail/list
routes. The source directory is not stored in SQLite, sent to Forgejo, or made
visible to an agent. The desktop application should retain that path in trusted
local app state for later local synchronization.

`importID` identifies one import operation. The desktop must reuse the same ID,
metadata, and exact bundle bytes when retrying an interrupted request. A
completed exact retry verifies the marked private Forgejo repository and returns
`200 OK` without pushing the bundle again, so later agent commits cannot be
overwritten. If a crash occurred after creating or populating Forgejo but before
the project was inserted, the retry safely finishes that same import. Reusing an
ID with changed metadata or bundle bytes, or colliding with a differently owned
repository, returns `409 project_import_conflict`.

Malformed metadata, an unsafe ID or branch, and a bundle without the requested
default branch return `400`. Forgejo or credential unavailability returns `503`.
Because a Git bundle contains committed objects rather than working-tree state,
the coordinator cannot detect uncommitted local files; the trusted desktop host
must perform that check before it creates the bundle.

Repository creation uses the configured `COMMITARIUM_FORGEJO_OWNER` account
(default `commitarium_admin`) and the coordinator's existing file-backed token.
The configured owner must be the token user. Forgejo requires that token to have
`write:user` for creation of a repository owned by the signed-in user, in
addition to Commitarium's existing `write:repository` and `read:issue` scopes.
The explicit owner setting avoids a separate user-profile lookup.

A project may be permanently associated with one existing internal Forgejo
repository:

```http
PUT /api/v1/projects/prj_example/forgejo-repository
Content-Type: application/json

{"owner":"commitarium","name":"example"}
```

Before saving anything, the coordinator uses its private file-backed Forgejo
credential to confirm that the repository exists, is not archived or empty,
and has a default branch. It stores Forgejo's canonical identity and default
branch, but never stores or returns the credential or clone URL. A bound project
includes:

```json
{
  "id": "prj_example",
  "name": "Example",
  "recovery_policy": "approval_required",
  "merge_policy": "require_user_approval",
  "autonomy_policy": "review_each_phase",
  "dialogue_limits": {
    "planning_rounds": 6,
    "implementation_review_rounds": 6
  },
  "agent_providers": {
    "lead": "codex",
    "reviewer": "claude"
  },
  "agent_models": {
    "lead": "gpt-5.6-sol",
    "reviewer": "claude-sonnet-5"
  },
  "forgejo_repository": {
    "owner": "commitarium",
    "name": "example",
    "default_branch": "main",
    "bound_at": "2026-09-09T18:00:00Z"
  },
  "repository_status": "ready",
  "created_at": "2026-09-09T17:00:00Z"
}
```

Repeating the request for the same owner and repository, including different
letter casing, returns the original binding without another Forgejo call.
Attempting to bind a different repository returns `409 Conflict`. A missing
repository returns `404`; an empty or archived repository returns `409`; and an
unavailable Forgejo service or credential returns `503`. This manual binding
operation does not create repositories, branches, workspaces, or pull requests.
Use the project-import operation when starting from an existing local Git
repository.

### Repository overview

`GET /api/v1/projects/{projectID}/repository-overview` reads the project's
bound internal Forgejo repository at request time. This is the authoritative
version that agents work on; the endpoint never reads or modifies the original
host directory retained by the desktop application.

```json
{
  "url": "http://localhost:3001/commitarium_admin/example",
  "default_branch": "main",
  "head": {
    "commit_id": "0123456789abcdef0123456789abcdef01234567",
    "message": "Document the project",
    "author": "Codex",
    "committed_at": "2026-09-13T12:30:00Z"
  },
  "readme_markdown": "# Example\n\nProject documentation.\n",
  "tree": [
    {"path": "README.md", "type": "file"},
    {"path": "src", "type": "dir"}
  ]
}
```

`url` is the browser-facing Forgejo URL for the repository at its default
branch. It is omitted when the coordinator has no resolvable external Forgejo
base URL.

`tree` is a path-sorted, top-level-only view. Git trees become `dir`; blobs,
symlinks, and submodule entries are represented as `file`. This is deliberately
not a recursive file-browser API. `readme_markdown` is omitted when no root
README exists. The deterministic preference order is `README.md`,
`README.markdown`, `README`, `README.txt`, then `README.rst`, matched without
regard to letter casing.

README content is capped at 131072 bytes. When Forgejo reports or returns a
larger README, the whole request fails with `413 Request Entity Too Large`; the
content is omitted and the response reports the usable cap:

```json
{
  "error": {
    "code": "content_too_large",
    "message": "repository README exceeds the size limit",
    "max_bytes": 131072
  }
}
```

An unknown project returns `404 project_not_found`. A project without a bound
repository, an unavailable repository/default branch, incomplete Forgejo tree
data, or an unreadable response returns `503 repository_unavailable`. The
endpoint performs no language or framework detection and exposes no file
contents other than the capped root README.

## Project toolchains

Commitarium stores project runtime choices outside the Git repository. A
generated configuration lives only in the shared internal toolchain volume, so
it is never committed and does not need a `.gitignore` entry. Workers explicitly
ignore repository mise configuration and activate only this generated file in
safe mode.

`GET /api/v1/toolchain-presets` returns curated picker choices with explicit
versions. The current presets are Python, Node.js LTS, Java 21 or Java 25 with
Gradle or Maven, Go, and Rust. Java 21 is listed first and used by deterministic
Java detection as the mature compatibility baseline; Java 25 remains available
as the newer LTS. All exact versions are part of the response rather than
floating aliases.

`GET /api/v1/projects/{projectID}/toolchain` returns either:

```json
{
  "project_id": "prj_example",
  "status": "needs_setup",
  "tools": {},
  "services": [],
  "services_runnable": false
}
```

or the effective configured values:

```json
{
  "project_id": "prj_example",
  "status": "configured",
  "source": "picker",
  "tools": {"python": "3.14.7"},
  "services": ["postgresql"],
  "services_runnable": false,
  "provisioning_status": "pending",
  "provisioning_message": "Runtime installation has not started.",
  "updated_at": "2026-09-15T12:00:00Z"
}
```

`services` is planning metadata only in this version. Commitarium does not
start databases or other sidecars, and `services_runnable` is therefore always
false. A UI must not imply that selecting PostgreSQL provisions a server.

A configured manifest may also include `run`, which names what a preview
opens in the browser (ADR-013, ADR-014):

```json
"run": {"open": {"service": "web", "port": 5173}}
```

The preview itself runs the compose file at the repository root, with
`compose.override.yaml` on top when there is one; a deployment runs the
compose file alone, the production build (PRODUCTION_BUILDS_PLAN.md). `run`
only says which compose service and container port a preview opens; a
deployment whose file does not publish it opens what that file declares. `service` matches
`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$` and `port` is an integer from 1 to 65535.
`run` is optional and omitted when absent; a project without it can't be
previewed. Invalid `run` input returns `400 invalid_toolchain`. A `runtime`
update from a worker adding a tool keeps the existing `run`.

The picker saves an exact replacement with:

```http
PUT /api/v1/projects/prj_example/toolchain
Content-Type: application/json

{
  "source": "picker",
  "tools": {"python": "3.14.7"},
  "services": ["postgresql"],
  "run": {"open": {"service": "web", "port": 8000}}
}
```

`run` follows the same replacement semantics as the other fields: omitting it
removes it.

Supported tool names are `bun`, `deno`, `go`, `gradle`, `java`, `maven`, `node`,
`php`, `pnpm`, `python`, `ruby`, `rust`, and `uv`. Every version must be explicit; `latest`
and `system` are rejected. `source` must be `picker`, `detected`, `assistant`,
or `runtime`. Invalid input returns `400 invalid_toolchain`; an unknown project
returns `404 project_not_found`. `PUT` is an idempotent replacement.

Every configured manifest exposes durable provisioning state. Saving a new
toolchain sets `provisioning_status` to `pending`; the worker changes it to
`installing` before downloading runtimes and then to `ready` or `failed`.
`provisioning_message` is a bounded, non-secret explanation suitable for the
UI. Poll the project toolchain endpoint while installation is active. This
state is internal runtime data and survives coordinator restarts.

For an import, `POST /api/v1/projects/{projectID}/toolchain/detect` accepts an
empty body and returns a quick, non-mutating suggestion:

```json
{
  "tools": {"node": "24.21.0"},
  "services": [],
  "evidence": ["package.json"],
  "confidence": "high"
}
```

Detection reads only the top-level repository tree and small recognized files.
A repository `mise.toml` or `.tool-versions` is parsed only as inert input for
allowlisted `[tools]` entries with explicit versions. Its environment, tasks,
hooks, and other sections are never activated. Detection does not save or
install anything; the user reviews the suggestion and submits it through the
`PUT` endpoint with `source: "detected"`.

For a new project whose user wants help choosing, start a dedicated bounded
provider conversation:

```http
POST /api/v1/projects/prj_example/toolchain/assistant-sessions
Idempotency-Key: setup-stack-1
Content-Type: application/json

{
  "provider": "claude",
  "model": "claude-opus-4-8",
  "purpose": "design_stack",
  "message": "I want a small personal web app and prefer simple deployment."
}
```

`agent` names the agent that runs the conversation (`provider` names its
migrated agent when `agent` is omitted); `model` must be an exact ID currently
offered by that agent's provider catalog. The session reports `agent`. `purpose` is `design_stack` or
`verify_repository`; omitting it preserves the existing `design_stack`
behavior. The response is `202 Accepted`, has a session `Location`, and
initially reports `status: "running"`. Poll that location. Every response
includes `purpose`, the selected provider/model, and the durable ordered
`messages` transcript. A bounded turn eventually reports one of:

- `waiting_for_user` with `message`: show the question, then send one
  `{"message":"..."}` object to the session's `/messages` route with a new
  `Idempotency-Key`.
- `proposal_ready` with `message` and `proposal`: show the exact tools,
  metadata-only services, and the proposed `run` open target (when present)
  for review. Applying the proposal saves `run` with the toolchain.
- `failed`: show the message and allow the user to return to the picker.

The assistant reuses the same provider conversation for each reply. Its worker
gets a private empty setup directory and is explicitly forbidden to modify the
repository, run commands, install tools, or implement the project. Its durable
coordinator record and deterministic worker attempts make exact retries safe
across restarts. The setup assignment uses the consultant role, so it receives
no Forgejo token or Git publishing identity.

For an imported repository, first call the fast detector and show its result.
If the user asks an agent to verify it, start a session with
`purpose: "verify_repository"`. `message` is optional for this purpose; when
it is empty the coordinator uses its fixed verification instruction. The
coordinator reads the exact committed
default-branch head and builds a bounded evidence packet containing recognized
runtime manifests, lockfiles, build configuration, the root README, and source
language file counts. It searches recursively, ignores dependency/build
directories, reads at most 32 allowlisted text files, caps each file at 64 KiB,
and caps all file contents at 128 KiB. It never reads `.env` files or sends a
writable checkout, Git metadata, Forgejo credentials, or arbitrary repository
files to the worker. Repository contents are marked as untrusted data and are
never executed.

A verification response includes `verified_commit_id`. Its proposal's
`evidence` lists the committed files supplied to the model and its `confidence`
is `agent_verified`; the assistant's `message` is the plain-language
explanation and may call out uncertainty or ask a necessary question. Applying
a verified proposal rechecks the default-branch head. If it changed, the apply
returns `409 toolchain_assistant_stale` and the client must start a new
verification session. Unavailable, incomplete, or oversized repository
evidence returns `503 toolchain_verification_unavailable`. Exact retries retain
the original pinned evidence across coordinator restarts.

After the user approves a `proposal_ready` response, apply it:

```http
POST /api/v1/projects/prj_example/toolchain/assistant-sessions/tcs_example/apply
Idempotency-Key: apply-stack-1
```

The body must be empty. This validates the proposal again, writes the internal
generated mise configuration with `source: "assistant"`, returns the effective
project toolchain, and changes the assistant session to `applied`. It never
writes a repository file. Applying again is a no-op.

At provider-attempt admission, a worker installs any missing exact runtimes
with pinned mise into the shared, version-keyed cache before launching the
provider. Mise shims are first on the provider PATH, so an implementation agent
can add a supported runtime during its turn with
`commitarium-toolchain require <tool>@<exact-version>` and use it immediately.
The command may take up to 30 minutes and must be allowed outbound access to the
runtime's release host. Installation is serialized against coordinator updates.
If it fails, the worker records a retryable terminal
`toolchain_unavailable` result, sets provisioning to `failed`, and does not
start the provider turn.

Work-order creation requires `status: "configured"`. Until the user saves a
picker choice or a reviewed detection/assistant result,
`POST /api/v1/projects/{projectID}/features` returns
`409 project_toolchain_required`; no clarification run is started.

## Approved system packages and isolated validation

An implementation lead that cannot continue without a Debian system package
returns the structured `environment_required` action. The worker validates the
package-name shape; the coordinator validates it again and creates one durable
request tied to the project, feature, run, session, and attempt. Ordinary
`blocked` results remain ordinary blockers.

- `GET /api/v1/projects/{projectID}/environment-requests` returns
  `{ "requests": [...] }` newest first.
- `GET /api/v1/environment-requests/{requestID}` returns one request.
- `POST .../{requestID}/approve` requires an empty body. It approves a
  `requested` request, or a `failed` one again.
- `POST .../{requestID}/reject` accepts `{ "reason": "..." }`.
- The host calls `/provision` with `{ "host_run": "..." }` for each approved
  request. Only the call that moves the request from `approved` to
  `provisioning` succeeds (a `failed` one runs again only once approved again); it receives the request plus the complete
  installation-wide `approved_packages` union and builds the fixed managed
  images. Every other call answers `409`. A request still `provisioning` for
  another host run fails with "The server restarted while installing these
  packages. Approve again to try again." (on the user's computer: "The
  Commitarium app was closed while ..."); one asked for again by the run that
  holds it, whose provisioning ended without a report, fails with "Installing
  these packages stopped before it finished. Approve again to try again." The
  renderer never sends that package list.
- The host reports `{ "resolved_packages": {"libvips-dev":"..."} }`
  to `/complete`, or `{ "reason": "..." }` to `/fail`, each tried for about
  ten minutes until the coordinator takes it.
- `GET /api/v1/environment/approved-packages` returns
  `{ "approved_packages": [...] }`, the same union, without changing any
  request. Trusted Tauri uses it to rebuild the managed images when their base
  worker images change. The union holds the packages of `approved`,
  `provisioning` and `ready` requests. A `failed` request is left out until
  it is approved again, so a package that cannot be installed does not fail
  every later build.
- The assistant answers a request for work that is hers to finish with her
  `approve_packages` and `decline_packages` actions (see the assistant's
  actions), which run these same approve and reject paths. A run recovered
  past a request nobody answered (by the assistant, or by the user's own
  Continue, back to Ready or Close) has it rejected with "The work went on
  without these packages.", so it does not stay open out of sight.

Statuses are `requested`, `approved`, `provisioning`, `ready`, `rejected`, and
`failed`. Completion records exact versions and resumes the same lead provider
conversation with a fixed coordinator message. Rejection also resumes it with
a fixed message so the agent can choose an alternative or explain the blocker.
An approved request may still be rejected before provisioning, and a failed
request may be rejected to remove its packages from future approved unions.
Retries reuse the durable request and continuation-command identities. When
image creation was recorded but resuming the conversation had an uncertain
response, the host replays `/complete`, which retries only the fixed
continuation.

Project validation is optional. When configured, it is an ordered, non-empty
list of shell commands:

```http
PUT /api/v1/projects/prj_example/validation
Content-Type: application/json

{"commands":["go test ./...","go vet ./..."]}
```

`GET` on the same route returns the stored configuration and returns
`404 validation_not_found` when the project has never configured validation.
That absence is not a merge blocker: after both agents approve the exact
revision, manual merge may proceed and `auto_after_gates` may merge
automatically without creating a validation job. The desktop warns that these
projects rely on agent approval alone.

An empty-body `DELETE /api/v1/projects/{projectID}/validation` disables the
project gate by removing its current command configuration. Historical jobs
remain immutable audit records but no longer gate new or waiting merges.

When a configuration exists and both agents approve an exact commit, the
coordinator creates a deterministic validation job and leaves the run at its
merge gate. Jobs are read through
`GET /api/v1/runs/{runID}/validation-jobs` or
`GET /api/v1/validation-jobs/{jobID}`.

If a run reached the merge gate before commands were configured, or the
commands changed there, an empty-body `POST` to
`/api/v1/runs/{runID}/validation-jobs` creates or idempotently returns the job
for the exact approved commit and current ordered command list. A passing job
for an older command list does not open the gate.

Trusted Tauri claims a pending job with an empty-body `POST` to
`/api/v1/validation-jobs/{jobID}/claim`. The returned job is the authoritative
specification: project, managed workspace, exact commit, and ordered commands.
An already-terminal response means an earlier `/complete` response was
uncertain; Tauri replays the stored result to `/complete` without running the
repository commands again.
After disposable execution it posts:

```json
{
  "results": [
    {"command":"go test ./...","exit_code":0,"output":"ok ...","duration_ms":842}
  ],
  "error": ""
}
```

to `/api/v1/validation-jobs/{jobID}/complete`. Output is bounded. The
coordinator records `passed` only when every snapshotted command returned zero,
adds a durable workflow event, and publishes an idempotent marker-owned summary
to the internal pull request. That summary is observability, not a second gate:
if Forgejo cannot accept it, completion still returns the durable validation
result with an HTTP `Warning` header and records the warning in session
activity. Failed setup or an incomplete command result becomes `failed`. For a
configured project, automatic merge is attempted only after a passing result;
the manual merge route returns `409 validation_not_passed` until a passing job
exists for the exact still-approved commit, creating the job when there is none
and saying, in plain words, whether it runs or failed.

An empty-body `POST` to `/api/v1/validation-jobs/{jobID}/retry` creates a new
pending, auditable job from a terminal job and the project's current command
list. It never overwrites the earlier result. The native runner then receives
the new job ID.

The native execution details and renderer responsibilities are documented in
`docs/desktop-ipc.md`; ADR-010 records why Docker execution remains outside the
coordinator container.

## Browsing features and run history

Create a work order with a title and optional description. Each setting
category is also optional:

```http
POST /api/v1/projects/prj_example/features
Content-Type: application/json

{
  "title": "Add a project switcher",
  "description": "Let the user move between project histories.",
  "agent_providers": {"lead": "claude", "reviewer": "codex"},
  "agent_models": {"lead": "claude-sonnet-5", "reviewer": "gpt-5.6-sol"},
  "autonomy_policy": "run_to_completion",
  "merge_policy": "require_user_approval",
  "dialogue_limits": {
    "planning_rounds": 4,
    "implementation_review_rounds": 0
  }
}
```

Any omitted policy falls back to the project's current value. Agents and
models do not (ADR-027): omitted, the work order has none until Start names
them, and `agent_models` without `agent_providers` returns
`400 agents_not_chosen`. When present,
`agent_providers`, `agent_models`, and `dialogue_limits` must each be complete objects and use
the same validation as project settings. Limits are non-negative and zero
means unlimited. Invalid categories return `400` with
`invalid_agent_providers`, `invalid_agent_models`, `model_unavailable`,
`invalid_autonomy_policy`, `invalid_merge_policy`, or `invalid_dialogue_limits`
as appropriate. Providers and models may be overridden independently;
validation applies after resolving the complete effective pair.

The coordinator stores the resulting effective values on the feature at
creation. This is the immutable work-order configuration: project-setting
changes made later do not affect it. A title/description-only request behaves
as before and captures the project's policy defaults, with no agents. The run admitted for the feature
then snapshots these effective feature values, so automatic goal clarification
cannot race a later settings update.

`GET /api/v1/projects/{projectID}/features` returns every feature in the
project, ordered by `updated_at` newest first. Creation time and then feature ID
provide deterministic ordering when update times are equal. Each item uses the
same representation as the single-feature endpoint:

```json
[
  {
    "id": "fea_example",
    "project_id": "prj_example",
    "title": "Add a project switcher",
    "description": "Let the user move between project histories.",
    "state": "implementing",
    "accepted_goal": "Add a project switcher with durable selection.",
    "goal_accepted_at": "2026-09-10T12:30:00Z",
    "dialogue_limits": {
      "planning_rounds": 4,
      "implementation_review_rounds": 0
    },
    "agent_providers": {"lead": "claude", "reviewer": "codex"},
    "agent_models": {"lead": "claude-sonnet-5", "reviewer": "gpt-5.6-sol"},
    "merge_policy": "require_user_approval",
    "autonomy_policy": "run_to_completion",
    "created_at": "2026-09-10T12:00:00Z",
    "updated_at": "2026-09-10T13:00:00Z"
  }
]
```

The UI can group this list using the existing feature lifecycle states. An
unknown project returns `404 project_not_found`; an existing project with no
features returns `[]`.

After a user opens a feature,
`GET /api/v1/projects/{projectID}/features/{featureID}/runs` returns its runs
ordered by `started_at` newest first. Every item has the same shape as
`GET /api/v1/runs/{runID}`, including its ordered `sessions` array. Session IDs
therefore lead directly to the existing detail, history, stream, and control
routes. An unknown feature, including a feature belonging to a different
project, returns `404 feature_not_found`; a feature that has not started returns
`[]`.

`GET /api/v1/projects/{projectID}/features/{featureID}/usage` totals the
provider-reported token usage of every finished agent turn across all of the
feature's runs, by role, by workflow phase and role, and overall:

```json
{
  "roles": [
    {"role": "lead", "input_tokens": 1200, "cached_input_tokens": 48000, "cache_write_tokens": 3000, "output_tokens": 900},
    {"role": "reviewer", "input_tokens": 400, "cached_input_tokens": 12000, "cache_write_tokens": 1000, "output_tokens": 300}
  ],
  "phases": [
    {"phase": "plan", "role": "lead", "input_tokens": 300, "cached_input_tokens": 9000, "cache_write_tokens": 0, "output_tokens": 200},
    {"phase": "plan", "role": "reviewer", "input_tokens": 100, "cached_input_tokens": 4000, "cache_write_tokens": 500, "output_tokens": 150}
  ],
  "total": {"input_tokens": 1600, "cached_input_tokens": 60000, "cache_write_tokens": 4000, "output_tokens": 1200}
}
```

`phases` is ordered by workflow phase, then role. Phases are `clarify`,
`plan`, `plan_approval`, `implement`, `review`, `correction`, `readiness`,
`intervention` (answers to user messages), and `other`.

Each phase also lists `models`: `[{"model", "effort", ...tokens, "cost_usd"}]`,
the models and reasoning efforts that spent it (an empty `effort` is the
model's default; ADR-031). `models` at the top level totals the same by role,
model, and effort. Turns recorded without a model are left out of both.

`cost` says what the usage cost: `{"api_cost_usd", "api_unpriced",
"subscription", "unknown", "prices_as_of"}`. Workers report how each turn's
account pays (Claude Code's `apiKeySource`, Codex's `account/read`). Turns on
an API key are priced in dollars: by the provider's own cost when it reports
one (Claude Code's `total_cost_usd`), otherwise by the model guide's price
(`prices_as_of`). API-key turns on a model without a price, subscription
turns, and turns whose account did not say how it pays are totalled in tokens
(`api_unpriced`, `subscription`, `unknown`). `cost_usd` on a model entry is
its priced share, absent when nothing in it was priced.

`GET /api/v1/projects/{projectID}/usage` totals the same across a project:
`{"total", "cost", "models": [{"model", ...tokens, "cost_usd"}],
"work_orders": [{"id", "title", ...tokens, "cost_usd"}], "assistant": {...tokens,
"cost_usd"}}`. It covers every work order's runs and clarification, and the
assistant's own conversation turns in the project (`assistant`, recorded per
turn from this release on). `models` and `work_orders` are ordered by cost,
then by input tokens read. An unknown project returns `404 project_not_found`.

`input_tokens` excludes cached reads and cache writes. Roles appear only once a
turn with reported usage has finished, so a new feature returns an empty
`roles` array and zero totals. Usage is recorded when the coordinator observes
a turn's terminal result; refetch it when a run update arrives. An unknown
feature returns `404 feature_not_found`.

These discovery endpoints intentionally have no pagination, search, or
server-side state filtering in the MVP. Clients can group and filter the
complete project list locally.

## Agents

An agent is one provider account, a subscription or an API key (ADR-016). It
can be lead or reviewer on any number of work orders at once. Credentials are
connected through the desktop, never sent to the coordinator.

```http
POST /api/v1/agents
Content-Type: application/json

{"name": "Claude Max", "provider": "claude"}
```

```json
{
  "id": "claude-max",
  "name": "Claude Max",
  "provider": "claude",
  "created_at": "2026-10-10T12:00:00Z",
  "updated_at": "2026-10-10T12:00:00Z"
}
```

The ID is derived from the name and numbered when taken (`claude-max-2`); it
names the agent's worker, volumes, and Forgejo identities, so it never
changes. `PATCH /api/v1/agents/{id}` with `{"name": "…"}` renames the agent.
`DELETE` returns `204`, or `409 agent_in_use` while a project's stored
choice or an unfinished run uses the agent. A new install starts with no
agents (ADR-027); an install that had projects when agents arrived kept its
two subscriptions as the agents `codex` and `claude`. `provider` is `codex` or
`claude`; anything else returns `400 invalid_agent`.

`GET /api/v1/agents` adds `"needs_sign_in": {"since", "waiting"}` to an agent
whose provider login failed past the automatic retries: the user has to sign
it in again, and `waiting` work orders wait on it. It goes once a sign-in
finishes in the desktop or any turn on the agent works
([LOGIN_RECOVERY_PLAN.md](plans/LOGIN_RECOVERY_PLAN.md), ADR-034).

### Suggested agents and models

`GET /api/v1/work-choice/suggestion` suggests the agents and models for new
work (ADR-027, amended). A form such as Start begins with it; the user, or
the assistant in its actions, may choose otherwise, and Start checks only
that the choice can run.

```json
{
  "agent_providers": {"lead": "claude", "reviewer": "codex", "lead_agent": "claude-max", "reviewer_agent": "codex"},
  "agent_models": {"lead": "claude-sonnet-5-5", "reviewer": "gpt-6-luna"},
  "reason": "Claude Max has the most usage left (80%); Codex reviews, from another provider."
}
```

- Agents that are signed out, at their usage limit (a run waits on it, or a
  limit it reported has not reset), or gone are left out. A limit whose reset
  time has passed counts as fresh.
- Agents whose workers do not answer for usage are used only when none
  answers; a worker that does not answer never blocks.
- The lead is the agent with the most left in its tightest usage limit; an
  agent with no report counts as fresh. Ties keep the agents' order.
- The reviewer is the freshest agent of another provider, else another agent,
  else the lead itself; agents whose reviewer models are known come first.
- `reason` gives the lead's percentage left only when it reported one.
- Each model is the catalog's `suggested_model` for that agent's provider and
  role (see [Available models](#available-models)); empty while the catalog
  is not known.
- `409 no_agent_available`, with a plain message, when no agent can take
  work.

## Work-order clarification

A draft work order is clarified with the project assistant (ADR-015) before
any agent starts. The assistant can read the feature's checkout but not change
it, asks the questions whose answers change the work, and proposes a
`handoff_brief` artifact.

`POST …/features/{featureID}/assistant` starts the conversation, or returns
the existing one (`201` when created, otherwise `200`). The body is optional:
`{"agent":"claude-max","model":"…"}` (`provider` names its migrated agent
when `agent` is omitted). Without either, the work order's lead agent and
model are used. The response is the session:

```json
{
  "id": "ast_…",
  "feature_id": "fea_…",
  "agent": "claude-max",
  "model": "",
  "status": "waiting_for_user",
  "message": "Should overdue to-dos be highlighted?",
  "messages": [
    {"role": "user", "text": "Add due dates…", "occurred_at": "…"},
    {"role": "assistant", "text": "Should overdue to-dos be highlighted?", "occurred_at": "…"}
  ],
  "created_at": "…",
  "updated_at": "…"
}
```

`status` is `running` while the assistant is thinking, `waiting_for_user`
after a question, `proposal_ready` once a brief has been written, and `failed`
when a turn could not complete (reply to try again). Poll `GET …/assistant`
while it is `running`. `POST …/assistant/messages` with `{"message":"…"}` and
an `Idempotency-Key` sends a reply (`202` when a new turn started, `200` for a
repeated delivery); it is allowed whenever the assistant is not `running` and
the order is still a draft. When the user asks for changes after a proposal,
the assistant proposes the complete revised brief.

`POST …/accept` (with an `Idempotency-Key`) moves the order from `draft` to
`ready`. It requires a `handoff_brief` and an assistant that is not running,
otherwise `409 assistant_not_ready`. `POST …/reopen` moves a `ready` order back
to `draft`. Both return the work order and repeat safely. Errors:
`404 assistant_not_found` before the conversation exists,
`409 feature_not_draft` when the order has already moved on,
`409 forgejo_repository_not_bound` for a project without a repository.

The assistant's turns count toward the work order's token usage under the role
`assistant` and the phase `clarify`.

## Feature artifacts and live checklists

Conversational messages are not workflow documents. The coordinator stores
feature-scoped, revisioned JSON artifacts separately from session history:

- `handoff_brief` is the clarified work order the agents start from (see
  Work-order clarification).
- `goal_draft` is the proposed goal from the lead's former clarification. It is
  still readable on older work orders and no longer written.
- `implementation_plan` is the agreed plan version and its ordered,
  commit-sized implementation steps.

Read the latest revision with:

```http
GET /api/v1/projects/prj_example/features/fea_example/artifacts/handoff_brief
```

```json
{
  "feature_id": "fea_example",
  "kind": "handoff_brief",
  "revision": 3,
  "document": {
    "goal": "Export the visible report columns as CSV for administrators.",
    "areas": ["report export: add a CSV writer next to the table view"],
    "considerations": ["Large reports must stream rather than load in memory."],
    "open_questions": [],
    "base_commit_id": "0123456789abcdef0123456789abcdef01234567"
  },
  "updated_by": {"kind": "agent", "id": "ast_opaque"},
  "updated_at": "2026-10-10T12:00:00Z"
}
```

`kind` is `handoff_brief`, `goal_draft`, or `implementation_plan`. An unknown
feature returns
`404 feature_not_found`; a recognized artifact that has not been created yet
returns `404 artifact_not_found`.

The user may edit the handoff brief while the work order is a draft or ready:

```http
PUT /api/v1/projects/prj_example/features/fea_example/artifacts/handoff_brief
Idempotency-Key: edit-brief-3
Content-Type: application/json

{
  "expected_revision": 3,
  "document": {
    "goal": "Export the visible report columns as CSV for administrators and auditors.",
    "areas": ["report export: add a CSV writer next to the table view"],
    "considerations": [],
    "open_questions": [],
    "base_commit_id": "0123456789abcdef0123456789abcdef01234567"
  }
}
```

The response is the new artifact revision. A stale `expected_revision` returns
`409 artifact_revision_conflict`; reload before applying another edit. Invalid
or oversized content returns `400 invalid_feature_artifact`. At Start the brief
becomes the immutable accepted goal, which is the input to planning.

An implementation plan has this document shape:

```json
{
  "plan_version": 1,
  "title": "Add CSV report export",
  "subtitle": "Deliver the export in three independently verifiable commits.",
  "steps": [
    {
      "id": "export-contract",
      "position": 1,
      "title": "Define the export contract",
      "subtitle": "Add the request and response types.",
      "details_markdown": "Define the endpoint contract and CSV column ordering.",
      "verification": ["go test ./internal/report/..."],
      "commit_subject": "Add CSV export contract",
      "status": "completed",
      "commit_id": "0123456789abcdef0123456789abcdef01234567",
      "completed_at": "2026-09-20T12:10:00Z"
    }
  ]
}
```

Step status is `pending`, `in_progress`, or `completed`. Completed steps form
an ordered prefix and only one step may be in progress. The worker-provided
`commitarium-artifact` helper records `start` and `complete` transitions through
the step route using the plan version and an idempotency key. The coordinator
does not pause for review between steps. It refuses initial implementation
publication until every step is complete and the final step's `commit_id`
equals the published HEAD.

Every accepted mutation atomically appends `feature.artifact_updated` to the
existing feature workflow stream. REST history and SSE serialize it as:

```json
{
  "id": "evt_opaque",
  "type": "feature.artifact_updated",
  "actor": {"kind": "agent", "id": "implementation-lead"},
  "occurred_at": "2026-09-20T12:10:00Z",
  "sequence": 19,
  "payload_version": 1,
  "artifact_kind": "implementation_plan",
  "artifact_revision": 7
}
```

The desktop loads the current artifact once, keeps the feature event SSE open,
and fetches the announced revision when this event arrives. It does not poll.
`Last-Event-ID` supplies the existing gap-free reconnect behavior. Artifacts
live only in coordinator SQLite; they never enter a managed checkout, Git
commit, Forgejo branch, or user-local handoff.

## Deleting a project

Project deletion is irreversible. Send an empty request with a stable
idempotency key:

```http
DELETE /api/v1/projects/prj_example
Idempotency-Key: delete-prj-example-1
Content-Length: 0
```

A successful response is `200 OK`:

```json
{"project_id":"prj_example","deleted":true}
```

The coordinator first writes a durable deletion claim that fences new work
orders, runs, toolchain mutations, and setup-assistant turns. It removes the
project's setup-assistant sessions and their isolated workspaces, then invokes
the normal per-work-order teardown for every feature, so draft PRs, feature
branches, managed checkouts, runs, sessions, events, commands, and recovery
records use the same safety checks as individual work-order deletion. It also
removes only `projects/{projectID}` from the toolchain volume. Shared mise data,
cache, and state directories and provider profiles are never touched. The exact
project-owned private Forgejo repository is deleted last; only after Forgejo
confirms deletion (or that an earlier attempt already deleted it) does the
coordinator transactionally remove the project row and complete its tombstone.

Legacy databases may contain more than one project bound to the same Forgejo
repository. In that case the repository is not exclusively owned by the
deleted project and is preserved while another project references it. The
coordinator still deletes the selected project's uniquely identified feature
branches and draft PRs, and refuses deletion if any branch or PR identity is
shared. Deleting the final project referencing that repository removes it.

An imported project's host filesystem path is intentionally unknown to the
coordinator. The desktop `delete_project` command wraps this endpoint and,
after coordinator success, atomically removes that project's entry from the
trusted native `project-sources.json` file. Retrying the same command repairs a
crash between coordinator deletion and native metadata cleanup.

If a run or setup-assistant provider turn may still be active, the default
request returns `409 project_has_active_run` before deleting artifacts. The
user may explicitly choose forced deletion:

```http
DELETE /api/v1/projects/prj_example?force=true
Idempotency-Key: force-delete-prj-example-1
```

Forced deletion terminates each exact durable provider attempt and marks its
run stopped before work-order teardown. Failure to confirm termination returns
`503 project_deletion_unavailable`; deletion never proceeds underneath an
unconfirmed live turn.

Deletion is restart-safe. While a claim is pending, coordinator startup skips
ordinary recovery for that project's runs and the toolchain APIs cannot start
new project work. A transient checkout, worker, storage, or Forgejo failure
returns `503 project_deletion_unavailable` and retains the claim and repository
identity; retry with the same key and the same `force` value to resume. Reusing
that key for different input returns `409 idempotency_conflict`. After success,
an exact retry with the same key is a no-op `200`; an unknown project or a
second delete with a new key returns `404 project_not_found`. Contradictory or
cross-project artifact identities return `409 project_deletion_conflict`
without touching the suspect resource.

## Returning a work order to Ready

A started work order that has not merged can start over from its handoff
brief (ADR-017):

```http
POST /api/v1/projects/prj_example/features/fea_example/return-to-ready
Idempotency-Key: back-to-ready-1
```

The coordinator stops the work order's runs, closes its pull request, deletes
its feature branch and managed checkouts, forgets its workspace and goal
acceptance, and moves it to `ready`. The handoff brief is kept, and the runs
and their conversations stay in its history. The response is the updated
feature. The next Start creates a fresh run from the brief on a fresh branch
at the default branch's current head, with the agents and models chosen then.
Repeating the request with the same `Idempotency-Key` finishes an interrupted
attempt. A work order that has not started returns `409 feature_not_started`.

## Closing a work order

A work order that will not merge, such as a duplicate, can be closed instead
of deleted:

```http
POST /api/v1/projects/prj_example/features/fea_example/close
Idempotency-Key: close-1
```

A started work order first returns to Ready as above (its runs stop, its pull
request closes, its branch is deleted); then it moves to `cancelled`, shown as
Closed. Its runs and conversations stay in its history. Closing a closed work
order answers it unchanged; a merged one returns `409 feature_ended`.

## Deleting a work order

Delete a work order and its isolated internal artifacts with an empty request:

```http
DELETE /api/v1/projects/prj_example/features/fea_example
Content-Length: 0
```

A successful response is `200 OK`:

```json
{
  "project_id": "prj_example",
  "feature_id": "fea_example",
  "deleted": true,
  "merged_changes_remain": false
}
```

For an unmerged work order in `draft`, `planning`, `implementing`, `reviewing`,
`ready_to_merge`, or `cancelled`, deletion closes its exact managed draft pull
request when present, deletes its exact Forgejo feature branch, removes its
managed checkout, and transactionally deletes the feature record plus its
runs, sessions, commands, session events, planning messages, interventions,
workflow events, recovery checkpoints, plan revisions, and run-control
records. A forced deletion first performs idempotent run termination. A durable
deletion claim is then stored before branch or checkout cleanup and fences new
run admission. If cleanup or the coordinator is interrupted, retrying the same
request adopts already-stopped work and already-closed or missing isolated
artifacts, then finishes the retained claim.

Deletion never checks out, updates, resets, merges, reverts, pushes, or deletes
the repository's recorded default branch. Before any external mutation, the
coordinator verifies that the stored feature branch is distinct from the base
branch; contradictory identities return `409 feature_deletion_conflict`.
Because the default branch is unchanged, project synchronization heads and
destination watermarks remain valid and require no adjustment.

Completed work orders may also be deleted. Their feature branch, managed
checkout, and coordinator records are removed, but their already-merged pull
request is not mutated and their merged changes remain on the default branch.
The response states this explicitly as `"merged_changes_remain": true`.
Deletion is not a revert.

The coordinator refuses a default deletion with `409 feature_active` while a
run is active or any session may still own a live provider turn. The user may
then explicitly retry with `?force=true` and an `Idempotency-Key`; force deletion
stops the work order's exact active attempts and makes its run and sessions
terminal before deleting artifacts. Temporarily unavailable run termination,
Forgejo, or checkout cleanup returns `503 feature_deletion_unavailable`; retry
with the same idempotency key. A missing feature, including a repeat after
successful deletion, returns `404 feature_not_found`. The cleanup effects
themselves are idempotent even though the now-missing resource has the required
`404` response.

## Preparing a feature workspace

For the real-provider workflow, starting a run performs the first half of
workspace preparation before the provider session starts. The coordinator
reconciles the fixed agent collaborators and the repository's default-branch
protection, then reserves the selected project's repository identity, default
branch, exact current commit, and deterministic `commitarium/{featureID}` branch
name in SQLite. It then clones that default branch into the feature's dedicated
managed checkout and passes that checkout's workspace ID to the worker. The
initial lead turn and every clarification reply therefore run in the selected
project, even when several projects or work orders are active concurrently.

This early workspace remains `preparing`: it has a checkout, but no feature
branch or pull request yet. `GET` on the workspace route can return that state
while goal clarification is open.

After explicit goal acceptance, the same empty-body workspace action may be
used to reconcile the pinned checkout without starting an agent:

```http
PUT /api/v1/projects/prj_example/features/fea_example/workspace
Content-Length: 0
```

The feature must still be in `draft`, its goal must be accepted, and its project
must have a verified Forgejo repository binding. The checkout stays on the
saved default branch and the workspace stays `preparing`; this operation does
not create the reserved feature branch or a pull request. The normal planning
action performs the same reconciliation itself, so clients do not have to call
this route separately. The host and real agent containers mount the same
managed-workspace root, so the user and assigned agents see the same work-order
checkout.

The request that creates the durable reservation returns `201 Created`; later
exact retries return `200 OK`.

Only a durable `plan_submitted` event triggers promotion. The coordinator first
requires the planning checkout to remain clean, on the pinned default branch,
and at the exact saved commit. It then switches that checkout to the reserved
feature branch, creates the matching Forgejo branch from the saved commit, and
opens a draft PR into the saved base branch. Its `WIP:` title makes it a Forgejo
draft. The body contains the accepted goal and a hidden stable feature marker;
the agreed plan is then appended with its own idempotency marker. Intermediate
proposals and objections stay in Commitarium.

Promotion is restart-safe at every boundary. An already-switched local branch,
already-created exact remote branch, or already-created marker-owned PR is
adopted on retry. A branch at another commit, dirty planning checkout, missing
recorded resource, closed or non-draft PR, ambiguous matching PRs, or different
marker ownership stops for user review instead of resetting work or creating a
replacement.

Before recording the early checkout as ready, the coordinator requires a clean
working tree at the saved base commit and configures credential-free remotes for
the host and Compose network addresses. The Forgejo token is supplied to the
clone as a temporary Git process setting; it is not written into `.git/config`,
SQLite, the API response, or logs. Before agreement-time branch promotion, any
file change or unexpected commit stops publication for user review;
Commitarium does not discard planning-time writes. After branch readiness,
retries permit both newer commits that
descend from the base and uncommitted edits. They still verify the exact working
tree root, feature branch, remotes, and ancestry. Commitarium never resets,
cleans, deletes, or silently repairs contradictory user work.

```json
{
  "id": "wsp_fea_example",
  "project_id": "prj_example",
  "feature_id": "fea_example",
  "repository": {"owner": "commitarium", "name": "example"},
  "base_branch": "main",
  "branch": "commitarium/fea_example",
  "base_commit_id": "0123456789abcdef0123456789abcdef01234567",
  "status": "branch_ready",
  "branch_created_at": "2026-09-09T20:00:01Z",
  "checkout": {
    "workspace_id": "wsp_fea_example",
    "relative_path": "wsp_fea_example",
    "created_at": "2026-09-09T20:00:02Z"
  },
  "pull_request": {
    "number": 7,
    "url": "http://localhost:3001/commitarium/example/pulls/7",
    "draft": true,
    "recorded_at": "2026-09-09T20:00:03Z"
  },
  "merge": {
    "approved_commit_id": "89abcdef0123456789abcdef0123456789abcdef",
    "ready_at": "2026-09-09T21:00:00Z"
  },
  "created_at": "2026-09-09T20:00:00Z",
  "updated_at": "2026-09-09T21:00:00Z"
}
```

The example above is the `branch_ready` representation returned after plan
agreement and mutual implementation approval. The `merge` object appears only
after both agents have approved one exact commit. After Forgejo merges it, the
same object also includes `merge_commit_id` and `merged_at`, while
`pull_request.draft` becomes `false`. Before planning agreement, `status` is
`preparing`, `branch_created_at`, `pull_request`, and `merge` are absent, and
`checkout` is present.

`GET` on the same route returns the stored resource and does not contact
Forgejo. For `PUT`, a missing accepted goal or repository binding returns `409`;
unavailable Forgejo or Git checkout preparation returns `503`. A workspace
mismatch returns `409 workspace_conflict` for user review. The
checkout response exposes only its stable workspace-relative identity, not a
machine-specific absolute host path. `pull_request.recorded_at` is the
coordinator's durable recording time, not Forgejo's server-side creation time. A
separate planning action assigns the lead to this checkout.

## Reading a completed handoff source

### Project-level canonical handoff

`GET /api/v1/projects/{projectID}/handoff` is the project-level source used by
the trusted desktop to bring the original local project up to the current
internal default branch:

```json
{
  "project_id": "prj_example",
  "source": {
    "repository": {"owner": "commitarium", "name": "example"},
    "default_branch": "main",
    "head_commit_id": "fedcba9876543210fedcba9876543210fedcba98"
  },
  "completed_features": [
    {
      "feature_id": "fea_example",
      "title": "Document local setup",
      "base_commit_id": "0123456789abcdef0123456789abcdef01234567",
      "merge_commit_id": "fedcba9876543210fedcba9876543210fedcba98",
      "merged_at": "2026-09-13T14:00:00Z"
    }
  ]
}
```

Completed work orders are ordered by where their merge commits sit on the
default branch's first-parent history, walking back from the current head.
Each `base_commit_id` is that merge commit's first parent (the default-branch
state the merge was applied onto), so each item's base is the previous item's
merge even when work orders ran in parallel or were brought up to date; it is
not necessarily the base the work order's branch started from. A commit on that
walk that is not a completed work order's merge, a completed merge that is not
on it, or a duplicated merge is treated as contradictory state. The ordered
identities let the desktop list
the work orders after a destination's private sync watermark. The current head
is read from Forgejo on every request; completed feature identities come from
durable coordinator state. The desktop must fetch and verify the named Git
objects before writing locally because the HTTP response alone does not prove
that Forgejo still contains them.

This read-only route never receives a host path, local commit, remote URL, or
credential. An unknown project returns `404 project_not_found`; an unbound
project returns `409 forgejo_repository_not_bound`; contradictory completed
state returns `409 handoff_conflict`; and an unreadable Forgejo default branch
returns `503 repository_unavailable`.

### Merged versions

`GET /api/v1/projects/{projectID}/merged-versions` lists what a deployment can
be set to (THIN_CLIENT_PLAN.md, T3): each completed work order's merge commit,
named after the work order, newest first. It reads only the coordinator's own
records and never contacts Forgejo, so the host can ask on each look at the
deploy page.

```json
{
  "project_name": "Simple To-Do",
  "versions": [
    {
      "commit_id": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "title": "Add search",
      "merged_at": "2026-12-13T10:03:00Z"
    }
  ]
}
```

A work order that merged with nothing to add records an earlier merge's
commit; each commit appears once, under the work order that merged it first.
Work orders without a merge commit are left out. An unknown project returns
`404 project_not_found`.

### Feature-level compatibility handoff

After the approved Forgejo revision has been merged and the feature is
`completed`, the trusted desktop can retrieve the exact source identities for a
future local synchronization:

```http
GET /api/v1/projects/prj_example/features/fea_example/handoff
```

```json
{
  "project_id": "prj_example",
  "feature_id": "fea_example",
  "source": {
    "repository": {"owner": "commitarium", "name": "example"},
    "base_branch": "main",
    "feature_branch": "commitarium/fea_example",
    "base_commit_id": "0123456789abcdef0123456789abcdef01234567",
    "approved_commit_id": "89abcdef0123456789abcdef0123456789abcdef",
    "merge_commit_id": "fedcba9876543210fedcba9876543210fedcba98"
  },
  "pull_request": {
    "number": 7,
    "url": "http://localhost:3001/commitarium/example/pulls/7"
  },
  "merged_at": "2026-09-11T14:00:00Z"
}
```

`base_commit_id` and `approved_commit_id` define the reviewed net change that
the trusted host will eventually reproduce as one clean user-authored commit.
`merge_commit_id` proves which internal Forgejo merge completed the work order;
it is not an instruction to copy Forgejo's merge history or agent authors into
the user's repository.

This route is read-only and uses Commitarium's durable accepted result. It does
not inspect or change the user's repository, contact an upstream provider, or
claim that the internal Git objects still exist. The later trusted-host sync
must fetch and verify every returned object ID before changing local Git state.
An incomplete or unmerged feature returns `409 handoff_not_ready`; contradictory
project/workspace identities return `409 handoff_conflict` for user review.

After the trusted desktop has reproduced this handoff as one clean local commit,
its separate native upstream command may publish that recorded commit as a new
`commitarium/` branch through the user's system Git configuration. That action
does not add an HTTP mutation here: the coordinator remains unaware of upstream
credentials and never pushes to the user's remote.

## Starting and observing a run

Only a `ready` work order can start (ADR-015), unless the Start skips
clarification (below); anything else returns `409 feature_not_startable`. In
`real_agents` mode the run begins with the lead's planning proposal from the
work order's handoff brief (see below).

A work order's agents, models, and workflow settings are chosen at Start, not
while drafting. The optional body names them; every field is optional and an
omitted one keeps the work order's current setting. Agents and models never
come from the project (ADR-027): a work order created without them has none
until a Start names them:

```http
POST /api/v1/projects/prj_example/features/fea_example/runs
Idempotency-Key: user-selected-stable-key
Content-Type: application/json

{
  "agent_providers": {"lead_agent": "codex", "reviewer_agent": "claude-max"},
  "agent_models": {"lead": "gpt-5.6-sol", "reviewer": "claude-opus-5"},
  "autonomy_policy": "run_to_completion",
  "merge_policy": "require_user_approval",
  "steps": {"documented_plan": true, "reviewer": false}
}
```

The chosen settings are saved on the work order, then snapshotted by the run.
Unknown fields return `400 invalid_json`; agents, models, and policies are
validated as for project settings. An empty body starts with the current
settings. Without a reviewer step the reviewer may be omitted; the lead is
then named for that role, which never runs.

The coordinator never picks agents or models for the user or the assistant
(ADR-027). Before anything changes (a refused Start leaves a draft a draft) it
refuses a choice that cannot run, each with a message that says what to do:

- `400 agents_not_chosen`: no lead agent and model (or no reviewer's, when
  the steps have a reviewer).
- `409 agent_not_found`: a named agent does not exist.
- `409 agent_signed_out`: a run waits for the agent to log in again.
- `409 agent_at_limit`: the agent is at its usage limit, as a run waiting on
  it or its latest usage report says, with the reset time when known.
- `400 model_unavailable` or `503 model_catalog_unavailable`: the agent's
  worker does not offer the model, or its models are not known yet.

Premium models still need the user's approval on the assistant's actions
(`409 premium_approval_required`).

`phase_choices` (optional, ADR-031) chooses models and efforts by phase:
`{"lead_plan_model", "lead_plan_effort", "lead_effort", "reviewer_plan_model",
"reviewer_plan_effort", "reviewer_effort"}`, each optional. Planning turns
(the planning discussion, its recovery, and the reviewer's plan confirmation)
run on a role's planning model and effort; later turns on its model and
`*_effort`. An empty planning model or effort is the role's own; an empty
effort is the model's default. The agent never changes, so a planning model
must be one the role's agent offers (`400 model_unavailable`), and each
effort one its model's catalog lists (`400 effort_unavailable`); a malformed
value returns `400 invalid_phase_choices`. The choices are saved on the work
order (a single work order's response carries `phase_choices` when it has
any) and read whenever a turn is routed. Switching a role's model with
`POST /api/v1/runs/{id}/models` clears that role's planning model and effort,
so the new model runs every phase.

`steps` chooses the work order's optional steps (ADR-018). Both default to
`true`, and a reviewer requires a documented plan, so `{"documented_plan":
false, "reviewer": true}` returns `400 invalid_steps`:

- **Full** (`documented_plan` and `reviewer`): the lead and reviewer agree a
  commit-ordered plan, and code review and the lead's readiness acknowledgement precede the merge gate.
- **Reviewed plan** (`reviewer` with `code_review: false`, ADR-031): the lead
  and reviewer agree the plan as in Full; once the lead's implementation is
  verified the run goes straight to the merge gate, with no code review or
  readiness turn, and the coordinator's merge approval says
  the work order had no code review. `code_review` defaults to `true` and is
  ignored without a reviewer.
- **Planned** (`reviewer: false`): the lead submits its plan in its first
  planning turn, the coordinator publishes it without an approval turn, and
  after the published implementation is verified the run goes straight to the
  merge gate.
- **Quick change** (neither): at Start the coordinator publishes "No documented
  plan" as the run's plan, which opens the feature branch and draft pull
  request, and the lead's first turn implements the accepted goal without a
  plan checklist. A scope-changing intervention cannot replan such a run; it
  goes Back to Ready instead.

Without a reviewer, Forgejo's branch protection still requires one approval.
At the merge gate the coordinator posts that approval as the dedicated
`commitarium-merge-gate` Forgejo identity (it creates the user and gives it
write access if needed; the coordinator itself opened the pull request and
cannot approve it), stating that the work order had no reviewer and whether
the user or the auto-merge policy approved the merge, then merges normally. Feature and run responses carry the
chosen `steps` object.

`steps.clarification: false` starts a `draft` work order without
clarification: the coordinator writes the handoff brief with the title and
description as its goal, moves the work order to `ready`, and starts it as
above. A goal that is not a valid brief returns `400 invalid_goal`.
`clarification` is not stored; on a `ready` work order it has no effect.

A successful response is `202 Accepted` and points to the run resource:

```json
{
  "id": "run_opaque",
  "feature_id": "fea_example",
  "status": "running",
  "paused": false,
  "dialogue_limits": {
    "planning_rounds": 6,
    "implementation_review_rounds": 6
  },
  "agent_providers": {
    "lead": "codex",
    "reviewer": "claude"
  },
  "agent_models": {
    "lead": "gpt-5.6-sol",
    "reviewer": "claude-sonnet-5"
  },
  "merge_policy": "require_user_approval",
  "autonomy_policy": "review_each_phase",
  "plan_version": 1,
  "started_at": "2026-09-08T17:30:36Z",
  "updated_at": "2026-09-08T17:30:36Z",
  "sessions": [],
  "intervention_targets": []
}
```

The run settings shown above are copied from the feature's immutable effective
settings, not re-read from the project. They therefore remain the values chosen
when the work order was created even if project defaults change before the run
is admitted. Every real-provider start and resume carries the run's current
role model. Workers never select a fallback; Claude also rejects an
initialization event that reports a different model.

**Usage limits.** A turn that fails because its agent reached its provider
usage limit (worker error `usage_limit`, with `resets_at` when the provider
says) pauses the run as a blocker instead of failing it. The run then carries
`"usage_limit": {"agent", "role", "resets_at"}`, and the coordinator continues
it on its own a minute after `resets_at`, or every 15 minutes when the reset is
unknown; a limit still reached pauses it again. Recovery's `continue` tries at
once. `GET /api/v1/agents/limits` answers
`{"limits": [{"agent", "resets_at", "waiting"}]}` for the agents whose limit has
paused work. The attention item is `usage_limit`, informational.

**Interrupted turns.** A turn cut off by infrastructure (the worker attempt
left indeterminate by a worker restart, the worker unreachable, or a provider
failure such as an overloaded API or a dropped connection) is retried
automatically up to 3 times, 30 seconds, 2 minutes, and 5 minutes apart,
waiting for the worker to answer before each. Meanwhile the run waits as a
blocker carrying `"retrying": {"cause", "retry", "of", "due_at"}`, and its
attention item is `retrying`, informational. A retry resumes the same
conversation in a fenced successor attempt; recovery's `continue` retries at
once and starts the count afresh. Once the retries are spent the run blocks as
before, its reason saying how many ran.

**Blockers and recoveries (ADR-032).** A run waiting on a blocker carries
`"blocker": {"kind", "check", "detail", "fingerprint", "recorded_at"}`. `kind`
is `agent` (the agent gave up, broke something, misunderstood, or skipped a
step, such as its audit comment), `check` (a coordinator check of git or
Forgejo failed), `environment` (an interrupted turn, a login, no desktop),
`limit`, `commitarium` (a check kept refusing a turn after the agent handed
in exactly what it asked for: likely a problem in Commitarium), or `other`.
`fingerprint` recognises the same failure when it repeats. `recoveries` lists
each recovery chosen for the run (`how`, `guidance`, `from_assistant`,
`fingerprint`, `created_at`); automatic retries are not listed, but a refused
turn Commitarium handed back to its agent is, as `how` `self_correction`
with the correction as `guidance` (at most two per failure; the assistant
cannot choose it). `recovery_exhausted` is set once the blocker's failure has
had four recoveries, the run eight, the same failure still blocks after a
fresh conversation, or the kind is `commitarium`; its attention item is then `recovery_exhausted`,
actionable, titled "Commitarium couldn't finish this", with a plain reason. Failed checks, refused results, an
agent's question, usage limits, and expired logins are never retried this way.
`GET /api/v1/agents/usage` answers `{"agents": [{"agent", "windows": [{"name",
"used_percent", "resets_at", "limited"}], "observed_at"}]}`: each connected
agent's account usage as its worker last saw it (Codex reports percentages
per window; Claude what its rate-limit events carry). Providers report only
while working, so `observed_at` says how old it is; an unreachable worker is
left out. Each worker serves its own report at `GET /internal/v1/usage`.

`POST /api/v1/runs/{runID}/models` with
`{"lead_model": "...", "reviewer_model": "...", "when": "now"|"next_turn"}`
switches a working run's models (ADR-021). Name one or both roles; each keeps
its agent, and the models must be in that agent's catalog. `next_turn` lets a
turn in progress finish and applies the new model from the role's next turn.
`now` also stops an agent working on a changed role: a work order resumes the
same conversation on the new model, told it was interrupted, and a session
hands the turn back to the user. The change is noted in the role's transcript,
and feature usage reports each role's tokens per model under `models`. It
answers the run; `409 run_not_changeable` once the run has ended.

`GET /api/v1/runs/{runID}` returns the current run status and every session
created so far. Each session ID links to its detail, history, stream, and
control endpoints. Terminal run statuses are `succeeded`, `stopped`, and
`failed`; `waiting_for_user` is durable but resumable.

Run responses also contain `paused` and, while waiting or paused, a machine-readable
`wait_kind`:

- `clarification`: an agent needs the user's input;
- `phase_checkpoint`: a normal boundary that `run_to_completion` may dispatch;
- `round_cap`: the configured planning or review limit was reached;
- `blocker`: contradictory, ambiguous, unavailable, or recovery-sensitive state
  requires user review;
- `merge_gate`: both agents are ready, but configured validation or the
  `require_user_approval` merge policy is still outstanding;
- `paused`: the user armed the run-level pause gate.

Clients should use `wait_kind` to choose controls and labels, and show `reason`
as the human-readable explanation. They must not infer control state by parsing
the reason text.

A work order that autopilot started early, while the work it follows (`after`)
was still being built, plans and has its plan reviewed as usual, then stays at
the plan's `phase_checkpoint` instead of implementing (ADR-037). Its reason says
why in plain words: "Planned; implements once “X” has merged." or "Planned;
implements when a slot frees: …" when as many work orders as `max_running`
allows are already working. Early planning takes no slot; a work order counts
toward `max_running` once it implements. The coordinator implements it on its
own once nothing holds it, also after a restart; its first implementation turn
merges the default branch in and checks the plan against the merged code first,
posting a `## Plan update` section when the plan had to change. The user's own
`POST /api/v1/runs/{runID}/implementation` is not held.

Every run also exposes `plan_version`. It begins at `1` for the original
lead/reviewer agreement. A user-approved scope-changing intervention advances
the same run to the next version; earlier planning messages remain available
for history but are no longer used as the current implementation plan.

### Failed turns pause the run

Only the user (stop, delete, back to Ready) or a merge ends a work order
(ADR-017). When a provider turn fails — a provider error, a rate limit, an
expired login — the provider's error is recorded on the session, the session
stays active, and the run waits with `wait_kind: "blocker"` and a reason
naming the failure. `continue` below retries the turn in a fenced successor
attempt in the same provider conversation; a turn that never got a provider
conversation starts one from the durable briefing. A turn the user force
stopped still stops.

When the failure was an expired provider login (the worker's
`provider_login_required`), the turn first retries like an interrupted one
(30 s, 2 min, 5 min), since a refresh that failed once can work on the next
turn; an agent already known to need a sign-in skips the retries. Then the
agent is marked as needing a sign-in, and the run response includes the agent
and role it waits for (a run waiting on both its agents is found by either
sign-in):

```json
{"status": "waiting_for_user", "wait_kind": "blocker", "login_required": {"agent": "claude", "role": "reviewer"}}
```

Once the agent is connected again, the host calls
`POST /api/v1/agents/{agentID}/logged-in`; the coordinator continues every
run waiting on that agent as if the user chose `continue`, and responds with
`{"resumed": 1}`. The same happens when any turn on the agent works, and the
coordinator tries the longest-waiting run itself every 5 minutes (every 30
after an hour), so a login fixed outside the desktop resumes the work too. A
paused run keeps its wait for when it is unpaused. The user can also continue
such a run directly; autopilot spends no recovery on it.

A run that failed before this behavior existed still has its conversations,
branch, and plan. `POST /api/v1/runs/{runID}/reopen` turns a `failed` run of
an unfinished work order back into a blocker at its last turn, reactivating
the session that failed; reopening an already reopened run returns it
unchanged. Other runs return `409 run_not_reopenable`.

### Recovering a blocked run

When a run is `waiting_for_user` with `wait_kind: "blocker"`, the user always
has a way to inspect again, continue, replace the conversation, or leave the
run paused. The smallest request preserves the original approve-and-continue
behavior:

```http
POST /api/v1/runs/run_opaque/recover
Idempotency-Key: recover-run-1
Content-Length: 0
```

An explicit action and optional guidance may be supplied instead:

```json
{
  "action": "continue",
  "message": "Re-read the accepted goal before returning the missing result."
}
```

The actions are:

- `recheck`: inspect durable worker, Git, Forgejo, artifact, and checklist
  effects only; do not start a successor;
- `continue`: confirm from durable effects first, otherwise resume the same
  provider conversation; if that resume is explicitly unavailable, start one
  fresh fenced conversation with the durable briefing;
- `replace`: confirm from durable effects first, otherwise supersede the old
  attempt only after proving it has no live process, then start one fresh
  fenced conversation;
- `leave_paused`: make no state change.

This applies to clarification, planning, agreed-plan publication,
implementation, review, correction, readiness, and merge reconciliation
blockers. No action starts a second writer while the original can still be
alive. All external publication and transition effects remain idempotent.

If the attempt and its effects are now confirmable, the workflow advances from
that checkpoint and follows the run's snapshotted `autonomy_policy` and
`merge_policy`. For example, a durable verified approval can advance review to
the lead readiness decision and then `ready_to_merge`. If an effects-only
confirmation still fails, the response retains `wait_kind: "blocker"` and the
existing `reason`. The frontend should keep the message composer and all
applicable recovery controls available so a blocked work order never becomes a
dead end.

The response is the ordinary run resource with `202 Accepted`, plus a
`recovery` object containing the chosen action, affected role/provider,
classification, evidence, missing-result kind, process status, successor kind,
and currently available actions. `Idempotency-Key` is required. Repeated or
concurrent requests are safe across coordinator restarts: exact durable
attempt IDs, event cursors, verification markers, worker fencing, per-run
admission claims, and idempotent external reconciliation prevent duplicate
provider attempts or effects. An unknown run returns `404 run_not_found`; a
run that is paused, terminal, running, or waiting for another reason returns
`409 recovery_not_allowed`.

## Queuing a user intervention

An intervention is a message addressed to one of the run's two long-lived agent
conversations. It is different from an ordinary session command because the
coordinator must never send new text into a provider turn that is already
running. Submitting one atomically stores the message, records it as a
`user_message` event on the target session, and arms the run-level pause gate:

```http
POST /api/v1/runs/run_opaque/interventions
Idempotency-Key: intervene-storage-choice-1
Content-Type: application/json

{
  "target": "lead",
  "message": "Please reconsider whether SQLite is appropriate for this feature."
}
```

`target` must be `lead` or `reviewer`, and `message` must not be blank unless
an optional `attachments` names project files uploaded to
`/api/v1/attachments/{projectID}` (see
[Message attachments](#message-attachments)); the stored `message` then ends
with the line naming them. The reviewer becomes available only after its
persistent reviewer session exists.
The response is the ordinary run resource with `202 Accepted`; its additive
fields have this shape:

```json
{
  "paused": true,
  "wait_kind": "paused",
  "intervention_targets": [
    {"role": "lead", "session_id": "run_opaque:lead"},
    {"role": "reviewer", "session_id": "run_opaque:reviewer"}
  ],
  "intervention": {
    "id": "int_opaque",
    "session_id": "run_opaque:lead",
    "target": "lead",
    "message": "Please reconsider whether SQLite is appropriate for this feature.",
    "status": "waiting_for_boundary",
    "requested_at": "2026-09-12T12:30:00Z",
    "updated_at": "2026-09-12T12:30:00Z"
  }
}
```

`intervention_targets` is always an array and contains only non-terminal lead
or reviewer sessions. It is empty for a terminal run. `intervention` is omitted
until the first request and then identifies the latest request, including after
it is answered. An answered intervention also contains `effect`, for example:

```json
{
  "status": "answered",
  "effect": "replanning_required",
  "answered_at": "2026-09-12T12:31:00Z"
}
```

After ordinary guidance is consumed, or a scope-changing answer is admitted
into a new plan version, the same object also contains `resolved_at`. This
timestamp is omitted while clarification or another safe decision is still
required.

The intervention statuses are:

- `waiting_for_boundary`: the current bounded agent turn is still finishing;
- `queued`: the run is both paused and waiting, and the coordinator has not yet
  admitted the delivery attempt;
- `being_answered`: the coordinator resumed the exact selected provider
  conversation and the agent is answering;
- `answered`: the visible answer and its structured effect are durable.

At a safe boundary the coordinator resumes the target's existing provider
session in the same managed workspace. It never injects the text into an
already-running provider turn. Factual activity and the final answer use the
ordinary target-session event history and SSE stream. The intervention-only
turn is instructed not to edit files, commit, push, modify a pull request,
submit a formal review, or continue the saved workflow.

The agent returns one explicit effect rather than requiring the coordinator or
frontend to infer intent from prose:

- `guidance_applied`: later work can honor the message without changing the
  accepted goal or agreed plan;
- `clarification_required`: the agent needs another user exchange;
- `replanning_required`: following the message changes the accepted goal,
  scope, or agreed plan.

Completion returns the target session to `waiting_for_user`, but leaves the run
`paused` and `waiting_for_user`. Talking to an agent and continuing the workflow
are deliberately separate actions.

Only one unfinished intervention may exist for a run. An exact retry with the
same key and body returns the same request without another event. Reusing the
key with a different run, target, or message returns
`409 idempotency_conflict`; another key while one is unfinished returns
`409 intervention_in_progress`. Selecting a conversation that does not exist
or cannot be resumed returns `409 intervention_target_unavailable`, and a
terminal run returns `409 intervention_not_allowed`.

Admission and completion are transactional and use a deterministic worker
attempt identity. If the coordinator restarts while the answer is running, it
reattaches to that exact attempt and consumes its durable/live events without
sending the intervention a second time.

## Pausing and resuming a run

Run-level pause is a coordinator handoff gate, not an operating-system freeze
of a provider process. If a lead or reviewer turn is already admitted, that
turn may finish and its messages and verified side effects remain durable, but
the coordinator will not admit the following agent turn or perform an automatic
merge. It stops at the next safe boundary instead.

```http
POST /api/v1/runs/run_opaque/pause
Idempotency-Key: pause-run-1
Content-Length: 0
```

The response is `202 Accepted`. `paused` becomes `true` and `wait_kind` is
`paused`. If the run was already waiting at a checkpoint, the coordinator
retains that exact checkpoint internally. If it was running, the gate remains
armed until the current provider turn reaches its boundary.

Resume with a different stable key:

```http
POST /api/v1/runs/run_opaque/resume
Idempotency-Key: resume-run-1
Content-Length: 0
```

Resume is also `202 Accepted` and idempotent. For `run_to_completion`, a retained
`phase_checkpoint` is dispatched through the same deterministic planning or
implementation operation used before the pause; retries and coordinator
restarts therefore cannot start a second provider attempt. For
`review_each_phase`, resume removes the pause but does not skip the normal user
action for that phase. Resuming before an already-running provider turn ends
simply cancels the armed gate.

Resume returns `409 intervention_pending` while the latest intervention is not
`answered`. Once it is answered, behavior follows the structured effect:

- `guidance_applied`: `/resume` atomically records `resolved_at`, restores the
  exact saved wait kind and human-readable reason, removes the pause, and then
  honors the run's autonomy policy. An exact retry cannot consume the guidance
  twice or launch a duplicate turn.
- `clarification_required`: `/resume` returns
  `409 intervention_clarification_required`; the run stays paused so the user
  can send another intervention message to the agent.
- `replanning_required`: `/resume` returns
  `202 Accepted` after read-only verification of the existing feature branch,
  managed checkout, draft pull request, and previously published plan. The
  coordinator records the current Forgejo branch head as the new committed Git
  baseline, preserves local edits, clears stale merge readiness, advances
  `plan_version`, returns the feature to `planning`, and resumes the same lead
  conversation for a revised proposal. The user's exact intervention is the
  approved scope amendment; `features.accepted_goal` remains the original
  accepted goal, while the durable plan revision stores the combined effective
  goal. Exact retries reuse the same plan version and worker attempt.

If the branch, checkout, pull request, or old plan cannot be confirmed, resume
returns `409 intervention_replanning_required` and keeps the run paused. A
temporarily unavailable checkout or Forgejo returns `503
replanning_unavailable`.

Under `review_each_phase`, the first revised lead proposal settles at
`waiting_for_user` with `wait_kind: "phase_checkpoint"`; the existing
`POST /api/v1/runs/{id}/planning/reviewer` action resumes the original reviewer
conversation rather than creating another session. The normal planning-round
action then alternates those same conversations until the lead submits the
complete revised plan or the run's snapshotted round cap is reached. Only
messages from the current `plan_version` count toward that cap.

The submitted revision is appended as a new marked `Agreed implementation
plan` section in the existing Forgejo pull request. Earlier plan sections remain
as audit history and no conversational messages are copied into Forgejo. The
coordinator requires the branch and checkout to remain at the recorded
replanning baseline while allowing preserved uncommitted edits. The first
published implementation must descend from that exact baseline, so preserved
committed work cannot be discarded. Implementation then uses the revised
effective goal and plan and has versioned worker-attempt IDs, so it cannot
collide with work performed under an earlier plan. Under
`run_to_completion`, reviewer consultation, agreement, publication, and the
implementation handoff advance automatically through these same operations.

These gates prevent “Continue workflow” from silently discarding, bypassing, or
misapplying user guidance.

Both endpoints require an empty body and reject terminal runs. Reusing one
`Idempotency-Key` for the opposite action returns `409 idempotency_conflict`.
These run controls are distinct from session `pause`/`continue` commands: the
session commands express worker/provider capabilities, while run pause governs
coordinator admission between bounded turns.

The default runtime uses deterministic simulated agents. They pause briefly
between scripted events so session activity is observable. The simulation
includes one `changes_requested` review, one corrective coder session, and a
final approving review.

Setting `COMMITARIUM_RUNNER_MODE=real_agents` connects this endpoint to the
real worker path. The historical `real_codex_lead` value remains as an alias,
but each
role is routed to the Codex or Claude worker selected in the run snapshot. Start
both real Compose profiles when projects may select either provider. The project
must already have a Forgejo repository binding. This opt-in mode prepares the
feature's selected-project checkout and runs a persistent read-only lead
conversation there to clarify the goal. Each response is visible through the
normal session history and SSE endpoints. On success, the run and session both
become `waiting_for_user` and the feature remains `draft` until the user accepts
the goal explicitly. Repository or checkout conflicts return a specific `409`
error; temporary Forgejo or checkout failures return `503` rather than being
reported as generic internal errors.

Feature retrieval includes `accepted_goal` and `goal_accepted_at` after that
acceptance. Both fields are omitted while clarification remains open.

## Starting the lead planning proposal

In `real_agents` mode, starting a ready work order begins planning directly.
The coordinator:

1. re-pins the work order's checkout to the default branch's current head when
   main has moved since the handoff brief was written and no feature branch
   exists yet (the checkout was only ever read by the assistant);
2. records the handoff brief as the feature's accepted goal and appends
   `feature.goal_accepted`;
3. creates the run, moves the feature from `ready` to `planning`, and creates
   the lead session; and
4. starts the lead's first turn in the managed checkout.

The lead's first turn receives the brief (goal, areas to touch, what to plan
around, open questions), the repository identity, base branch and commit, and
the reserved branch name. It first checks the brief against what changed since
the brief's commit (or, when main has not moved, that the areas still match
the code), then proposes the commit-by-commit plan. It must not modify files,
install dependencies, commit, push, or implement. On completion the run waits
with a reason stating that the proposal is ready for reviewer consultation.
Under `review_each_phase` the user starts the reviewer with the endpoint below;
under `run_to_completion` that action is dispatched server-side.

Retrying the start with the same `Idempotency-Key` returns the existing run.

## Starting the first planning review

After the lead proposal is ready, start one separate reviewer conversation:

```http
POST /api/v1/runs/run_opaque/planning/reviewer
Idempotency-Key: start-reviewer-1
Content-Length: 0
```

The feature must be in `planning`; the run and lead must be waiting; the lead's
planning attempt must be terminal and fully copied into coordinator history;
and the pinned managed checkout must be ready. The coordinator selects
the last completed `message` from that lead turn as its final proposal. Any
earlier provider-authored preamble remains in the lead session activity but is
not mistaken for the proposal.

Reviewer session creation, its first deterministic worker attempt, and the run
transition to `running` commit in one SQLite transaction. A coordinator restart
therefore cannot leave a half-created session that might cause a duplicate
launch. The reviewer starts a new provider conversation in the same managed
workspace and receives the accepted goal, repository/base facts, reserved
branch name, and the lead proposal verbatim. It is instructed to inspect and critique without
changing files, installing dependencies, committing, pushing, or implementing.

Completion leaves both sessions and the run at `waiting_for_user`. Repeating
the action returns the same reviewer session without another worker attempt.
Missing or contradictory prerequisites return `409 reviewer_not_ready`.

With `review_each_phase`, this endpoint stops after the first reviewer response;
the user explicitly begins the discussion round below. With
`run_to_completion`, the coordinator begins that same bounded action
server-side. The first-review step itself does not update Forgejo.

## Continuing the planning discussion

After the first reviewer response is ready, start the autonomous planning loop:

```http
POST /api/v1/runs/run_opaque/planning/round
Idempotency-Key: planning-round-1
Content-Length: 0
```

The run, lead, and reviewer must all be waiting; the feature must remain in
`planning`; both provider session IDs must be present; planning history must end
with a reviewer response; and the pinned managed checkout must remain ready.
Missing or contradictory prerequisites return
`409 planning_round_not_ready` or `409 planning_round_conflict`.

If the run is waiting with `wait_kind: "round_cap"`, this explicit user action
authorizes exactly one additional complete lead/reviewer round. The coordinator
durably increases only this run's snapshotted planning limit by one before it
resumes the lead. Retrying the same `Idempotency-Key` never grants another
round; a later deliberate continuation must use a fresh key.

The action first resumes the lead's existing provider conversation with the
reviewer's exact response. When that response is durable, the coordinator
resumes the existing reviewer conversation with it. The agents continue
alternating in their original provider sessions, and every final response is
added to the same planning history and SSE stream. Both remain read-only.

Reviewer responses are ordinary Markdown with no required approval phrase. On
each later lead turn, the worker requests a schema-constrained result with one
of two actions:

- `respond`: continue the discussion with the supplied Markdown response;
- `submit_plan`: publish the supplied Markdown as the complete final plan.

The Codex adapter converts these private structured results into natural public
activity. `respond` becomes a normal `message`; `submit_plan` becomes a distinct
`plan_submitted` event. The coordinator therefore never guesses agreement by
searching prose. The lead is instructed to submit only after it concludes that
both agents genuinely agree and the plan satisfies the accepted goal.

Reaching the expanded cap returns the run to the same `round_cap` checkpoint.
The user can inspect or intervene again, or explicitly authorize one more round
with this endpoint.

After `plan_submitted`, the coordinator verifies that the stored repository and
host-visible checkout still have their exact managed identities and clean
pinned baseline. It then promotes the checkout, creates the exact feature
branch and open draft PR, and records those identities before publishing the
plan. A moved HEAD or uncommitted diff is preserved and treated as a conflict
requiring user review.

The coordinator preserves the existing PR body and appends one hidden
publication marker followed by an `Agreed implementation plan` section. The
marker is derived from the durable submitted-plan event. A retry reads Forgejo
first: an exact marked section is accepted without another update, while the
same marker with different content is a conflict. After confirmation, a public
lead-session activity records the PR publication. `review_each_phase` waits for
the user to start implementation; `run_to_completion` dispatches that same
idempotent implementation action server-side.

If Forgejo publication cannot be confirmed, the coordinator publishes a
`recovery_assessment`, starts no agent or implementation work, and waits for the
user. Retrying this same action reconciles only the submitted plan. Reaching
the run's planning-round limit without submission likewise returns the run to
`waiting_for_user` so the user can resolve the disagreement or ambiguity. The
default six rounds permit up to twelve agent messages; zero is unlimited.

Each role's attempts are numbered deterministically from durable planning
history. An exact action retry therefore returns the existing run without
launching another loop. Recovery reattaches to an active exact attempt and can
continue a durable handoff between turns without starting two agents.

## Starting the first implementation turn

After the lead has submitted the agreed plan and the coordinator has confirmed
its exact marked section in Forgejo, `review_each_phase` starts implementation
explicitly with:

```http
POST /api/v1/runs/run_opaque/implementation
Idempotency-Key: start-implementation-1
Content-Length: 0
```

`run_to_completion` invokes this same action internally at the published-plan
checkpoint. The validation, deterministic attempt identity, API-visible state,
and retry behavior are identical in both modes.

The feature must be in `planning` at first admission; the run, lead, and
reviewer must all be waiting; both provider session IDs must be present; the
last shared planning message must be the lead's `plan_submitted` event; and its
publication activity must already be durable. The coordinator then performs a
read-only check of the recorded repository, feature branch, clean managed
checkout, unchanged planning commit, exact open draft PR, and exact marked plan
body. This verification cannot repair or update Forgejo. Missing, modified, or
contradictory state returns `409 implementation_not_ready`; an unavailable
Forgejo returns `503 forgejo_unavailable`. No provider turn starts in either
case.

Once verified, the coordinator transitions the feature to `implementing` and
atomically changes the run and existing lead session to `running` while rotating
the durable worker cursor to `{lead-session-id}:implementation:1`. The database
transaction explicitly requires the feature to be `implementing`, so an
unexpected concurrent lifecycle change rejects the entire worker admission.
The worker resumes the same lead provider thread in the same managed workspace.

The lead receives the accepted goal, exact agreed plan, current workflow phase,
repository and branch identities, planning baseline, and draft PR identity. It
must first inspect the working directory, Git HEAD, branch, status, and diff.
Unexpected user work is preserved; missing, contradictory, or ambiguous state
must stop the turn before modification. When consistent, the lead may edit the
workspace and run available tests. The lead decides when the result is ready
for review. It then commits under its own configured Git identity, pushes exact
HEAD to the `commitarium` remote, posts one marked `Implementation summary`
comment to the draft PR, and returns the exact commit ID and PR number through
the `implementation_lead` output contract. If it cannot safely publish, it
returns a structured blocker without claiming a commit.

The response is `202 Accepted`, contains the ordinary run resource, and points
`Location` to `/api/v1/runs/{runID}`. Observable commands, file changes, tests,
and final messages use the existing lead-session history and SSE endpoint. The
coordinator does not infer success or readiness from free-form prose. For a
`published` result it read-only verifies the clean exact local HEAD, its descent
from the planning base, the Forgejo feature branch and draft PR head, the exact
published plan, and exactly one implementation comment with the attempt-owned
marker, required heading, non-empty audit summary, and configured lead login.
The audit summary may paraphrase the lead's terminal summary; prose equality is
not a publication identity. These checks confirm identities and external side
effects; they do not judge code quality or decide whether review should start.
The lead already made that decision by returning `published`.

Successful verification records a stable session activity event, transitions
the feature to `reviewing`, and atomically hands the still-running workflow to
the existing reviewer session. A structured blocker uses the lead's exact
reason. Missing, contradictory, or unavailable publication state records a
recovery assessment and waits without launching a replacement.

The attempt ID is deterministic. A retry after successful verification returns
the existing run without contacting Forgejo or the worker. If the worker result
is terminal but verification previously failed, another implementation action
temporarily marks the run as rechecking and verifies the same publication facts.
It performs no worker mutation, provider resume, commit, push, or PR write. A
coordinator restart during the active turn reattaches to this exact attempt and
records the existing recovery assessment event while that attempt remains live
or resumable. A fenced successor is considered only after the worker proves
the original can no longer write and the required result is still missing.
If the worker itself restarts during a cleanly running turn, its journal resumes
the exact provider conversation and the coordinator reconnects to the same
attempt and event cursor. Ambiguous command delivery or other unsafe recovery
state remains indeterminate and stops for user review.

## Automatic bounded implementation-review loop

After lead publication verification, no user action is required to start the
first review. The coordinator resumes the same reviewer provider conversation
that participated in planning on the reviewer agent's worker, as a session
separate from the lead's and under the agent's `<agent>-reviewer` Forgejo
identity (ADR-016). Its deterministic attempt ID is
`{reviewer-session-id}:review:1`; the run stays `running`, while SQLite prevents
the waiting lead and reviewer from becoming active together.

The reviewer receives the accepted goal, agreed plan, lead summary, exact
commit and PR identities, and a retry-stable audit marker. It inspects Git HEAD,
status, the baseline diff, and the exact PR head before deciding. It must not
modify tracked files, commit, push, alter the PR body, or merge. It posts one
formal Forgejo review using `APPROVED` or `REQUEST_CHANGES`, with the exact commit
ID and a body beginning with the hidden attempt marker followed by one non-empty
`Review` section. The review may contain detailed audit findings; conversation
messages are not copied to Forgejo.

The `implementation_reviewer` output contract returns `approved`,
`changes_requested`, or `blocked`. Successful review publication includes the
exact commit ID, PR number, and Forgejo review ID. The coordinator fetches that
exact review and verifies the open draft PR head, accepted plan, clean checkout,
review author, commit, decision, non-stale state, unique attempt marker, and
required review-section structure. The concise session summary may differ from
the richer Forgejo audit body. Approval does
not finish the workflow by itself: it resumes the same lead provider
conversation for an explicit readiness decision against that exact commit.

When a review returns `changes_requested`, the run stays active and the
coordinator automatically resumes the original lead provider conversation in
its lead worker. Correction attempt IDs are
`{lead-session-id}:correction:N`, where `N` is the review number being answered.
Its briefing includes the exact formal review, reviewed commit, accepted goal,
agreed plan, current PR, and durable workflow phase. The lead must inspect Git
and Forgejo before editing, address the findings, test the correction, create a
new descendant commit, push that exact HEAD, and post one marker-owned `Review
response` comment. The coordinator verifies the new clean PR head, ancestry
from the reviewed commit, plan, author, marker, and exact response body without
judging code quality.

A verified correction immediately resumes the same reviewer provider conversation
as `{reviewer-session-id}:review:N+1`, supplying the corrected commit and
response summary. The reviewer follows the same formal-review rules against
that new immutable revision. When the reviewer approves, the lead posts one
marker-owned `Merge readiness` PR comment and returns a structured green light
or concern. A verified green light moves the feature to `ready_to_merge` and
pins that exact commit as the only allowed merge target. The default policy
returns the run to `waiting_for_user`; automatic policy immediately enters the
same guarded merge action documented below. A concern gives the reviewer
another turn against the same commit.

Planning and implementation review each use the limits captured on the run when
it starts and default to six dialogue rounds. One round permits both agents to
speak, so the default permits up to twelve agent
messages per phase. A requested-changes review is paired with its corrective
lead response, including in the final allowed round; an approval is paired with
the lead's readiness response. If mutual agreement is still absent after round
six under the default, the run waits for user input before another round. Zero
means unlimited. Editing the project affects only work orders created later;
existing features and their active or historical runs retain their original
effective snapshots.

Recovery is idempotent before either reviewer admission, during an active
reviewer, correction, or readiness attempt, and after any terminal result.
Startup orders the numbered deterministic checkpoints, reattaches to the one
active attempt, or re-verifies the completed Forgejo review/lead response before
starting only the next missing stage. It never substitutes worker profiles,
starts both agents, or duplicates a review, commit, push, or audit comment.

## Sessions

A session (ADR-019) is a work order of kind `session`: one conversation with
the lead agent on the session's own branch. "Session" alone names an agent's
conversation elsewhere in this API (`/api/v1/sessions/{id}`), so sessions are
always work orders with `kind: "session"`.

Create one with `POST /api/v1/projects/{projectID}/features` and
`{"kind":"session"}`. A session that names no `agent_providers` and
`agent_models` runs on the [suggested agents](#suggested-agents-and-models)
(`409 no_agent_available` when none can take it, `503
model_catalog_unavailable` while the lead's models are not known; a session
never runs its reviewer, so a reviewer without known models gives way to the
lead). The title is
optional: a session without one is named
`Untitled session N`, numbered within the project. Creating a session starts
it: the coordinator writes its brief, records "Interactive session" as its
plan, which opens the session branch and draft pull request, and leaves the
run `waiting_for_user` with `wait_kind: "clarification"` and the reason
"Your turn." No agent turn runs yet. The response is the session in state
`implementing`. A session has neither a documented plan nor a reviewer.

```http
POST /api/v1/projects/prj_example/features/fea_example/messages
Idempotency-Key: user-selected-stable-key
Content-Type: application/json

{"message":"Fix the Icelandic wording on the front page."}
```

Each message starts one agent turn and returns `202` with the run. An
optional `attachments` names project files uploaded to
`/api/v1/attachments/{projectID}`; the message the agent reads names them
(see [Message attachments](#message-attachments)), and `400
invalid_attachments` answers one that is not there any more.

- **First message.** It starts the provider conversation with the session's
  instructions in front of the message, using the `session_opening` output
  contract. That turn's title renames an untitled session; a session the user
  renamed keeps its name.
- **Later messages.** They resume the same conversation as plain turns.
- **Uncommitted work.** The agent edits the working copy and does not commit
  unless asked.
- **Catching up with main.** When the default branch has moved past the
  session's working copy, the turn's instructions first ask the agent to merge
  it in, keeping uncommitted work. On conflicts the agent stops and works them
  out with the user.
- **Errors.**
  - `409 session_busy` while the agent is working.
  - `409 session_not_waiting` when the session cannot take a message.
  - `409 not_a_session` for a work order of another kind.

`POST .../finish` (with an `Idempotency-Key`) starts the finish turn. The agent
commits the remaining work as one commit, pushes it, and posts its
implementation summary on the pull request. Commits the user asked for earlier
are kept. The coordinator verifies the published commit and enters the merge
gate as for a work order without a reviewer, so validation, the merge policy,
and the merge gate identity's approval apply. A session where nothing has
happened yet cannot finish.

A message sent while the session waits at the merge gate takes it back to
chatting: the merge target is cleared, the session returns to `implementing`,
and the next Finish pins a new commit. Discarding a session is deleting the
work order.

`PATCH /api/v1/projects/{projectID}/features/{featureID}` with `{"title": ...}`
renames a work order or session.

### A session that fixes the preview

```http
POST /api/v1/projects/prj_example/preview-fix-session
Idempotency-Key: user-selected-stable-key
Content-Type: application/json

{"error":"port 5173 is already in use","commit_id":"4f2a9c1"}
```

"Fix with an agent" on a preview that fails, in one call. The coordinator
picks the [suggested agents](#suggested-agents-and-models), opens a session,
and sends its first message: the error, `commit_id` when given, and its own
preview rules (the same as the background setup's). It answers `201
{"feature_id": "fea_…"}`; the session is the user's to continue. `error` is
kept to its last 16 KiB; an optional `evidence` (the preview check's shape)
adds what each container did.

- A retry with the same `Idempotency-Key` answers `200` with the same session
  and sends nothing new.
- When the session cannot start or its first message cannot be sent, the
  session is removed, so none is left empty, and the error is the one
  starting or sending gives (`409 session_not_waiting`, say). A retry with
  that key after such a removal answers `409 idempotency_conflict`.
- Refusals: `400 idempotency_key_required`, `409 no_agent_available`, `503
  model_catalog_unavailable`, `409 project_toolchain_required`, `404
  project_not_found`, `503 sessions_unavailable` without real agents.

## Background preview setup

Reading a project's stack (`GET /api/v1/projects/{id}/toolchain`, and the
toolchain check before a work order is created) detects and saves the stack
when none is saved and detection is confident. A valid `.commitarium/stack.json`
in the repository (ADR-026) is read first and is exact; its `run` is saved too.

When a project has a stack but its repository has no compose file at the root,
the coordinator starts a **background work order**, "Set up the preview". It is
a quick change with automatic merge and `run_to_completion`. Feature responses
mark it `"background": true`; the desktop leaves it out of the user's lists.

- `POST /api/v1/projects/{id}/preview-setup` starts the setup on request. It
  answers `{"work_order": {...}}` with the running background work order.
  - `409 preview_has_compose` when the repository already has a compose file.
  - `503 preview_setup_unavailable` without real agents.
- `POST /api/v1/projects/{id}/preview-setup/failed` with `{"error": "..."}`
  is the user's "Set up preview" on a preview that fails: it starts a
  background "Fix the preview" with the error whatever the count, or the setup
  when the repository has no compose file, and answers like the setup. An
  optional `evidence` (the preview check's shape below: each container's
  state, exit code, health, and last log lines) goes into the fix's
  description.
- `POST /api/v1/projects/{id}/preview-failure` is the host's report of a main
  preview or deployment that failed to start: `error`, optional `evidence`,
  `commit_id`, and `target` (`canonical` or `deployment`). A repeat for the
  same project, target and commit is dropped. When the main preview
  (`canonical`) fails at the commit where the newest setup work merged, and no fix has started since, it starts a
  background "Fix the preview", at most two after the latest setup. It tells
  the project's assistant of the failure, with what each container did, and
  of the fix, or that the automatic fixes are used up, and wakes it; it
  answers `204`. A project whose assistant conversation was never started has
  nobody to tell.
- `GET /api/v1/host/projects` is for the host: per project, its `name`, when its work
  last merged (`last_merged_at`), its open sessions, and its newest work
  setting the preview up (`preview_work`, with its state).

Every such work order, and a project's "Set the project up", carries
`"preview_check": true` and merges only once a preview check of its exact
commit passed (ADR-028).

### Preview checks

When a `preview_check` work order reaches the merge gate, the coordinator
records a check of the exact commit and waits (`merge_gate`, "Commitarium is
checking that the app runs…"). The desktop runs it:

- `GET /api/v1/preview-checks/pending` lists the checks waiting for it,
  oldest first, as `{"checks": [...]}`.
- `POST /api/v1/preview-checks/{id}/claim` (empty body) marks one `running`
  and answers it. A check already running or finished is answered as it is.
- `POST /api/v1/preview-checks/{id}/complete` with
  `{"passed": bool, "evidence": {...}}` records the result and moves the work
  order on. A finished check is answered as it is, so a repeated completion
  changes nothing.
- `GET /api/v1/projects/{projectID}/features/{id}/preview-checks` lists a
  work order's checks, newest first.

A check is `{id, project_id, feature_id, run_id, commit_id, attempt, status,
evidence, created_at, updated_at, claimed_at, completed_at}`, with `status`
`pending`, `running`, `passed`, `failed`, or `expired` (replaced by a newer
attempt for the same commit). Its `evidence` is `{stage, reason, open, output,
services}`: `stage` is how far it got (`source`, `setup`, `build`, `start`,
`ready`), `open` the `service:port` it opened, `output` the end of the build
output, and each service `{service, state, exit_code, health, logs}` with its
last 60 log lines. Text is cut to its end: 16 KiB of output and of each log.

A pass goes on to isolated validation, when configured, and the merge by the
work order's policy; merging before it answers `409 merge_not_ready`. A
failure leaves the merge gate and hands the evidence to the same lead
conversation, at most three times; the run stays `running` meanwhile. After
that the run blocks with one plain reason ("The app's setup couldn't be made
to run. Here's what's failing: …"); Continue gives the lead one more try with
the user's guidance. The host runs the check: on a server always, on a
computer while the app is open. A check no host picks up within 15 minutes
(or does not finish within 45) blocks the run with "The check of the app's
setup didn't start. …"; a host that starts later still finishes it, and
Continue asks for a new attempt.

The setup asks the agent to name what the preview opens at the top level of
the compose file:

```yaml
x-commitarium-preview:
  service: frontend
  port: 5173
```

A stack without an open target uses it, or the compose file's only published
port, and the desktop saves it on the stack.

## The assistant

The assistant (ADR-022, ASSISTANT_PLAN.md) works in scopes: `commitarium`
for the top level, or a project ID. A scope holds many chats that share one
assistant (ADR-038). Each turn runs on the assistant's agent as a consultant
with a read-only checkout of the project's default branch, and returns the
`assistant_turn` result: its reply, proposed actions, its notes, an
optional `chat_title`, and, in a project's chat, an optional `overview`.

- A project's `overview` says what it does and what it offers other apps.
  Mayka keeps it from her turns in the project's chat (an empty one keeps
  it); a project her `create_app` or `plan_project` made starts with that
  card's description. Every chat's state lists each project with its
  overview, or its vision's first line when it has none
  (APP_OVERVIEW_PLAN.md).

- What belongs to the project is shared by its chats: the notes, the
  autopilot `goal`, the work the coordinator watches, the events the
  assistant has yet to hear, helpers, the idle look, the `launch`, and
  `developer`. Each chat keeps its own messages, actions, `queued` messages,
  `focus`, provider session, `failure`, and `sign_in`. A conversation answer
  is a chat with its project's state, and names the chat in `chat` and
  `title`.
- `GET /api/v1/assistant/chat-search?q=` answers `{"matches": [{"scope",
  "chat", "title", "snippet", "message_id", "at"}]}`: up to 30 open chats,
  across every scope, whose user or assistant messages hold all the words, or
  whose title does, the latest first.
- `GET .../{scope}/chats` answers `{"chats": [{"id", "scope", "title",
  "status", "archived", "used_at", "created_at", "updated_at"}]}`, the most
  recently used first (`used_at` is when the user last wrote in it); open
  chats only, unless `?archived=true`. `POST .../{scope}/chats` with an
  optional `{"title"}` starts a chat and answers `201` with it as a
  conversation; without a title, the chat is named after its first message.
  A scope's first chat is `main`; the others are `chat_` and 16 hex digits.
  `PATCH .../{scope}/chats/{chat}` with `{"title"}` (1 to 80 characters)
  renames it. `POST .../{scope}/chats/{chat}/archive` archives it: it leaves
  the list, keeps its history, finishes a turn it runs, and no longer
  receives events. `POST .../restore` puts it back, as does writing in it.
  Each answers the chat. `DELETE` removes it and its history for good (`409`
  while its turn runs). `404 not_found` for a chat the scope does not have.
- `GET .../{scope}/chats/{chat}` answers the chat as a conversation, and
  `POST .../{scope}/chats/{chat}/messages`, `.../retry`, `PUT` and `DELETE
  .../focus`, `POST .../actions/{actionID}/approve` and `.../dismiss`, and
  `POST .../autopilot` work as the scope's routes below, in that chat. The
  scope's own routes act on its most recently used open chat, so a client
  that knows nothing of chats keeps working. An action's ID is unique across
  a scope's chats: the scope's approve and dismiss routes find its chat.
- Chats answer side by side: each runs its own turns, and a turn's
  instructions add a line for each other open chat that changed since this
  chat last answered. An event about a work order goes to the chat whose
  action created it, or else started it, a workspace's chat and Mayka's own
  chat included when its action named the project; one about work an autopilot goal drives,
  and the goal's own events, to the chat that started the goal; anything
  else to the project's most recently used chat, or, when the project has
  no open chat and is in a workspace, to the workspace's (W3). There each
  line names its project (`In “UI” (prj_ui): …`), and so do reports, wakes
  and idle looks for such a project. A project's chat in a workspace reads
  the workspace's notes and say in its state. A helper's questions and
  results go to the chat whose action started it.
- A scope's single conversation from before chats becomes its `main` chat
  on first read, named after its first message, with its messages and
  actions keeping their IDs.
- A chat named after its first message is a placeholder: while it has no
  other title, the turn asks the assistant for one, and the turn's
  `chat_title` (a few words saying what the chat is about) becomes the
  chat's title. The assistant names a chat once, and never one the user
  named, by `PATCH` or when starting it.
- The top level's chats are loose chats (ADR-038): they belong to no
  project, research, sketch, and explain, and propose only `create_app`,
  `plan_project`, and `research`. `POST .../commitarium/chats/{chat}/project`
  with an optional `{"name", "goal"}` makes one a project, in Developer
  mode: it creates the project as `plan_project` does, named `name` or else
  the chat's title, moves the chat into it, and begins its vision with
  `goal` (else the name), waking its assistant to plan it (see Plans). It answers `201` with the moved chat as a
  conversation of the new project. A moved chat keeps its messages, actions,
  and the events it had yet to hear, and is the project's `main` chat when
  it has none; its provider session stays behind, so its next turn starts a
  fresh one that reads the chat so far. The project's assistant hears the
  chat's transcript as planning starts, so it does not ask again what was
  said there. Once the top level's `main` chat moved, its next chats are
  `chat_` ones. It returns `409 developer_mode_required` without Developer
  mode, `400 name_required` when the chat has no title and no `name` is
  given, `409 assistant_busy` while the chat answers, and `404 not_found`
  for a chat the top level does not have.

- `GET /api/v1/assistant/settings` answers `{"agent", "model", "ask_before",
  "max_effort", "max_running", "updated_at"}`; without saved settings, an empty agent and model (ADR-027:
  the user chooses them). `ask_before` lists the models the model guide says
  need approval: its `premium` models and the unrated models connected agents
  offer. An assistant that had answered before keeps the default it had then
  (the first agent on its provider's first model), saved once. `PUT` saves
  the agent and model; `ask_before` is ignored, and tiers are set through the
  model guide. Families saved before the guide are migrated into its
  overrides once, when the agents' models are known: a marked model becomes
  `premium`, an unmarked default (`fable`, `astra`) becomes `frontier`.
  `max_effort` (`low`, `medium`, `high`, `xhigh`, `max`, or `ultra`; default
  `high`) is the highest reasoning effort the assistant may choose (ADR-031):
  applying an assistant action with a higher effort returns
  `400 effort_above_ceiling`. The user's own Starts are not limited.
  `max_running` (1 to 12; default 4) is the most of the assistant's work
  orders that are planned, implemented, or reviewed at once in a project
  (ADR-036). Autopilot queues a start beyond it, with a note in the
  conversation, and starts it once one of them waits to merge or ends; a
  value outside the range returns `400 invalid_assistant_request`. The user's own Starts are not
  limited.
- Until it can answer, sending a message returns `409 no_agents` (no agent
  exists yet) or `409 assistant_not_set_up` (none is chosen for it, or the
  chosen one is gone), each with a plain message for the user. Work
  Commitarium starts by itself (writing a vision, clarifying a work order
  without agents, setting a project or its preview up) runs on the
  assistant's agent and model and answers the same codes.
- The assistant chooses each work order's agents and models in its actions
  (ADR-027); its state lists every agent with its provider, the models it
  offers, and its usage left and reset times (or that it is not connected or
  at its limit). A `create_work_order` or `start_work_order` that names some
  but not all of them returns `400 agents_not_chosen`; one the coordinator
  refuses at Start returns the Start's code. When autopilot's action is
  refused, the assistant hears why and may choose again, at most twice in a
  row.
- `GET /api/v1/assistant/conversations/{scope}` answers `{"scope", "chat",
  "title", "status": "idle"|"running", "agent", "model", "messages",
  "actions", "notes", "goal"}`. A
  message's `role` is `user`, `assistant`, or `event` (an outcome from
  Commitarium, or something that happened in the project's work). A finished
  turn is folded in on read. Every 20 seconds the coordinator compares each
  project's work with what it last saw and notes changes as `event` messages;
  a failure, a blocker, a merge approval, or a question for the user also
  starts a turn, one at a time (ADR-023). A merge, or a work order back in
  Ready, starts one only where the assistant drives the work (an autopilot
  goal, or `builds`); elsewhere it stays an event line and is not repeated
  to the assistant on the user's next message (ADR-035).
- `POST .../{scope}/messages` with `{"message", "developer_mode",
  "attachments"}` and an `Idempotency-Key` starts a turn. While one runs, the
  message is queued in the conversation's `queued` and starts the next turn,
  with any events that waited, as soon as the current one ends.
  `developer_mode` (optional) says whether the desktop shows Developer mode;
  without it, a new app the top-level assistant plans stays self-contained
  (ADR-035). `attachments` (optional, at most 10) names files uploaded to
  `/api/v1/attachments/{scope}`; the message may then be empty. The message
  records them as `attachments`, and its turn receives them (see
  [Message attachments](#message-attachments)). `400 invalid_assistant_request` when one
  is not there any more. `viewing` (optional) is the ID of the project on the
  user's screen as they send it (MAYKA_EVERYWHERE_PLAN.md, E-D3). Only Mayka's
  own chat (`commitarium`, chat `mayka`) reads it: that turn is told which
  project the user is looking at and sees it in full; it is not kept. Any
  other chat ignores it, and so does her own when it names no project (one
  deleted while on screen): the message is sent all the same.
- While a turn runs, the conversation's `activity` is `{"label", "detail",
  "started_at", "retry"}`: the assistant's latest step, read from its
  worker's activity stream and put in plain words (`label`, such as
  "Searching the repository"), what it looked at (`detail`: a path, a
  command, or a search, redacted; the desktop shows it in Developer mode
  only), when the turn started (`turn_started_at` too), and which automatic
  retry runs, if any. It is kept in memory only and is absent once the turn
  ends.
- A turn that ends without a reply runs again by itself, at most twice
  (ADR-032): a reply Commitarium could not accept (an invalid structured
  result, such as too many actions) runs again at once with the reason
  handed back; a worker that could not be reached, restarted, or whose
  provider service failed runs again after 5 s, then 30 s. Meanwhile the
  conversation stays `running`. Once the retries run out, an `event` line
  says plainly what happened and `failure` is `{"message_id", "detail"}`
  (`detail` is the exact reason, for Developer mode). `POST
  .../{scope}/retry` (empty body) runs that turn again and answers `202`
  with the conversation; `409 nothing_to_retry` when no turn failed,
  `409 assistant_busy` while one runs. A usage limit is not retried.
- `PUT .../{scope}/focus` with `{"kind": "work_order"|"vision"|"stack",
  "work_order_id", "label"}` opens a project's conversation on an item: the
  assistant's turns name it and how to carry it through, and the
  conversation's `focus` echoes it for the chip above the composer. `DELETE`
  clears it. The top level has no focus.
- A turn whose agent's login failed is kept, not dropped: the conversation's
  `sign_in` is `{"agent", "since", "needs_user", "retries", "retry_at"}`. It
  tries again by itself (30 s, 2 min, 5 min), then `needs_user` is set and the
  agent marked as needing a sign-in; the kept turn runs again once the agent
  works (a sign-in, any turn on it that works, the coordinator's own try) or
  the user picks another agent. Events and new messages ride along with it.
  A new app's launch whose vision writer stopped without a vision wakes the
  assistant to write it again (`write_vision`), at most every ten minutes.
- Helpers (ADR-035): `write_vision`, `write_brief`, `design_stack`, and
  `research` run the vision writer, the brief writer, the stack designer,
  and a research helper on the assistant's agent in the background. The
  coordinator follows the helpers the assistant started (not those the user
  starts elsewhere): a helper's question wakes the assistant, which answers
  with `answer_helper`; a brief or a stack comes back as an `accept_brief` or
  `apply_stack` card; research's findings come back as an event. A helper
  that stops on its agent's login waits on the agents' sign-in record, and
  the assistant is woken to start it again once the agent works.
- `PUT .../{scope}/notes` with `{"notes"}` replaces the notes with the user's
  edit.
- An action is `{"id", "type": "create_work_order"|"start_work_order"|
  "change_models"|"add_vision_item"|"start_autopilot"|"drop_goal_item"|"continue_work_order"|
  "recover_work_order"|"approve_packages"|"decline_packages"|"close_work_order"|"merge_work_order"|"create_app"|"set_up_preview"|"write_vision"|"set_up_stack"|
  "answer_helper"|"write_brief"|"accept_brief"|"design_stack"|"apply_stack"|"research"|
  "plan_project"|"update_plan"|"build_plan"|"set_say"|"create_workspace"|"move_project"|
  "delete_workspace", "priority", "reason",
  "title", "description", "vision_item_id",
  "steps", "lead_agent", "lead_model", "reviewer_agent",
  "reviewer_model", "work_order_id", "when", "how", "guidance", "after", "helper", "brief",
  "app_brief", "assumptions", "plan_id", "plan_document", "plan_items", "decisions",
  "open_questions", "plan_uses", "stack_presets", "frameworks", "take", "asked", "level", "words", "workspace_id", "project_ids", "status", "premium",
  "result", "auto_tried", "left_for_user", "left_reason", "queued", "withdrawn", "on_users_no"}`.
  `take` is the assistant's choice for each action (ADR-041): `true` takes
  it, and the coordinator applies it right after the turn through the same
  approval as the user's, unless a hard limit stops it; `false` asks for it,
  a card the user approves. `answer_helper`, `research`, `delegate`,
  `revise`, `update_plan`, `set_say` and
  `drop_goal_item` are always taken; the server's cards
  (`deploy_app`, the apps page's, `add_domain`, `install_authentik`,
  `set_app_access`, `set_homelab`) never are, the user's app applying the
  `asked` ones; an active goal's actions on its items are taken. The hard
  limits, whatever the say: a premium model; a work order the user created
  by hand and did not hand over with a goal, unless `asked` (the user asked
  for that action in the chat; an `asked` action that applies hands the work
  order to the assistant, which drives it as its own from then on);
  closing a work order the user created, even one a goal handed over,
  unless `asked` or the goal replaces it once its recovery ran out;
  `create_app`,
  `plan_project`; `build_plan` and `start_autopilot` unless `asked` (work
  is only the user's to hand); `merge_work_order` and `back_to_ready` on
  work that is not handed to her (a work order that merges by itself, or
  one her goal hands her) unless `asked`; and the loop bounds (16 running work orders, eight
  automatic continues per work order, two refusal wakes in a row). A taken
  action a hard limit stops stays a card with `left_for_user` and
  `left_reason`, the reason in plain words. `set_say` records how the
  user likes the assistant to work in the project, in its own `words` (at
  most 2000 bytes), which replace the ones kept, answered as the conversation's
  `say: {"words", "updated_at"}`. In a workspace's chat, `set_say` with
  `project_id` sets that project's say, and without it the workspace's, as
  `PUT /api/v1/groups/{id}/say` does. The say has no level (ADR-044).
  `create_work_order` may carry `finish`: with `asked`, or for an item of
  the active goal, the work order runs to completion and merges once its
  gates pass; without, it keeps the project's policies and `finish` is
  dropped. `start_autopilot` with `priority` (a level, or `-1` for the whole
  vision) hands her those open items as a goal: taken with `asked`, a card
  otherwise. `drop_goal_item` drops `vision_item_id`
  from the active goal, with `reason` why the user skips it: it moves to the
  goal's `dropped` and no longer counts, so the goal finishes once the rest
  is done (`400` without an active goal or when the item is not one of its).
  `approve_packages` and `decline_packages` (`work_order_id`) answer the
  system packages the work order's lead asked for (the environment request
  its newest run waits on now, and no other), through the same approval and rejection as the user's buttons:
  approved, the host installs them and resumes the lead; declined, the lead
  is resumed without them and told who declined and the action's `reason`.
  `approve_packages` is the assistant's to take only for work that is hers
  to finish or with `asked`; otherwise it stays a card with `left_for_user`.
  A request whose install failed she approves again once; her next try at
  the same request answers `409 left_for_user` and waits for the user,
  unless the user asked for it.
  A request already being installed answers as applied; one with nothing
  waiting answers `409 no_package_request`. The assistant's state shows a
  run that waits on a request as that, with its packages, the lead's reason
  and how it stands, and the watcher wakes her when installing failed.
  `withdraw_card` is an action the assistant takes but that is never
  stored as an action of its own: it takes back a card of the assistant's
  that still waits for the user, named by `card_id`, with `reason` why (the
  user said no, the work was done another way, the direction changed). It
  is applied at once: the named card becomes `dismissed` with
  `withdrawn: true` and the reason as its `result`, and `on_users_no` when
  the action said `user_said_no`, which keeps the card's work from being
  offered again (`user_said_no` counts only in a turn the user's own
  message started). It reaches the cards of the chat the turn runs in and of
  the other chats that chat acts in: a project's chat the project's other
  chats, a workspace's chat its own and its projects' chats, the
  assistant's own chat every chat; a loose top-level chat only itself. The
  card is changed under its own chat's lock, so approving or dismissing it
  afterwards answers `409`. Only a card that waits for the user goes: one
  already settled, queued, being applied, or being approved by the user
  this moment is refused, and the assistant hears why. Each turn tells the assistant every card that still waits in
  its chat, however old, and those of the other chats it reaches, with
  their IDs. The coordinator settles one kind of card by itself: a waiting
  `create_work_order` whose `vision_item_id` already has an unfinished work
  order by another route (the plan links one, or another card of the
  project made one) becomes `applied` with `settled: true`. A merged or
  closed work order leaves its item free for a follow-up, a card left for
  the user is theirs to decide, and nothing is matched by title or expired
  by age. `write_vision` has the vision written, or
  the one there is rewritten, on the assistant's agent from `description`;
  `set_up_stack` detects the stack of the code, or sets the project up on the
  stack its vision recommends (`409 stack_unknown` without either).
  `write_brief` has the brief writer write a Draft's brief from
  `description` (`409 feature_not_draft`, `409 brief_writer_busy`); a
  `create_work_order` with `brief` creates the work order as a Draft and does
  the same. `design_stack` has the stack designer suggest a stack from
  `description`, or check the stack of a repository with code (`409
  stack_exists` once one is configured). `accept_brief` and `apply_stack` are
  proposed by Commitarium from a helper's result (`helper` names it) and
  accept the brief (the work order becomes Ready) or apply the stack.
  `answer_helper` sends `guidance` to the helper `helper` names (`404
  helper_not_found` for one the assistant did not start). `research` looks
  `description` up on the web in a read-only attempt with no repository,
  named by `title`; it runs at the top level too. In a project's chat its
  findings are kept with that project; in a workspace's chat or Mayka's own
  it may name a project the chat reaches in `project_id`, which then keeps
  them, and research that names none is kept by its chat alone.
  `answer_helper` and
  `research` change nothing in the project, so they are always taken. `after`,
  on a create or start, names a work order ID or another action's title it
  follows: autopilot holds it (`queued`) until that work has merged.
  `builds_on`, on a create or start, lists the work in the same project it
  builds on, by work order ID or another action's title; autopilot holds it
  until all of them have merged. Once applied, the work order keeps them
  (with an `after` in its own project), and the work order list answers them
  as work order IDs in `builds_on`, for the Work graph (TECH_TREE_PLAN.md,
  T1). `recover_work_order` recovers the work order's
  newest run when it waits on a blocker, the way `how` names (ADR-032):
  `recheck`, `continue` (with `guidance` for its agents), `message` (`guidance`
  is a message to the lead, queued as an intervention), `fresh_conversation`
  (with `guidance`), or `back_to_ready`. `continue_work_order` is the same with
  `how: continue`. The coordinator refuses, with `409 recovery_refused` and a
  reason, a `how` already tried on the same failure (the blocker's
  fingerprint), or any recovery once that failure has had four or the run
  eight; `409 recovery_not_allowed` when the run is not waiting on a blocker.
  Autopilot recovers a work order at most eight times across its blockers and
  always leaves `back_to_ready` to the user. `close_work_order` closes the work order (see Closing a work
  order). `create_app` is the top level's (`commitarium`) only action besides
  `research`: approving it creates a project as an app named by `title`,
  saves `app_brief` (everything the assistant gathered) as the new app's
  assistant notes, launches it, and has the vision written from
  `description`, `app_brief`, and `assumptions` (what the assistant guessed,
  listed on the card); the action's `project_id` names the new project.
  `plan_project`, the top level's other action, creates a project like New
  project does, named by `title`, moves the chat that proposed it into the
  project with the applied card (as "Make it a project" does, above), saves
  `app_brief` as its assistant's notes, and begins its vision with
  `description` as its goal, waking its assistant to plan it there (see
  Plans); the approval answers the moved chat. It returns `409 assistant_busy` while that chat answers, and it is
  refused with `409 developer_mode_required` unless the conversation's
  `developer` is set by a message's `developer_mode`. Any other action
  there, or `create_app` or `plan_project` in a project, returns
  `409 action_needs_project`. When a `create_app` or `plan_project` was
  created but what follows failed (the chat moving in, the app's start, or
  the planning), the approval still answers `200` with the conversation that
  holds the applied card, whose `start_failed` says why; approving that card
  again, where it now is, finishes those steps on the same project without
  creating another or moving the chat again, and clears `start_failed`.
  `update_plan` writes a plan the project keeps (ADR-043), in one step and
  in an ordinary turn: there is no planning turn and no plan to open first.
  Without a `plan_id` it writes a new plan, which needs `plan_document` (the
  written plan, markdown) and `plan_items` (`[{"priority", "title",
  "description", "items": [{"title", "description"}]}]`, its slices); with
  one it revises that plan, where an empty `title`, `description` (the
  goal), `plan_document`, `plan_items` and stack keep what the plan has, and
  `decisions`, `open_questions` and `plan_uses` (the research and files it
  drew on, by name) replace its lists: at most 40 decisions, 20 open
  questions and 30 uses, checked as the turn is read and again where the
  plan is kept. It is proposed only in Developer
  mode, in a project's own chat or, naming the project in `project_id`, in
  a workspace's chat or Mayka's own; changing nothing else in the project,
  it is always taken; applied, its `plan_id` is the plan's, which her act
  tool's answer names. `build_plan` builds the plan its
  `plan_id` names with autopilot, as Build it does: at once when the
  user's message asked for it (`asked`), a card otherwise. It always builds one
  plan it can name: proposed with no `plan_id`, it is for the plan an
  `update_plan` of the same reply writes for the same project, and takes
  that plan's ID at once when the plan is written already (by her tool,
  during the turn) or else once it is; with no such `update_plan` it is
  refused, and when that plan is not written (the `update_plan` failed or
  was dismissed) the card is dismissed. Approving a card that still names no
  plan answers `409 plan_not_built` and builds nothing. One card waits per
  plan: a newer card replaces the older one for the same plan only. A card
  whose plan was built some other way, or deleted, settles. A stored `start_planning` card, from when plans
  were opened in a chat, settles without doing anything. `premium` lists its models that need approval (`ask_before`);
  `auto_tried` marks one the coordinator took over to apply.
- `POST .../{scope}/actions/{actionID}/approve` with `{"start", "confirm_premium"}`
  runs it through the same paths as the app's own buttons and records the
  outcome. On a create or start, `lead_agent`, `lead_model`, `reviewer_agent`,
  and `reviewer_model` replace the card's choice, checked like any other
  (ADR-027). Create and start actions may also carry `lead_plan_model`,
  `lead_plan_effort`, `lead_effort`, `reviewer_plan_model`,
  `reviewer_plan_effort`, and `reviewer_effort`, applied and checked as a
  Start's `phase_choices`; a planning model counts toward `premium`.
  `409 premium_approval_required` without `confirm_premium` for a
  premium action; `409 action_not_pending` once resolved. The coordinator's
  own approval of a taken action answers `409 left_for_user` with the
  reason when a hard limit stops it.
  In a workspace's chat (`grp_…`; ONE_MAYKA_PLAN.md W2) every action on a
  project carries `project_id`, one of the workspace's projects, and is
  applied on that project exactly as its own chat's card would be: its hard
  limits, queues, safety cap and apply lock. `409 not_in_workspace` when it
  names none or a project outside the workspace (one moved out since);
  `409 action_needs_project` for a goal (`start_autopilot`,
  `drop_goal_item`), which stays in a project's own chat.
  Research, `answer_helper`, `revise`, a `delegate` that does not test an
  app, and the server's cards name none; `create_app` and `plan_project`
  make the new project inside the workspace, and the chat stays there. In a
  project's own chat `project_id` is empty or names that project.
  Mayka's own chat (`commitarium`, chat `mayka`; MAYKA_EVERYWHERE_PLAN.md)
  acts the same way over every project: an action on a project carries its
  `project_id` and is applied on it as its own chat's card would be, and the
  work's events come back to her own chat. `409 action_needs_project` when
  it names none or a project that does not exist, and for a goal.
  `set_say` there always names a project. The other chats at the top
  level carry no `project_id`.
  Workspace cards (WORKSPACE_ACTIONS_PLAN.md) always wait for the user's
  approval, also when `asked`. `create_workspace` creates a workspace named
  `title` and moves `project_ids` into it; from a project's chat that
  project joins too and the chat stays, and from the top level the chat
  moves into the new workspace, whose ID the card then carries in
  `workspace_id`. `move_project` moves `project_ids` into `workspace_id`,
  or out of their workspace when it is empty; a project's chat moves only
  itself, and a workspace's chat moves projects into or out of itself.
  `delete_workspace` deletes `workspace_id` (empty in its own chat) as
  `DELETE /api/v1/groups/{id}` does; from the workspace's own chat the chat
  goes with it, so the approval answers `{"deleted_workspace", "result"}`
  instead of the conversation. A project's chat whose project is in a
  workspace may propose `create_app` and `plan_project`: the new project
  joins that workspace and the chat stays. `409 action_not_here` when a card
  does not fit its chat: workspaces do not nest, a project's chat names
  another project, a workspace's chat names another workspace or a project
  it does not hold, or a project outside any workspace proposes a new app.
- `POST .../{scope}/actions/{actionID}/dismiss` dismisses it.
- `POST .../{scope}/autopilot` with `{"level"}` turns autopilot on for the open
  items of that vision priority (ADR-023); the user's approval of a
  `start_autopilot` card does the same, the coordinator's never (ADR-041).
  `goal` is then `{"title", "level", "items": [{"id", "label",
  "title", "work_order_id", "done"}], "dropped": [{"id", "label", "title",
  "reason"}], "status": "active"|"done"|"stopped",
  "started_at", "ended_at", "chat"}`, where `chat` started it. While it is
  active, the coordinator approves the assistant's create, start, change-models, and continue actions for the goal's
  items as the user would (with a new work order started, one per item, and at
  most two continues per work order), and closes duplicates it created itself,
  except premium ones, and
  closes the goal when every item is done. While one is on, the priority's
  open items join it; `400` when the priority has nothing left. `DELETE .../{scope}/autopilot`
  stops it. `GET /api/v1/assistant/autopilot` answers `{"goals": {projectID:
  goal}, "launches": {projectID: stage}}` for every project with autopilot on
  and every app still being launched.
- `POST .../{scope}/launch` (empty body) launches a new app (ADR-024): once
  its vision is written, the coordinator sets up the stack it recommends and,
  when the setup merges, moves the launch to building and hands the
  assistant the whole vision as a goal, unless one is on. Build it with
  `autopilot` (`POST .../vision/plans/{planID}/build`) and `build_plan` hand
  her the plan's slices as a goal, added to the goal that is on, and launch
  the project. `POST .../{scope}/autopilot` on a project whose goal is on
  adds the priority's open items to it. The
  conversation's `launch` is `{"stage": "vision"|"setup"|"building",
  "started_at"}`.
- Wakes say what happened and how things stand, never what to do
  (ADR-041). What a project still lacks to run (a vision, a stack, open
  vision items with nothing running or queued, work orders nobody starts, an
  app's preview) is in the assistant's state as plain facts, at every level.
  While a goal is on in the project (ADR-044), cards the user dismissed
  before it started no longer stand (the conversation keeps when as
  `builds_since`), a work order the user creates
  by hand wakes it as news that stays the user's, merges and work back in
  Ready wake it as news, and the idle look wakes it once when nothing runs,
  nothing waits on the user (no card, no queued start), no chat is busy, its
  agent is not at its usage limit, and the goal still has open items
  (leaving out those it dropped). The idle look tells the same again
  only after something changed: it keeps a fingerprint of the open items,
  every work order's state and the preview's last failure in the project's
  shared state (`idle_look`). A taken action the coordinator could not apply
  wakes it with the reason, at most twice in a row.

`merge_work_order` merges the work order's newest run when it waits at its merge gate, as
`POST /api/v1/runs/{id}/merge` does. Mayka may take it when the work order is handed to her, or when the user told her to
(`asked`); otherwise it waits as a card. Approving it answers `409 merge_not_ready` with plain words when
the work order is not waiting to be merged or cannot merge yet.

## Project vision

A project's vision (ADR-020) is a statement and a prioritized plan. Items nest
at most three levels, have stable IDs, and are numbered by position (P0.2.1).
Only an item without sub-items starts a work order.

- `GET /api/v1/projects/{id}/vision` answers the vision:
  `{"project_id", "plan", "source": "assistant"|"user"|"repository", "revision", "updated_at"}`.
  The plan is `{"statement", "priorities": [{"level", "items": [{"id", "title",
  "description", "items", "feature_id", "done"}]}], "confidence", "guesses"}`.
  `done` marks an item without sub-items that the project already delivers.
  For a repository without code, the plan also has the recommended
  `"stack": {"presets": ["node-lts"], "frameworks": "React with Vite", "reason"}`,
  naming runtime presets from `GET /api/v1/toolchain-presets`.
  `404 vision_not_found` until one is written. A project without a vision
  whose repository has a valid `.commitarium/vision.json` (ADR-026) gets that
  plan on first read, with source `repository`.
- `PUT /api/v1/projects/{id}/vision` with `{"plan", "expected_revision"}` saves
  the user's edit. `409 vision_conflict` when the vision changed meanwhile;
  `400 invalid_vision` for an invalid plan.
- `POST /api/v1/projects/{id}/vision/assistant` with
  `{"mode": "describe"|"converse", "message"}` and an `Idempotency-Key` starts
  the assistant on the project's lead agent and model (`agent` and `model`
  override them). `describe` writes the vision at once and lists its guesses;
  `converse` asks questions first. Answers a conversation:
  `{"id", "mode", "status": "running"|"waiting_for_user"|"written"|"failed",
  "messages": [{"role", "text", "occurred_at"}], ...}`.
  The assistant inspects a read-only checkout of the default branch, removed
  when the conversation ends. `503 vision_unavailable` without real agents.
- `GET /api/v1/projects/{id}/vision/assistant` answers the project's most
  recent conversation that is still `running` or `waiting_for_user`, or
  `404 vision_not_found`.
- `GET /api/v1/projects/{id}/vision/assistant/{sessionID}` follows it. When the
  assistant proposes, the vision is saved with source `assistant`, keeping the
  work orders of items it kept by ID, and the status becomes `written`.
- `POST /api/v1/projects/{id}/vision/assistant/{sessionID}/messages` with
  `{"message"}` and an `Idempotency-Key` answers the assistant.
  `409 vision_assistant_busy` unless it is `waiting_for_user`.
- `POST /api/v1/projects/{id}/vision/items/{itemID}/work-order` creates the
  draft work order for an item without sub-items, links it, and answers
  `201 {"work_order", "vision"}`. An item that already has one answers it with
  `200`. `409 vision_item_not_startable` for a group, a done item, or an unknown item.
- `POST /api/v1/projects/{id}/vision/items` with `{"priority", "title",
  "description", "work_order_id"}` adds a top-level item to that priority
  (creating the priority), optionally linking a work order done outside the
  plan, and answers `201 {"vision", "item_id"}`. The Vision page lists every
  unlinked work order and session as Other work.

### Plans

A plan is something the assistant makes and the project keeps (ADR-043).
There is no planning mode and no open plan: she and the user talk the work
through in an ordinary chat, and writing the plan is one optional step of
it. A project keeps any number of plans; one that is not built blocks
nothing and changes nothing else, the vision included. The vision gets a
plan's items only when the plan is built.

The vision carries what the project keeps: `"plans": [plan]` and
`"research": [{"title", "findings", "sources", "added_at"}]`. A plan is
`{"id", "title", "status": "not_started"|"built", "stale", "goal",
"document", "document_path", "decisions", "open_questions", "stack",
"items": [{"priority", "title", "description", "items"}], "uses",
"slices", "written_at", "updated_at", "built_at"}`. `stale` is worked out
as it is read: an unbuilt plan is stale when a work order merged after the
plan was last written; it is a prompt to check the plan, and holds nothing
back. `uses` names the research and files the plan drew on. `slices` are
the IDs of the vision items a built plan became. `document_path` is where
its document is committed (`docs/plans/<title>.md`); it is set when the
plan is written, and stays through revisions and building. Research belongs
to the project, not to a plan: findings are kept whenever the assistant's
research for the project finishes (the last 30, with the URLs after their
"Sources:"), planned or not, and deleting a plan removes only the plan.

- `GET /api/v1/projects/{id}/vision/plans` answers `{"plans", "research"}`,
  also for a project that has no vision yet (`GET .../vision` answers
  `404 vision_not_found` there, though plans and research are kept).
- `POST /api/v1/projects/{id}/vision/plans` with `{"title", "goal",
  "document", "items", "decisions", "open_questions", "stack", "uses"}`
  writes a new plan and answers `201` with it. `400 invalid_vision` without
  a document and items, for a stack without a known runtime preset, or past
  20 unbuilt plans.
- `PUT /api/v1/projects/{id}/vision/plans/{planID}` with the same body
  revises it: an empty `title`, `goal` and `document`, no `items` and no
  `stack` keep what the plan has; the lists replace those there are.
  `404 plan_not_found`; `409 plan_built` once it is built, a built plan
  being a record.
- `DELETE /api/v1/projects/{id}/vision/plans/{planID}` deletes a plan that
  is not built (`204`; `404 plan_not_found`, `409 plan_built`).
- `POST /api/v1/projects/{id}/vision/plans/{planID}/build` with
  `{"autopilot"}` is Build it, and answers the vision: the plan's items
  become vision items in priorities of their own, after the highest
  priority that still has an item to deliver (a priority whose items are all
  done or merged is used again, and P9 is the last), each naming the plan's
  `document_path`, and the plan is `built`. The first plan of a
  project whose vision has no items also gives the vision its goal and its
  open questions as `guesses`; a plan's `stack` becomes the vision's. With
  `autopilot`, the project is set to `builds` and launched, as a new app is.
  `404 plan_not_found`; `409 plan_built`; `400 invalid_vision` when the
  vision cannot take the items (a priority would hold too many, say), and
  nothing is built; `502 autopilot_not_started` when the plan was built
  into the vision but handing it to autopilot failed, so the plan stays
  `built` and autopilot is started again from the project.
- `POST /api/v1/projects/{id}/vision/begin` with `{"goal", "transcript",
  "chat"}` begins a new project: its vision is written with `goal` as its
  statement and no items (`400 invalid_vision` without a goal), and the
  project's assistant is woken in `chat` (else the project's most recently
  used chat) to plan it
  with the user toward its first plan, titled "Initial plan". An optional
  `transcript`, the chat the project grew from, is quoted to her. A project
  that already has a vision is answered as is, and no one is woken.

## Project documents

Files attached to a project: specs, API docs, sample exports,
at most 30 of at most 5 MB each. They are stored with the project in the
coordinator, never committed, and copied into every managed checkout of its
repository under `.commitarium/documents/` (ignored by git there) once the
checkout is ready, so the assistant, its helpers, and the agents read them.
The assistant's state lists them.

- `GET /api/v1/projects/{id}/documents` answers `{"documents": [{"name",
  "size", "added_at"}]}`.
- `POST /api/v1/projects/{id}/documents` with `{"name", "content_base64"}`
  adds one, replacing one of the same name: `201` with the document.
  `400 invalid_document` for a name that is not a plain file name, or an
  empty or oversized file; `409 too_many_documents` past 30.
- `GET /api/v1/projects/{id}/documents/{name}` answers `{"name", "preview",
  "truncated"}`: the document's first 64 KB when it is text, for the
  app to show; `preview` is empty for any other file.
  `404 document_not_found` for a missing one.
- `DELETE /api/v1/projects/{id}/documents/{name}` removes one (`204`;
  `404 document_not_found`). Deleting the project removes them all.

### Bringing local changes in

The app prepares a patch of the commits on the user's computer that
Commitarium has not seen, and shows the user what leaves the computer. Once
confirmed, one call does the rest:

- `POST /api/v1/projects/{id}/bring-in` with `{"head_commit_id",
  "commits", "files": [...], "patch_base64", "chat"?}` stores the patch as
  the document `local-changes-<12>.patch`, then asks Mayka to create and
  start the work order titled exactly `Bring in local changes <12>`, where
  `<12>` is the first 12 characters of `head_commit_id`, with the patch
  attached and a brief to apply it onto the default branch and resolve any
  conflicts. She chooses its agents, models and efforts as for any work
  order (ADR-027). The app's Pull finds that title among the merged work
  orders to know the user's work is in. Mayka hears of it in `chat`, or the
  project's most recently used chat, starting the main chat when there is
  none.
- It answers `{"document", "work_order_id"?, "started", "chat", "message"}`:
  `202` when Mayka was asked, `200` once her work order exists. Her work
  order is found by the 12 characters in a title that starts `Bring in
  local changes `, as Pull finds it. A retry or a second click for the same
  `head_commit_id` gives the same document and does not ask her again
  within 10 minutes; once her work order exists it answers it, and
  `started` says whether it has left Draft and Ready. The coordinator never
  starts it: she may hold it back. A cancelled work order does not count,
  so the next click asks her again. The app records the changes as brought
  in only once `work_order_id` is present, so Bring in stays offered until
  then. Only the first 30 `files` are used, and the app sends no more than
  31. Patches of earlier bring-ins whose work orders all merged or were
  cancelled are removed from the documents first.
- `413 bring_in_too_large` when the patch is over 5 MB, in plain words;
  `400 invalid_bring_in` for a commit that is not hex of at least 12
  characters, `commits` below 1, or a patch that is empty or not base64;
  `503 assistant_unavailable` when Mayka could not be told (the patch is
  stored; the next try asks her); `409 too_many_documents`, pointing to the
  Documents page, when the project still holds 30 documents.

## Linked repository

A project can be linked to a repository on GitHub or another git host
(`PUT`, `GET`, `DELETE /api/v1/projects/{id}/linked-repository`). Both ways
are the user's to start.

- `POST /api/v1/projects/{id}/linked-repository/pull` answers `{"outcome",
  "commits", "local_branch", "told_mayka", "message"}`. `outcome` is
  `up_to_date`, `pulled` (main fast-forwarded), or `needs_merge`: main has
  commits of its own, so the linked repository's commits wait on
  `local_branch` (`linked/<branch>`). Then the coordinator asks Mayka itself,
  in the project's chat (starting it when there is none), to merge them in a
  work order, once for each head commit of the linked repository: a repeat
  Pull within 24 hours answers `told_mayka: true` without asking again, and
  its `message` says she was already asked and to ask her again if nothing
  happens. After 24 hours a pull asks again, in case the work order was
  cancelled or never opened. When she cannot be
  told, the pull still succeeds with `told_mayka: false` and a `message`
  that tells the user to ask her. `message` says what happened in plain
  words, for the app to show.
- `POST /api/v1/projects/{id}/linked-repository/push` with `{"branch"}`
  sends main to that branch there: `{"branch", "commits",
  "pull_request_url"?}`.

## Message attachments

Screenshots and files the user pastes, drops, or picks in a composer (the
assistant, an intervention, a session) are stored as their owner's
documents: a project's, a workspace's (owner `grp_…`, which must exist;
deleting the workspace removes them and what its helpers made), or, for the
top-level conversation, those of the owner `commitarium`, which has no
project. The top level keeps at most 30 as
well; its oldest makes room for a new one, since it has no page to remove
them from.

- `POST /api/v1/attachments/{owner}` with `{"name", "content_base64"}` stores
  one, never replacing another: a taken name gets a number before its
  extension (`screenshot-2026-10-28-1612-2.png`). `201` with the document,
  whose `name` the message then names. `400 invalid_document` for a name that
  is not a plain file name or an empty file, with "the file is larger than 5
  MB" past 5 MB; `409 too_many_documents` when a project holds 30.
- `GET /api/v1/attachments/{owner}/{name}` answers the file itself: an image
  (png, jpg, gif, webp) with its type, anything else as
  `application/octet-stream`, always `nosniff`. `404 document_not_found`.

A message names its files on a line of its own, `Attached, in your working
directory: .commitarium/documents/<name>, ...`, so whoever reads it finds
them. Before a turn that reads such a message, the coordinator copies the
files into the turn's working directory under `.commitarium/documents/` and
asks the worker to show it the images among them (`images` in the worker's
attempt request, at most 10 paths relative to the working directory): Claude
Code is told to read each with its Read tool, and Codex receives them as
`localImage` inputs. This covers the assistant's turns, interventions (in
the lead's or the reviewer's checkout), session messages, and a work order
the assistant creates with `attachments` on its `create_work_order` action:
its description, and so its goal and its lead's first prompt, names them, and
a brief written from the description keeps them.

## Setting a new project up

`POST /api/v1/projects/{id}/setup` with `{"presets": ["node-lts", "python"],
"frameworks": "React with Vite; FastAPI"}` sets up a project whose repository
has no code yet. It saves the stack from the runtime presets and starts the
visible quick change "Set the project up", with automatic merge: it scaffolds a
minimal app on the stack with a test runner and one test, and writes the
preview's compose file. It answers `201 {"work_order", "toolchain"}`, or `200`
with the setup already running.

- `400 invalid_stack` for no runtime, an unknown one, or two versions of a tool.
- `409 project_has_code` once the repository has code; its stack is set on the
  Stack page.
- `503 project_setup_unavailable` without real agents.

The background preview setup waits for a repository with code, so it never
starts on a new project's empty repository.

## Merging an approved revision

This endpoint and automatic merge execution are available in the opt-in
`real_agents` runtime, where runs have a managed Forgejo checkout and pull
request. The default deterministic simulation still ends at its scripted
approval result and does not simulate an external Forgejo merge.

Before a feature enters `ready_to_merge`, the coordinator records the exact
commit and pull request approved by both agents. With the default
`require_user_approval` run policy, the run then waits for this action:

```http
POST /api/v1/runs/run_opaque/merge
Idempotency-Key: merge-approved-revision-1
Content-Length: 0
```

The action does not accept a commit, branch, or PR from the caller. It reloads
the identities pinned by the workflow, requires the managed checkout to be
clean at that exact commit, and requires the Forgejo feature branch and PR head
to still match. When project validation is configured, it also requires the
current command list to have passed on that exact commit. An unconfigured
project skips that optional gate. It removes the managed PR's `WIP:` draft
marker and asks Forgejo to merge using the approved head SHA as a
compare-and-swap guard. A branch push racing with this request is therefore
rejected rather than merged.
The feature advances to `completed` and the run to `succeeded` only after the
merged PR and resulting merge commit are visible in Forgejo and recorded in
SQLite.

With `auto_after_gates`, the coordinator invokes this same operation as soon as
the verified lead green light is durable and the work order's turn in its
project's merge queue has come (ADR-036). Automatic mode has no weaker path or
different checks. A conflict or unavailable dependency records visible merge-
blocked activity and leaves the run waiting for user review.

Work orders that merge on their own merge one at a time per project, in the
order their gates passed. The queue is durable, so a restart keeps it. While
the first in line merges or brings main in, the others stay `waiting_for_user`
with `wait_kind` `merge_gate` and a reason that gives their place, for example
"Waiting to merge: 2nd in line. Work orders merge one at a time; …". When its
turn comes and main has moved, the work order brings main in as below, then
merges. A run leaves the line when it merges, blocks, pauses, or waits for the
user, and joins at the back when it reaches the gate again. Merges the user
approves (`require_user_approval`) do not wait in line.

When Forgejo refuses the merge (`405`/`409`) and the default branch has moved
past the work order's checkout, the lead brings main in instead (ADR-025). Its
`update` turn merges, never rebases, the default branch into the feature
branch, resolves conflicts, runs the tests, pushes, and posts a `## Base update`
audit comment. The run's reason is then "Main moved after this revision was
approved. The lead is merging main into the feature branch, …". The updated
commit must descend from the approved one and passes every gate again:
publication verification, a re-review of the merge and the lead's readiness
acknowledgement when the work order has a reviewer, validation of the new
commit when configured, and the merge itself. The merge route does this too:
for a work order behind main it returns `200` with the run, now `running`,
instead of `409 merge_not_ready`. Being overtaken while in line is normal and is not
counted: automatic merges stop after three failed updates per plan version,
where an update failed when its turn blocked before it reached the merge gate,
when the reviewer asked for changes to the merge, or when Forgejo still refused
it with main where the lead brought it in from. After that the run waits as a
blocker with the reason
"Main moved and the approved revision no longer merges cleanly. Continue
(optionally with guidance) …". `continue` on that blocker starts another update
with the guidance in the lead's instructions. A refused merge while the
work order is up to date with main, or a moved feature branch, keeps the plain
merge-blocked reason, and `continue` retries the merge. Sessions are not
updated this way; their next message catches up with main (ADR-019).

Retries and coordinator restarts reconcile before writing. In particular, if
Forgejo completed a merge but its HTTP response was lost, the next attempt
adopts the already-merged PR and records its merge commit instead of issuing a
second merge. `409 merge_not_ready` means the approved identity is absent or
changed; `503 merge_unavailable` means the unchanged approved revision cannot
currently be reached. A successful exact retry returns the already-succeeded
run.

## Continuing implementation

While a real lead session and its run are waiting and the feature remains
`implementing`, an ordinary message command starts exactly one more implementation
turn:

```http
POST /api/v1/sessions/run_opaque:lead/commands
Idempotency-Key: implementation-follow-up-1
Content-Type: application/json

{"type":"message","message":"The missing service is available now; preserve my local edit and rerun the focused tests."}
```

The same lead provider session and managed workspace are reused. The reviewer
session must still be present and waiting, the accepted goal must be unchanged,
planning history must still end in the lead's submitted plan, and publication of
that exact plan must be recorded. The coordinator read-only verifies the stored
repository and feature-branch identities, the exact open draft PR, and its exact
marked plan. It does not update Forgejo during this check.

The managed checkout does not need to be clean or remain at the original local
HEAD. Existing uncommitted changes and local commits descending from the planning
baseline may come from the previous lead turn or from the user and are preserved.
A missing checkout, wrong branch or remote, unrelated HEAD, moved Forgejo branch,
changed PR identity, or changed plan rejects the command without starting an
agent. User guidance that changes the accepted goal or agreed scope must be
reported by the lead rather than silently implemented.
Conflicting durable state returns `409 implementation_continuation_not_ready`;
an unavailable Forgejo returns `503 forgejo_unavailable`.

Each continuation has the next deterministic identity
`{lead-session-id}:implementation:N`. The database atomically stores the pending
command and visible `user_message`, rotates the attempt checkpoint, and marks the
run and session active only if the feature is still `implementing`. The resumed
lead is told to inspect Git state before changing anything, preserve manual edits,
avoid repeating completed work, and run relevant available tests. It uses the
same structured blocker or agent-owned commit, push, PR-summary, and
coordinator-verification path as the first implementation attempt.

An exact command retry does not re-verify or relaunch work. Recovery can adopt a
committed continuation admission and reattach to that exact numbered worker
attempt, mark its pending command applied once, and consume its event stream
without sending a second resume request. Missing, contradictory, unreachable, or
indeterminate worker state stops for user review.

There is no public implementation commit endpoint. The temporary
coordinator-owned version was removed because the assigned lead now uses its own
scoped Forgejo identity for commits, feature-branch pushes, and structured
pull-request updates. The worker credential is role-scoped and the structured
completion facts are stored with the terminal worker result; neither secret nor
GitHub access enters coordinator state. See
[ADR-009](adr/0009-let-agents-own-internal-forge-actions.md).

## Shared planning messages

`GET /api/v1/runs/{runID}/planning/messages` returns final authored planning
responses in their coordinator-assigned cross-session order:

```json
[
  {
    "id": "sev_lead_proposal",
    "plan_version": 1,
    "sequence": 1,
    "session_id": "run_opaque:lead",
    "agent_id": "codex-lead",
    "role": "lead",
    "type": "message",
    "text": "Proposed implementation plan...",
    "occurred_at": "2026-09-09T20:00:00Z"
  },
  {
    "id": "sev_reviewer_response",
    "plan_version": 1,
    "sequence": 2,
    "session_id": "run_opaque:reviewer",
    "agent_id": "codex-reviewer",
    "role": "reviewer",
    "type": "message",
    "text": "I require these changes...",
    "occurred_at": "2026-09-09T20:01:00Z"
  },
  {
    "id": "sev_final_plan",
    "plan_version": 1,
    "sequence": 3,
    "session_id": "run_opaque:lead",
    "agent_id": "codex-lead",
    "role": "lead",
    "type": "plan_submitted",
    "text": "Final agreed implementation plan...",
    "occurred_at": "2026-09-09T20:04:00Z"
  }
]
```

`plan_version` identifies which agreement cycle authored the message. Sequence
numbers remain monotonic across the whole run, so history and SSE cursors do not
restart when replanning begins. Orchestration reads only the current version;
clients may display all versions as one audit history or group them by version.

The planning record references the existing session event instead of copying
its text, so individual session history remains authoritative. The SSE variant
uses event name `planning_message`, replays durable history first, and accepts
the last planning message's `id` in `Last-Event-ID`. The normal per-session
streams continue to expose activity, commands, preambles, and terminal status.

A session response exposes its provider session ID as soon as the provider has
started, rather than only after completion. It also includes
`recovery_attempt`; completed sessions include their durable `outcome`,
`disposition`, and `summary`, which let orchestration replay completed
checkpoints without relaunching agents.

### Structured session activity

Session history and SSE keep the existing event envelope and event type. Every
event still contains `id`, monotonic per-session `sequence`, `type`, `text`, and
`occurred_at`. The `text` field remains a human-readable fallback for older
clients and for activity that a provider does not classify.

An `activity` event may additionally contain one structured `activity` object.
A user-visible agent preamble or completed provider reasoning summary uses
`kind: "narration"`:

```json
{
  "id": "sev_opaque",
  "sequence": 16,
  "type": "activity",
  "text": "I’ll inspect the current implementation, then run the focused tests.",
  "activity": {
    "kind": "narration"
  },
  "occurred_at": "2026-09-12T18:59:58Z"
}
```

Narration is presentation-safe text that the provider exposes to the user. For
Codex this is a completed `agentMessage` with phase `commentary`, or the
completed summary of a reasoning item. For Claude Code it is assistant text
emitted alongside a tool use. It never contains private chain-of-thought,
provider reasoning content, or raw incremental reasoning deltas. Turn-final
messages keep their existing `message` event type and are not duplicated as
narration. Intervention-only turns also keep their existing answer behavior.

A completed command is represented once, after its final execution facts are
known:

```json
{
  "id": "sev_opaque",
  "sequence": 17,
  "type": "activity",
  "text": "Codex ran command with exit code 0: pnpm test",
  "activity": {
    "kind": "command",
    "command": "pnpm test",
    "exit_code": 0,
    "duration_ms": 4213
  },
  "occurred_at": "2026-09-12T19:00:00Z"
}
```

`exit_code` and `duration_ms` are omitted when the provider protocol does not
report those facts. Command stdout and stderr are never included in session
events.

Each provider-reported file change is a separate event, including when one
provider item changed several files:

```json
{
  "id": "sev_opaque_2",
  "sequence": 18,
  "type": "activity",
  "text": "Codex modified README.md (+42/-8).",
  "activity": {
    "kind": "file_change",
    "op": "modified",
    "path": "README.md",
    "additions": 42,
    "deletions": 8
  },
  "occurred_at": "2026-09-12T19:00:04Z"
}
```

`op` is `created`, `modified`, `deleted`, or `renamed`. Paths are normalized
workspace-relative paths; a rename also includes `old_path`. Addition and
deletion counts are omitted when the provider supplies a file operation but
not reliable line-level data. Full diffs and file contents are not retained in
these events.

Codex App Server narration, command, and file-change items and Claude Code
assistant/tool records use this shared shape in clarification, planning,
implementation, and review sessions. Other observable provider actions retain
their existing unstructured `activity` event and `text`. Intervention-only
turns are instructed not to run commands or edit files; if they comply, their
answer has no command or file-change activity.

## Server-sent event streams

All stream endpoints first replay durable SQLite history and then deliver new
events live. An SSE `id` is the durable event ID. A reconnecting client can send
that value in `Last-Event-ID` to resume after it without gaps or duplicate
delivery.

Streams send keep-alive heartbeats, enforce write deadlines, and disconnect a
client whose bounded event buffer fills. The client can reconnect and recover
from durable history.

Internally, activity imported from a worker carries its worker attempt and
source sequence in SQLite. The coordinator stores that event and advances the
source checkpoint in the same transaction, then publishes it to this public
stream. This internal source identity does not change the public event shape;
it exists to prevent duplicate or skipped activity after a coordinator restart.
The internal single-attempt pump can reopen a worker stream from this
durable checkpoint and copy events until that connection ends. It then inspects
the worker's attempt state and treats an active or uncertain agent differently
from a completed one. The real-lead runtime uses that pump for every bounded
lead and reviewer turn implemented so far.

## Session commands

Commands use this JSON shape:

```json
{"type":"message","message":"Please use the simpler approach."}
```

Supported types are:

- `message`, requiring a non-empty `message`
- `pause`, requesting a pause at a safe worker boundary
- `continue`, continuing a paused session
- `stop`, requesting cooperative termination

In `real_agents` mode, only `message` is currently supported, and only when
the lead session is `waiting_for_user` during draft goal clarification or active
implementation. The coordinator records the command and
a `user_message` session event, switches the same run and session back to
`running`, and assigns a fresh worker attempt in one SQLite transaction. It
then asks the worker to resume the session's existing provider thread. The API
normally returns the new command as `pending`; it becomes `applied` after the
worker confirms that exact resume attempt. Retrying the same body with the same
idempotency key returns the existing command without another provider turn.
Once the goal has been accepted, new clarification messages are rejected until
the workflow reaches `implementing`; at that point a message means one bounded
implementation continuation and is subject to the published-plan and workspace
checks described above.

Control commands must omit `message`. Every command requires an
`Idempotency-Key` header. Forced termination is deliberately outside this
public coordinator API; the versioned internal worker API assigns it to the
worker supervisor for one exact execution attempt.

During recovery, `continue` also acts as approval for a paused recovery
assessment. Retrying the same approval key remains idempotent.

Pause, continue, stop, and messages sent while a turn is already running still
target only the in-process simulated sessions. Safe real-provider mid-turn
controls remain outside the current lead-conversation slice.

## Restart recovery

At coordinator startup, durable `running` runs are replayed from their stored
session results. A `run_to_completion` run waiting unpaused at
`phase_checkpoint` is also recovered so startup can retry the missing automatic
handoff. Other `waiting_for_user` runs are
recovered only when they still own an interrupted session. A stable
clarification, round-cap, blocker, merge-gate, or paused wait is not mistaken
for interrupted work.

For real-provider mode, recovery first checks whether the phase's required
result is already satisfied by durable worker, Git, Forgejo, artifact, and
checklist effects. This includes an interrupted lead, clarification follow-up,
initial planning, first-reviewer, later planning-discussion, initial
implementation, numbered implementation-continuation, implementation review,
corrective implementation, repeated review, or merge-readiness turn. A waiting
lead is not counted as concurrent active work while the reviewer is running.
If the durable result is sufficient, the coordinator records a
`recovery_assessment` and advances without starting an agent. If a result is
genuinely missing and policy or the user permits continuation, it resumes the
same conversation first. Only an explicitly unavailable resume admits one
fresh conversation with the durable goal, plan, workspace, attempt cursor, and
recent events. A user may choose that fresh path directly with `replace`.
Each admitted recovery successor receives its exact retry-stable Forgejo audit
marker and required heading in the recovery briefing. It must use that marker,
not one retained from an earlier physical attempt in the same provider
conversation. The coordinator verifies the same successor identity before it
advances the workflow.

Before any successor is admitted, the coordinator reattaches to the old
attempt or asks the worker to supersede it. Supersede succeeds only when the
worker can prove it owns no live or unfenced provider process. Contradictory or
unsafe state remains blocked for user control. A temporarily unreachable
worker is retried for a bounded window so a recreated container can reconnect
to the same provider conversation and exact attempt.

During the autonomous planning loop and agreed-plan publication, the run remains `running` across every
internal handoff. If the coordinator stops after one response is durable but
before the other agent starts, startup uses the ordered planning history to
continue with the correct agent and next numbered attempt. SQLite refuses that
handoff while any other session is actively working. If startup finds a durable
`plan_submitted` event, it reconciles the marked PR update before recording
publication. It then either returns to the user gate or starts implementation
from the run's immutable autonomy snapshot. A crash after Forgejo accepted the
update therefore does not duplicate the plan. Six complete planning rounds
(twelve messages) without a submission restore the user gate directly. These
cases never launch two agents concurrently.

In the simulated workflow, a resumed worker receives a concise recovery
briefing and must inspect before modifying anything. The briefing requires
reconciliation of conversation,
repository/worktree and Git state, interrupted tests or commands, workflow
phase, completed session activity, pending commands, and Forgejo plan/review
state. Durable external state is authoritative over conversational memory.

The worker publishes a durable `recovery_assessment` session event and pauses:

- `approval_required` changes the run to `waiting_for_user`; send a `continue`
  command to the paused session after reviewing its assessment.
- `automatic` continues only when the assessment is consistent.
- Both modes require user review for contradictory or missing state, uncertain
  command delivery or external effects, ambiguous partial work, preserved
  pre-restart pause intent, unavailable expected resources, or a goal/scope
  change.

In the simulated workflow, commands left `pending` by an interruption are not
replayed. The coordinator marks them rejected with an explicit message that
their delivery outcome is unknown, and the recovery assessment identifies the
ambiguity. A real-lead reply is instead tied to its own durable worker attempt;
recovery may mark it applied only after that exact attempt is found. A user may
reissue an uncertain rejected command under a new idempotency key after
inspection.

The simulated workers have no repository, worktree, test process, or Forgejo
pull request, so their assessment records those checks as not applicable. Each
agent keeps provider data, authentication, and its worker journal on private
persistent volumes while sharing only the managed workspace roots. Coordinator-process recovery covers the first implementation turn and
first implementation-review turn: it verifies durable state before admission,
reattaches to an admitted exact attempt, and re-verifies a terminal review
instead of posting another one. Provider resume after a worker-container restart
is implemented for cleanly running attempts with durable launch data.
Interrupted-command reconciliation remains intentionally manual, and recovery
assessment mirroring to Forgejo is not implemented yet.

Run `./scripts/test-compose-recovery.sh` for the repeatable isolated
container-level interruption test.

## Marketplace

Present when `COMMITARIUM_MARKETPLACE_URL` is set (MARKETPLACE_PLAN.md).

- `GET /api/v1/marketplace` answers `{"url", "account": null | {"username", "admin"}}`.
- `POST /api/v1/marketplace/sign-up` with `{"username", "email", "password"}`
  requests an account; `202` means it waits for the admin's approval. A taken
  name or address answers `409 marketplace_username_taken` /
  `marketplace_email_taken`.
- `POST /api/v1/marketplace/sign-in` with `{"username", "password"}` creates
  and stores an access token; the password is not kept. `401
  marketplace_invalid_credentials`, `403 marketplace_pending_approval`.
- `POST /api/v1/marketplace/sign-out` forgets the token (`204`).
- Admin only (`403 marketplace_not_admin` otherwise):
  `GET /api/v1/marketplace/pending-users` answers `{"users": [{"username",
  "email", "requested_at"}]}`; `POST
  /api/v1/marketplace/pending-users/{username}/approve` and `/decline`.

### Releasing an app

- `GET /api/v1/projects/{id}/release` answers `{"latest": null | {"version",
  "commit", "source_commit", "released_at", "released_by", "repository_url"},
  "unreleased"}`; `unreleased` is true when the default branch moved since the
  latest release, or it was never released.
- `POST /api/v1/projects/{id}/release` releases the default branch as the next
  `vN` and answers `201` with the version. The release commit carries the
  `.commitarium` folder (ADR-026) and is pushed as the marketplace `main`; the
  local branch is untouched. Errors: `409 release_not_an_app`,
  `release_stack_required`, `release_nothing_new`, `release_diverged` (the
  marketplace repository holds unrelated work), `release_secret_found` (a
  likely secret anywhere in the history; nothing is pushed),
  `401 marketplace_not_signed_in`.

### Browsing and installing apps

- `GET /api/v1/marketplace/apps` answers `{"apps": [{"owner", "name", "title",
  "version", "stars", "updated_at", "yours", "yours_project_id",
  "installed_project_id", "installed_version"}]}`: released apps (the
  `commitarium-app` topic with a `vN` tag). `yours` is an app released from
  a project of this Commitarium, named by `yours_project_id`; the account's
  own app released elsewhere installs like any other. `401 marketplace_not_signed_in` when signed out.
- `POST /api/v1/marketplace/apps/{owner}/{name}/install` fetches the latest
  release with its history, imports it as a new app project (stack and vision
  from `.commitarium`), records the install, and answers `201 {"project_id",
  "version"}`. `404 marketplace_app_not_found`.
- `GET /api/v1/marketplace/installs` answers `{"installs": [{"project_id",
  "owner", "name", "version", "installed_at"}]}`: where each installed app
  still on this machine came from. It needs no sign-in.
