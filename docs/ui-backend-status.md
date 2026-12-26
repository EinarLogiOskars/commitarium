# UI/backend implementation status

This document is the shared handoff board between Commitarium's backend and UI
work. It answers one practical question: **which backend behavior is stable
enough for the UI to use now?**

The detailed wire format remains documented in
[Coordinator API](coordinator-api.md). This page records readiness and expected
change, rather than repeating every request and response body.

## How to use this document

- **Settled — safe for UI work** means the behavior is implemented, tested,
  committed, and documented. The UI may depend on it.
- **In progress — avoid for now** means the backend is actively changing this
  area. Its data or routes may still move within the current slice.
- **Planned — do not depend on it yet** means the product direction is agreed,
  but the public backend capability does not exist yet.

An item moves to **Settled** only in the commit that finishes and documents it.
If a settled contract must change, it moves back to **In progress** before the
change is made. Backend commits that affect the UI must update this document.

To identify the exact backend boundary represented here, run
`git log -1 -- docs/ui-backend-status.md`. Status changes are committed together
with the implementation and public API documentation they describe.

## Settled — safe for UI work

### Internal service bootstrap

- `stack_up` and `stack_update` initialize Forgejo on a new persistent volume,
  disable public registration, and automatically provision the internal admin,
  Codex lead/reviewer, and Claude lead/reviewer identities with scoped token
  files.
- Before a selected project checkout is prepared, the coordinator idempotently
  gives those internal identities write access to that project's private
  Forgejo repository and reconciles its protected default-branch workflow.
  Agents retain feature-branch access, while one approval and the coordinator
  identity are required for a default-branch merge. A failure stops the work
  order before checkout creation.
- The same launcher path creates separate random coordinator-to-worker bearer
  tokens. No internal or Forgejo secret crosses Tauri IPC, and the UI does not
  need setup fields or commands for them.

### Agent logins

- The trusted Rust backend exposes one login per agent (ADR-016) through
  `list_profiles`, with real provider status checks for idle logins. Agents
  themselves are managed through the coordinator's `/api/v1/agents`.
- The settled login commands are `begin_login`, `submit_login_code`,
  `submit_api_key`, `cancel_login`, `verify_profile`, and
  `disconnect_profile`. Exact args, result shapes, and status values are in
  `desktop-ipc.md`.
- `login_progress` emits structured messages, trusted browser URLs, and Codex
  device codes. Raw provider output and credentials are never emitted.
- Subscription and API-key setup both write only to the agent's private
  provider-state volume, which its worker uses for lead and reviewer work.
- Logging in and disconnecting run inside the agent's worker while it runs, so
  no second container mounts its provider volume. A work order that loses its
  agent's login pauses until the agent logs in again (ADR-017).

### Profile-aware stack lifecycle

- `stack_up` and `stack_update` always start Forgejo, the coordinator, and the
  simulated worker, so the app remains usable without paid-provider logins.
- Each Codex or Claude lead/reviewer worker starts independently only after its
  exact profile passes the real provider status check. Disconnected, expired,
  failed, and actively authenticating profiles leave only their corresponding
  role workers stopped.
- `stack_status` includes both real-provider profiles and returns at most one
  row per service in stable name order. During a Compose container replacement,
  an available running/healthy row takes precedence over a stale row.

### Public API conventions

- The coordinator is local-only at `http://127.0.0.1:28080` in Compose.
- Public routes are versioned under `/api/v1`; process health is `GET /health`.
- Errors use `{"error":{"code":"...","message":"..."}}` with a stable
  machine-readable code and human-readable message.
- Mutating workflow actions documented as idempotent require an
  `Idempotency-Key`. Retrying the same request with the same key returns its
  durable result; changing the request under the same key returns `409`.
- Timestamps are UTC RFC 3339 values and resource IDs are opaque strings.

### Global review inbox and native notifications

- `GET /api/v1/attention` is the settled cross-project snapshot for the review
  inbox. It normalizes run waits, merge approval, environment approval and
  provisioning failures, validation state, run failures, and the newest 25
  automatic merges. Active environment/validation causes replace the generic
  blocker card rather than duplicating it.
- Every item carries stable project, feature, run, environment-request, and
  validation-job identifiers needed for app navigation. Actionable items sort
  before non-actionable progress/history items and then by newest activity.
- The sibling `running` array reports the newest running run for every
  non-terminal feature, newest first. It is deliberately separate from
  `items`: the renderer uses it for stop-stack exit warnings without adding
  non-actionable cards to the inbox.
- The native `notify_attention` command applies typed preferences and maintains
  a bounded durable delivery ledger. Use the attention item ID as its event ID;
  repeated polls and app restarts will not duplicate a delivered notification.
  The renderer additionally compares consecutive snapshots so that only newly
  appeared IDs are announced, and adopts the first snapshot after launch
  silently — the inbox already shows what was outstanding at startup.
- Typed `load_desktop_settings` / `save_desktop_settings` commands own the
  notification categories.
  A new installation is explicitly unconfigured and disabled; after a
  deliberate platform permission check/request, save it as configured and
  enable delivery only when granted. Quitting always stops this computer's
  stack. Tauri prevents the first exit; with no local agent working it hides
  the window, stops the stack and exits. Otherwise it emits
  `exit-confirmation-requested` with the local running work and waits for
  `confirm_exit` or `cancel_exit`. Confirmation performs the fixed Compose
  shutdown before exit; cancellation resets the coordinator for a later quit.
  A 30-second unanswered confirmation proceeds automatically so a failed
  renderer cannot make the app unquittable.

### Backup and restore

- The host's `GET /v1/disk/space` supplies a host-filesystem free-space preflight.
- `create_backup`, `inspect_backup`, and `restore_backup` implement the
  version-1 directory contract in ADR-011. The renderer supplies only a native
  picker path; component lists, containers, mounts, commands, identities, and
  archive locations are fixed in Rust.
- Creation snapshots stopped services without overwriting an existing
  destination. Inspection verifies required components and SHA-256 checksums
  without mutation. Restore takes an automatic rollback snapshot before
  replacing state and restarts the stack afterward.
- Ordinary backups include private project and conversation data but exclude
  provider credentials and native provider transcripts. The restore UI must
  say that profiles are not transferred, may need to be reconnected on the
  destination, and that the backup itself is not encrypted.
- The renderer presents all three operations from the settings sheet. Creation
  names the destination directory itself, so the fixed "refuse to overwrite"
  rule cannot be tripped by picking an existing folder, and restore is gated
  behind an inspection showing the backup's date, writing version, format
  version and components. End-to-end verification is a manual procedure — see
  [backup-restore-verification.md](backup-restore-verification.md) — because it
  needs a real Docker installation and destroys the one it runs against.

### Project selection and repository identity

Safe UI capabilities:

- Create a project with `POST /api/v1/projects`. Send a stable
  `Idempotency-Key`; ordinary creation also prepares a private, cloneable
  Forgejo repository with an empty `main` branch before returning.
- Read `repository_status` on every project. `ready` has a bound repository and
  may create work orders. `needs_setup` means repository provisioning was
  interrupted or unavailable; retry the original create request with the same
  key or call `POST /api/v1/projects/{projectID}/forgejo-repository` with an
  empty body and a new `Idempotency-Key`. The repair action starts no agent.
- Build a project switcher with `GET /api/v1/projects`.
- Retrieve one project with `GET /api/v1/projects/{projectID}`.
- Render the authoritative internal repository's current default-branch head,
  optional root README, and shallow top-level tree with
  `GET /api/v1/projects/{projectID}/repository-overview`. The README is capped
  at 128 KiB; `413 content_too_large` includes `error.max_bytes`, while missing
  or unreadable repository state returns `503 repository_unavailable`.
- Import an existing local Git repository with
  `PUT /api/v1/project-imports/{importID}` after the trusted desktop host checks
  that it is clean and produces a Git bundle. The response is the normal,
  already-Forgejo-bound project representation and can be opened immediately.
- Display the effective recovery policy returned on a project.
- Planning and review round limits are fixed system-wide at ten; there is no
  setting to show or edit.
- Display and edit independent provider/model lead/reviewer choices through
  `PUT /api/v1/projects/{projectID}/agent-settings`.
- Populate exact model selectors with `GET /api/v1/models`; use
  `POST /api/v1/models/refresh` for a user-invoked refresh. Catalog entries
  retain last-successful data and expose `fetched_at`/`last_error`. Render each
  option's `display_name` and submit its exact `id`; for example, show
  `Claude Opus 4.8` while sending `claude-opus-4-8`.
- Display and edit `require_user_approval` or `auto_after_gates` for future runs
  through `PUT /api/v1/projects/{projectID}/merge-policy`.
- Treat `0` as unlimited and positive values as complete two-agent rounds.
- Bind and display one permanent internal Forgejo repository through
  `PUT /api/v1/projects/{projectID}/forgejo-repository`.
- Offer the curated stack picker from `GET /api/v1/toolchain-presets`, read the
  current project value from `GET /api/v1/projects/{projectID}/toolchain`, and
  save an exact choice with `PUT` to that same project route. `needs_setup`
  means no choice has been captured; `configured` includes the exact tools.
- For an imported repository, call
  `POST /api/v1/projects/{projectID}/toolchain/detect` with an empty body and
  show its evidence before saving the reviewed suggestion with
  `source: "detected"`. Detection is shallow and non-mutating.
- Render `services` as requirements only. `services_runnable: false` means this
  release does not provision PostgreSQL or other sidecars. Generated mise
  configuration is internal runtime state, never a repository file and never a
  diff the user needs to ignore.
- For a configured toolchain, render `provisioning_status` as
  `pending`, `installing`, `ready`, or `failed`. Poll the toolchain endpoint
  while it is `installing`; show the bounded `provisioning_message` as status
  text. The first provider turn is launched only after provisioning reaches
  `ready`, and a provisioning failure leaves that turn unstarted and retryable.
- Do not enable work-order creation until the project toolchain is
  `configured`. The backend also enforces this and returns
  `409 project_toolchain_required` without starting clarification.
- Configure the independent merge gate with `GET`/`PUT
  /api/v1/projects/{projectID}/validation`; `DELETE` turns it off again.
  Validation is optional: `GET`
  returns `404` when it has never been configured, and that absence does not
  block either merge policy. A stored configuration is an ordered, non-empty
  list and remains fail-closed until all current commands pass on the exact
  approved revision. This is project workflow configuration, not a host shell
  command invoked by the renderer.
- When an implementation attempt returns an environment request, list it from
  the project environment-request route. Approval is a coordinator action;
  the host then provisions the request by itself, and approving a failed
  request again tries again. Rejection needs a short user reason. Both
  outcomes resume the same lead conversation.
- At the merge gate, list the run's validation jobs; the host runs every
  pending one by itself. Render per-command exit status, bounded output,
  duration, and the final `passed`/`failed` state. A merge that finds no job
  for the approved commit creates one and answers `409 validation_not_passed`,
  saying it runs (or that it failed); a terminal job's `/retry` endpoint creates a separate
  auditable attempt. A passed job for the current command list enables manual
  merge; auto-after-gates merges from the completion callback.
- If no validation configuration exists, no job is created. Manual merge stays
  enabled after mutual agent approval, and auto-after-gates proceeds on that
  approval alone. The renderer warns about the missing independent checks at
  work-order creation and at the merge gate.
- For guided setup, start a session with
  `POST /api/v1/projects/{projectID}/toolchain/assistant-sessions`, supplying a
  selected lead provider, exact model, `purpose: "design_stack"`, initial
  project description, and `Idempotency-Key`. Preselect the project's lead
  provider/model but let the user change both for this consultation. Poll the
  returned Location. Render `waiting_for_user` as a
  small chat, `proposal_ready` as a review card, and `failed` as a recoverable
  choice to return to the picker. Replies use the session `/messages` route;
  approval uses its empty-body `/apply` route. Every mutation needs a stable
  idempotency key. The assistant never edits the Git repository.
- Both ordinary creation and import already accept the complete project-default
  settings objects: lead/reviewer providers and exact models, autonomy, merge,
  recovery, and dialogue limits. Expose these as a visible, prefilled “Project
  defaults” step; no coordinator contract change is needed. The Tauri
  `import_project` command forwards the same selected defaults in its multipart
  metadata.
- After import, run the fast detector immediately and offer “Accept detected
  stack,” “Have an agent verify,” and “Choose manually.” Verification uses the
  same assistant routes with `purpose: "verify_repository"`, preselected from
  the project lead provider/model. Show its plain-language message,
  `verified_commit_id`, exact proposal, evidence paths, and uncertainty. A
  `409 toolchain_assistant_stale` means the repository changed and verification
  must restart; `503 toolchain_verification_unavailable` is a retryable evidence
  read failure. The model receives bounded committed evidence, never a checkout
  or repository credential.

Project deletion is available through the native `delete_project` command,
which combines coordinator teardown with trusted local source-metadata cleanup.
It is irreversible and must have an explicit confirmation. The default action
uses a stable idempotency key and surfaces `409 project_has_active_run` rather
than stopping live work silently. Offer a separate explicit force choice that
reuses one stable key with `force: true`; retry
`503 project_deletion_unavailable` with that same key. General project editing
and changing a bound Forgejo repository remain unavailable.

For “Open existing project,” the desktop/native layer—not browser JavaScript—
owns the folder picker, clean-worktree check, default-branch discovery, Git
bundle creation, and trusted local mapping from the returned project ID back to
the source path. Send only the portable metadata and bundle documented in the
Coordinator API. Keep one generated `importID` for exact retries; generate a new
one for a genuinely new import. The coordinator never accepts or returns the
host path and never imports uncommitted files.

Project creation and import may omit `agent_providers` to receive the
Codex/Codex default. When present, both `lead` and `reviewer` are required and
each accepts `codex` or `claude`. Project and run responses always expose the
effective pair. An active run uses its immutable copy even after project
settings change.

Project and work-order creation accept `agent_models` with complete `lead` and
`reviewer` exact IDs. Work orders may override providers, models, or both; the
backend validates the resulting pair against those role workers. Feature and
run responses expose `agent_models`. Do not offer floating aliases such as
`latest`; every provider turn uses the immutable run snapshot.

Project creation and import may omit `merge_policy` to receive
`require_user_approval`. Project and run responses always expose the effective
value. As with providers and dialogue limits, an active run uses its immutable
snapshot even after the project setting changes.

Project creation and import now accept `autonomy_policy`, and project/run
responses expose its effective snapshot. The update route is
`PUT /api/v1/projects/{projectID}/autonomy-policy`. Supported values are
`review_each_phase` (default) and `run_to_completion`. This setting is settled
and safe to expose in project preferences; updates affect only future runs.

Project creation may omit `dialogue_limits` to receive the six-round defaults.
If supplied, the object contains both `planning_rounds` and
`implementation_review_rounds`. A run response contains its own immutable copy;
the UI should display the run values when explaining why active work stopped,
rather than rereading the project's possibly newer settings.

### Feature identity and lifecycle

Safe UI capabilities:

- Irreversibly delete a project with the native `delete_project` command. It
  removes every owned work order and internal repository plus the trusted host
  source mapping. Confirm before invoking it. A default delete refuses live
  work with `409 project_has_active_run`; an explicit force delete stops exact
  active attempts first. Preserve the idempotency key for retries.
- Create a draft feature with
  `POST /api/v1/projects/{projectID}/features`.
- List all features in a project, ordered by recent activity, with
  `GET /api/v1/projects/{projectID}/features`.
- Retrieve a known feature and its accepted goal with
  `GET /api/v1/projects/{projectID}/features/{featureID}`.
- Delete a stopped work order with
  `DELETE /api/v1/projects/{projectID}/features/{featureID}`. The backend
  removes only its isolated branch, managed checkout, draft PR, and internal
  records. It refuses live agent work with `409 feature_active`; an explicit
  `?force=true` retry with an idempotency key stops exact active attempts first.
  A completed work order may be deleted, but the response sets
  `merged_changes_remain: true` because deletion is never a revert and never
  writes the default branch.
- Open a feature's run history, including the sessions needed for historical
  viewing or continuation, with
  `GET /api/v1/projects/{projectID}/features/{featureID}/runs`.
- Read durable lifecycle history or follow it live through the feature event
  history and SSE routes.
- Render the settled lifecycle states:
  `draft`, `ready`, `planning`, `implementing`, `reviewing`, `ready_to_merge`,
  `completed`, and `cancelled`. `ready` is a clarified work order with a
  handoff brief, waiting to be started.

Both discovery routes return `[]` for an existing resource with no children.
The UI may group features locally using their settled lifecycle states; search,
pagination, and server-side state filtering are not part of the MVP contract.

### Runs, sessions, and observable agent activity

Safe UI capabilities:

- Start a workflow with
  `POST /api/v1/projects/{projectID}/features/{featureID}/runs`.
- Retrieve a run and its ordered sessions with `GET /api/v1/runs/{runID}`.
- Retrieve a session and its durable activity history.
- Follow session activity with SSE and reconnect using `Last-Event-ID`.
- Render factual provider-neutral activity without depending on private model
  reasoning or provider-native transcript formats.
- Prefer the optional structured `activity` object on `type: "activity"`
  events. `kind: "narration"` carries the agent's user-visible preamble or
  provider-approved reasoning summary in `text`; it never carries private
  chain-of-thought. `kind: "command"` exposes the command plus optional
  `exit_code` and `duration_ms`; `kind: "file_change"` exposes `op`,
  workspace-relative `path`, optional rename `old_path`, and optional
  `additions`/`deletions`. Every event retains `text` for fallback. REST history
  and SSE use the identical shape, and neither includes command output, full
  diffs, or file contents. Turn-final `message` events remain separate.
- Display durable run states including `running`, `waiting_for_user`,
  `succeeded`, `stopped`, and `failed`.
- Read `paused` and `wait_kind` from run responses. Settled wait kinds are
  `clarification`, `phase_checkpoint`, `round_cap`, `blocker`, `merge_gate`, and
  `paused`. Use these values to choose UI controls; display `reason` as prose,
  but never parse it to infer state.
- When planning is waiting at `round_cap`, the existing **Continue planning**
  action grants exactly one additional complete lead/reviewer round. Send a
  fresh `Idempotency-Key` for each deliberate continuation and reuse that key
  only when retrying the same click; an exact retry cannot extend the cap twice.
- Pause and resume a non-terminal run with
  `POST /api/v1/runs/{runID}/pause` and
  `POST /api/v1/runs/{runID}/resume`. Both require an empty body and a stable
  `Idempotency-Key`, and return the ordinary run resource with `202 Accepted`.
- When a run is `waiting_for_user` with `wait_kind: "blocker"`, show a
  **Re-check / approve recovery** action backed by
  `POST /api/v1/runs/{runID}/recover`. It requires an empty body and stable
  `Idempotency-Key`, re-checks only the exact durable attempt for the run's
  current phase, and never launches a replacement provider attempt. A
  successful reconciliation follows the run's autonomy and merge policies; an
  unconfirmable attempt remains a blocker with its existing `reason`. Because
  that is a successful HTTP response with unchanged run state, the UI should
  explicitly report that the re-check completed but the blocker remains.
- Read `intervention_targets` from every run. Each entry contains the stable
  `role` (`lead` or `reviewer`) and `session_id` for a non-terminal persistent
  agent conversation. The reviewer appears only after its session exists;
  terminal runs return an empty array.
- Read the optional latest `intervention` from a run. Its settled fields are
  `id`, `session_id`, `target`, `message`, `status`, `requested_at`,
  `updated_at`, optional `effect`, optional `answered_at`, and optional
  `resolved_at`. Settled status values are `waiting_for_boundary`, `queued`,
  `being_answered`, and `answered`.
- Queue an idempotent intervention with
  `POST /api/v1/runs/{runID}/interventions`, a stable `Idempotency-Key`, and
  `{"target":"lead|reviewer","message":"..."}`. The request records the
  target session's `user_message` event and arms the run pause; it never
  injects into an active provider turn. At the safe paused boundary the backend
  resumes the exact target conversation and publishes its answer through that
  session's existing history/SSE surface. Only one unfinished request is allowed.
- Treat intervention delivery and workflow continuation as separate controls.
  `POST /resume` returns `409 intervention_pending` until the intervention is
  answered, and the agent answer does not remove the run pause. For
  `guidance_applied`, Continue may now call `/resume`: the backend records
  `resolved_at`, restores the saved checkpoint, and honors `autonomy_policy`
  exactly once. For `clarification_required`, keep the composer active and
  handle `409 intervention_clarification_required`. For
  `replanning_required`, show that replanning is required and handle
  `409 intervention_replanning_required`; the safe plan-version transition is
  still in progress below.

The session/event identities, roles, timestamps, lifecycle state, and activity
categories are the stable input for both a conventional activity view and the
future graphical agent-world view. Avatar or animation concepts do not belong
in backend event payloads; the UI maps factual activity to presentation.

### Selected-project routing

- A draft's assistant conversation prepares the selected project's checkout,
  pinned to the Forgejo default-branch commit; starting a Ready order re-pins it
  to the current head if main has moved and no branch exists yet.
- Every agent turn for the work order uses that same durable workspace ID.
  There is no coordinator-wide active project involved in workflow routing.
- The assistant and all collaborative planning turns are admitted with
  provider-enforced read-only workspace access. Implementation is the first
  phase admitted with write access; this is not dependent on prompt compliance.
- Load artifacts through
  `GET /api/v1/projects/{projectID}/features/{featureID}/artifacts/{kind}`.
  A user edit of the handoff brief sends its `expected_revision` and an
  `Idempotency-Key`; `409 artifact_revision_conflict` means reload first.
- Repository and checkout failures at run start use the same specific conflict
  and temporary-unavailability error categories as workspace preparation.

### Implementation-plan checklist

- The agreed plan is also exposed as the durable `implementation_plan`
  artifact. It contains a title, subtitle, plan version, and ordered
  commit-sized steps with expandable Markdown details, verification checks,
  intended commit subjects, status, and completed commit identity.
- Load the artifact once when implementation opens. Keep the existing feature
  event SSE connected. On `feature.artifact_updated`, compare
  `artifact_kind`, then fetch the announced `artifact_revision`. This gives the
  checklist live updates without polling or renderer access to workspace files.
- Render step states `pending`, `in_progress`, and `completed`. The backend and
  worker advance them in order; there is no user gate or reviewer turn between
  commits. Keep the last valid artifact visible during reconnects.
- These documents are coordinator data only. The desktop must not look for a
  plan file in the checkout and must not copy one during local synchronization.

### Work-order clarification and Ready orders

- A new work order is a Draft. Start its clarification with
  `POST …/features/{id}/assistant`, poll `GET …/assistant` while `running`,
  and reply with `POST …/assistant/messages`.
- When the status is `proposal_ready`, show the `handoff_brief` artifact; the
  user can edit it (`PUT …/artifacts/handoff_brief`) or accept it
  (`POST …/accept`), which makes the order `ready`. `POST …/reopen` returns a
  Ready order to Draft.

### Suggested agents and models

- Start forms begin with `GET /api/v1/work-choice/suggestion` (`409
  no_agent_available` when none can take work) and keep the user's changes.
  When the user switches an agent, fall back to the catalog's
  `suggested_model` from `GET /api/v1/models`. The app ranks nothing itself.
- A new session (`POST …/features` with `{"kind":"session"}` and no agents)
  runs on the suggestion. "Fix with an agent" on a failing preview is one
  call, `POST /api/v1/projects/{id}/preview-fix-session`, answering
  `{"feature_id"}`.

### Pull and Bring in

- A linked repository's Pull answers a plain `message` to show, and
  `told_mayka`: when main has diverged the coordinator asks Mayka to merge,
  once per commit. The app sends nothing to her.
- Bring in is one call after the user confirms the prepared patch, `POST
  /api/v1/projects/{id}/bring-in`; the app records its local receipt only
  after a 2xx and shows the answer's `message`.

### Token usage

- `GET /api/v1/projects/{projectID}/features/{featureID}/usage` returns
  provider token totals per session role and overall. Usage is recorded as
  each agent turn finishes; refetch on run updates rather than polling.
- Older turns and providers that do not report usage contribute nothing, so
  treat the numbers as a lower bound, not a bill.

### Managed workspace and Forgejo links

- `PUT` and `GET` on the feature workspace route expose the durable reserved
  branch identity and checkout. A draft PR link is exposed after planning
  agreement creates it.
- The checkout's `relative_path` is stable. The API intentionally does not
  expose a machine-specific absolute host path.
- The UI may link to the returned Forgejo pull-request URL.
- The UI must preserve unexpected workspace state and surface conflicts; it
  must not offer an automatic reset, clean, or force-repair operation.
- Goal acceptance and every planning turn use the pinned base checkout while
  the workspace remains `preparing`. The final submitted plan triggers
  restart-safe feature-branch promotion, draft-PR creation, and plan
  publication; a successful workspace response then becomes `branch_ready`.
- Once both agents approve one revision, the workspace response includes a
  `merge` object with its exact `approved_commit_id` and `ready_at`. After merge,
  it also includes `merge_commit_id` and `merged_at`, and the PR is no longer
  draft.

### Approved merge gate

- With `require_user_approval`, show a merge action only when the feature is
  `ready_to_merge`; call `POST /api/v1/runs/{runID}/merge` with a stable
  `Idempotency-Key`.
- With `auto_after_gates`, the backend invokes the same guarded action without a
  UI request. Observe the run, feature, workspace, and activity streams for its
  result.
- A successful merge changes the feature to `completed` and the run to
  `succeeded`. `409 merge_not_ready` means the approved revision changed or is
  incomplete; `503 merge_unavailable` means it cannot currently be reached.
- The UI never supplies a commit or PR identity to merge. The backend uses the
  exact revision pinned by mutual agent approval.

### Project-level synchronization

- `GET /api/v1/projects/{projectID}/handoff` is settled for retrieving the live
  canonical default-branch head and the ordered completed work orders that
  contributed to it. It is read-only and contains no host path or upstream
  identity.
- `get_project_sync_state` is settled for the project workspace. It returns the
  trusted source type/path, canonical head, local watermark, configured Git
  remote watermarks, and an `unsyncedFeatures` list for each destination.
- `synchronize_project_locally` is the preferred handoff action. A Git import
  receives the accumulated canonical change as one clean commit on its current
  clean branch; a plain-folder import receives the verified canonical files
  without gaining `.git`. Exact retries are no-ops and conflicts leave the real
  destination unchanged.
- `preview_project_upstream_branch` and
  `publish_project_upstream_branch` expose the same protected new-branch states
  as the settled feature path, but publish the current project-level local
  commit and advance only that remote's watermark.
- The UI can calculate “N work orders behind” as `unsyncedFeatures.length` and
  show those returned titles directly. It should never compare or parse commit
  IDs itself.
- Existing feature-level sync commands remain settled compatibility surfaces
  until the UI has moved over; do not remove them yet.
- A project created inside Commitarium can establish its missing trusted local
  mapping with `initialize_project_local_repository`. The user chooses a parent
  folder, folder name, author identity, and root-commit message. Only a missing
  or empty destination is accepted; internal agent history is not copied into
  the new repository.
- `probe_git_providers` detects GitHub, GitLab, and Azure DevOps CLIs and keeps
  installed, authenticated, and ready states distinct. Prefer authenticated
  GitHub, otherwise the sole ready provider, while always supporting **Local
  repository only**.
- `create_project_remote` is the explicit second consent step. It creates a new
  empty provider repository and publishes the exact synchronized default-branch
  commit. Provider failure leaves the local repository intact and retryable.
  Existing remotes, repositories, or divergent branches are never overwritten,
  and no provider credential crosses into the renderer, coordinator, or worker.

### Completed handoff source

- For a `completed` feature, retrieve the exact internal source identities with
  `GET /api/v1/projects/{projectID}/features/{featureID}/handoff`.
- The response identifies the internal repository, original base, exact
  approved head, resulting Forgejo merge, and PR audit record. It is safe to use
  for a handoff preview and as input to the future trusted-host sync.
- `409 handoff_not_ready` means the work order has not completed its recorded
  merge. `409 handoff_conflict` means durable identities disagree and must be
  shown for user review.
- This route does not write the user's local repository or push upstream. Those
  are separate trusted-desktop capabilities.
- The native `synchronize_feature_locally` command now accepts `projectId`,
  `featureId`, and a non-empty `commitMessage`. It returns `project_id`,
  `feature_id`, `repository_path`, `target_branch`, `local_commit_id`, and
  `created`.
- The command supports projects imported from an existing Git repository. It
  requires the recorded checkout to be clean and attached to a local branch,
  uses the effective host `user.name` and `user.email`, verifies the exact
  internal history, and applies only the internal base-to-approved patch onto
  the current local `HEAD` in a disposable clone. The internal base commit does
  not need to exist locally. The checked-out branch advances only by one clean
  user-authored commit whose parent is the prior local `HEAD`; exact retries or
  an already-matching approved tree return `created: false`.
- Local synchronization never pushes. A patch conflict leaves the local branch,
  index, and worktree unchanged. Errors describing dirty, concurrently advanced,
  conflicting, missing, or contradictory state must be shown to the user without
  offering a reset, clean, force, or automatic conflict resolution.
- The native `synchronize_feature_to_folder` command supports projects imported
  from ordinary folders. It accepts `projectId` and `featureId`, and returns
  `project_id`, `feature_id`, `folder_path`, `result_tree_id`, and `created`.
- Before writing, non-ignored folder content must exactly match the completed
  work order's internal base. The command never creates `.git`, preserves
  ignored local files, verifies the complete approved result, and uses a
  durable prepared receipt for retries and restart adoption. Partial,
  contradictory, or user-modified state must be shown for inspection.
- The trusted native upstream handoff is settled for Git-backed imports.
  `preview_upstream_branch` lists the repository's configured remotes, suggests
  `commitarium/<work-order-slug>`, and returns a structured availability or
  authentication state. `publish_upstream_branch` pushes only the exact local
  commit recorded by `synchronize_feature_locally`, and only as a new
  `commitarium/` branch. It never changes the checkout, updates an existing
  remote branch, or sends credentials through IPC. `published` and
  `already_published` are success states; `branch_conflict`,
  `authentication_required`, and `remote_unavailable` need distinct UI
  treatment. Pull-request creation remains manual for this MVP slice.

Opening the managed directory in an IDE and starting a development preview are
not implemented yet.

### Run autonomy and intervention

- `review_each_phase` keeps the existing explicit planning proposal → reviewer,
  first reviewer response → planning loop, and published plan → implementation
  controls.
- `run_to_completion` invokes those same deterministic backend actions
  automatically. The user still clarifies and explicitly accepts the goal, but
  acceptance then starts the first lead planning turn without a separate click
  and continues through the existing planning and implementation/review loops.
  `review_each_phase` instead leaves the accepted draft at a
  `phase_checkpoint` for the existing Start planning control. Automatic mode
  still stops at unresolved clarification, round caps, blockers, recovery
  assessments, and any merge approval required by `merge_policy`. At a planning
  round cap, the user's existing Continue planning action authorizes one more
  complete dialogue round and returns to the cap again if no plan is submitted.
- Pausing does not freeze a provider process mid-command. The current bounded
  turn may finish and be recorded, while the coordinator prevents the next
  agent turn or automatic merge. Resume restores and dispatches the exact
  retained `phase_checkpoint` only for `run_to_completion`; in
  `review_each_phase`, the normal explicit phase action remains required.
- Intervention queueing is durable and safe to render. A request submitted
  during an active agent turn reports `waiting_for_boundary`; the coordinator
  changes it to `queued` in the same transaction that records the paused
  waiting boundary. Exact retries do not append another user message.
- Intervention delivery is settled. The coordinator resumes exactly the chosen
  lead or reviewer provider session only at the safe paused boundary, streams
  ordinary activity and the answer through the target session, records one of
  `guidance_applied`, `clarification_required`, or `replanning_required`, and
  keeps the workflow paused. Recovery reattaches to the admitted deterministic
  attempt without sending the message twice. The frontend may enable Send.
- Entry into scope-changing replanning is settled. An explicit Continue after
  an answered `replanning_required` intervention verifies and preserves the
  existing feature branch, checkout, pull request, prior plan, commits, and
  local edits; records a new version and committed baseline; clears stale merge
  readiness; and resumes the same lead conversation for a revised proposal.
  Run responses and every planning message now include integer `plan_version`
  (starting at `1`). Shared-message `sequence` remains monotonic across versions.
  Under `review_each_phase`, the revised proposal returns to
  `waiting_for_user` with `wait_kind: "phase_checkpoint"`; the existing
  planning-review action resumes the same reviewer. The existing planning-round
  action then completes the discussion using only current-version messages.
  The final revised plan is appended to the same PR and implementation uses the
  accumulated effective goal plus versioned worker attempts. Under
  `run_to_completion`, all of those handoffs advance automatically. The
  frontend may wire the normal reviewer and planning-round controls for revised
  proposals without introducing new endpoints.

## In progress — avoid for now

No current backend contract area is reserved by the versioned-replanning work.

## Planned — do not depend on it yet

### Trusted-host and desktop capabilities

- Open the managed workspace in VS Code or another configured editor.
- Start, observe, and stop a project-defined development environment and open
  its local browser preview.
- Provider-specific pull-request creation after publishing a protected
  `commitarium/` branch. Chaining sync and publication automatically was
  cancelled (ADR-008).

These trusted-host operations must remain outside agent containers. Agent
containers receive scoped Forgejo credentials, never the user's GitHub or host
repository credentials.

## Current limitations the UI should show honestly

- Source-development Compose still defaults to deterministic simulated agents.
  Installed releases override this with `real_agents`; the legacy
  `real_codex_lead` value remains a backward-compatible alias.
- Guided toolchain assistant routes are registered in `real_agents` mode. The
  deterministic simulated mode still supports the stack picker and import
  detection, but does not invent an assistant conversation.
- Phase 4 environment approvals, validation configuration, validation-job
  execution, results, and retry controls are integrated in the renderer.
- The guarded merge endpoint and automatic merge policy operate in that real
  Forgejo-backed mode. The deterministic simulation does not invent a remote
  merge result.
- The standalone Codex and Claude lead/reviewer workers are implemented, and
  real-provider mode routes each role from the run's project-level provider
  snapshot.
- Real-provider recovery confirms completed work from durable effects before it
  starts anything. If a required result is missing, a user-approved recovery
  resumes the same provider conversation first and may fall back to one fresh,
  fenced conversation. The recovery response exposes the affected role,
  provider, evidence, process state, successor type, and available actions.
  Unsafe concurrency or contradictory state remains paused with the message
  composer and recovery controls available.
- Pause, continue, and stop are complete for simulated sessions. The real Codex
  path currently supports bounded messages at safe waiting points, not every
  mid-turn control.
- Accepted-goal editing and automatic repair of contradictory Git or Forgejo
  state are intentionally unavailable. Project deletion is implemented and
  irreversible; contradictory artifact ownership is refused rather than
  repaired automatically.
