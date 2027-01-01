# Internal worker API

The internal worker API is the private boundary between the Commitarium
coordinator and a provider worker that will supervise Codex or Claude Code.
Protocol version 1 uses JSON over HTTP under `/internal/v1`.

This boundary is implemented and tested as a Go HTTP server and coordinator
client. A journal-backed service connects the server to SQLite and a provider
adapter. A standalone simulated Codex worker runs that stack as the default
Compose service. A real Codex worker packages the same boundary with
the Codex App Server adapter and process supervisor. A separate opt-in Claude
profile packages a pinned Claude Code CLI behind the same boundary. In
`real_agents` mode, each agent (one provider account, ADR-016) runs one
instance of that real worker with its own profile, journal, and worker token;
the coordinator routes both the agent's lead and reviewer assignments to it,
and the assignment role selects the workspace tree and Forgejo identity.

## Session and attempt identity

A **session** is the logical conversation that the coordinator wants to keep
across restarts. The provider session ID identifies that conversation inside
Codex or Claude Code.

An **attempt** is one durable provider turn for the session. It normally owns
one supervised CLI process, but may reconnect to the same provider conversation
after the worker process is replaced. Its attempt ID is also a safety token: a
command carrying an old attempt ID cannot control or terminate a newer turn.

## Authentication

`GET /internal/v1/health` is unauthenticated so it can be used as a container
health check. Every implemented operation below requires exactly one header:

```http
Authorization: Bearer WORKER_TOKEN
```

The server stores only a SHA-256 digest of its configured token and compares
token digests in constant time. The standalone worker reads the token from the
private file named by `COMMITARIUM_WORKER_TOKEN_FILE`. The trusted desktop
backend generates a different random token for every worker role before
Compose starts the application services; Compose mounts each file read-only
into that worker and the coordinator. There are no committed or environment
variable token values. These are internal HTTP credentials, not provider
account credentials. The coordinator client keeps the selected token in memory
only while it is needed to authenticate requests.

Responses use `Cache-Control: no-store` so provider session and attempt data
are not cached.

## Routes

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/internal/v1/health` | Report process health and protocol version |
| `GET` | `/internal/v1/capabilities` | Report the provider and supported operations |
| `GET` | `/internal/v1/models` | Discover exact model IDs available to this role worker |
| `GET` | `/internal/v1/activity` | Count the attempts launching or running, so the desktop restarts the worker only when idle |
| `PUT` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}` | Start or resume one exact provider attempt |
| `GET` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}` | Inspect the current state of that attempt |
| `GET` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}/events/stream` | Replay and follow the attempt's safe activity events |
| `POST` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}/commands` | Send a message, pause, continue, or request a clean stop |
| `POST` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}/force-stop` | Forcibly terminate that exact process through its supervisor |
| `POST` | `/internal/v1/sessions/{sessionID}/attempts/{attemptID}/supersede` | Close an indeterminate attempt after proving no provider process can still be alive |

The stream route is available only when the worker advertises the
`event_replay` capability and has an event source. A separate JSON event-history
route is not needed by the current protocol because reconnecting to the stream
performs the durable replay before following live activity.

The authenticated model route starts no provider turn. Codex workers start an
App Server discovery process and call `model/list`; Claude workers return the
explicit `COMMITARIUM_CLAUDE_AVAILABLE_MODELS` configuration because Claude
Code has no supported non-interactive list command. Results contain exact IDs
and display names, plus reasoning-effort metadata: Codex's own, and for
Claude the efforts Claude Code's `--effort` accepts (`low` to `max`).
The bundled Claude catalog uses friendly names such as `Claude Opus 4.8` while
retaining exact IDs such as `claude-opus-4-8`; an operator-supplied custom ID
falls back to displaying the ID unchanged. Floating aliases are rejected by
the contract.

A failed attempt whose provider reported its usage limit carries error code
`usage_limit` (retryable) and, when known, `error.resets_at`. Codex reports it
as an error with `codexErrorInfo` `usageLimitExceeded` or `rateLimitExceeded`,
and its reset from `account/rateLimits/updated`; Claude Code as a
`rate_limit_event` with status `rejected` and `resetsAt`.

Every start/resume assignment may include `assignment.model`. The coordinator
fills it from the run's current model before routing (the user may switch it
while the run works, ADR-021), and the worker passes
that exact value to Codex `thread/start`/`thread/resume` or Claude Code
`--model`. There is no fallback. Claude verifies its `system/init` model and
fails the attempt if it differs from the request.

An assignment may also include `assignment.effort`, a reasoning effort such as
`medium` or `xhigh` (lowercase letters only; ADR-031). The worker passes it as
Codex `turn/start` `effort` or Claude Code `--effort`; the provider rejects one
the model does not support. Without it the model's default applies. The
coordinator records it with the attempt's token usage.

A terminal result's `usage` may carry `billing` (`api_key` or `subscription`,
from Claude Code's init `apiKeySource` or Codex's `account/read`) and
`cost_usd`, the provider's own cost for the turn (Claude Code's
`total_cost_usd`, at API prices whichever way the account pays; Codex reports
none). Both are omitted when the provider does not say.

Real-agent attempt requests also carry `workspace_access`. Clarification and
every lead/reviewer planning turn use `read_only`; implementation and its review
use `read_write`. The worker maps this to Codex's read-only sandbox or Claude's
plan permission mode on each process launch, overriding the worker's writable
implementation default. The zero value remains accepted only for compatibility
with older internal callers.

An attempt request may also set `web: true` (the assistant's research helper,
ADR-035): Claude Code then runs with `--allowedTools WebSearch,WebFetch`, so
a read-only turn searches and reads the web without asking. Codex keeps the
web search setting of its own configuration.

An attempt request may select one of seven provider-neutral structured-output
contracts:

- `goal_clarification` keeps the user-facing conversational `message` separate
  from the current structured `goal` and its `open_questions`.
- `planning_lead` makes the lead return either a normal planning message or the
  complete agreed plan as `plan_submitted`. A submission also includes a title,
  subtitle, and ordered commit-sized steps with details, verification, and an
  intended commit subject.
- `plan_approval` makes the reviewer approve the lead's submitted final plan or
  request changes with a note. The plan is published and implementation starts
  only after approval; requested changes go back to the lead as a planning
  message.
- `implementation_lead` makes the lead return a blocker, a structured request
  for approved Debian packages that are missing from the managed environment,
  or the exact commit and pull-request identities it published.
- `implementation_reviewer` makes the reviewer return either a blocker or the
  exact commit, pull request, formal review ID, and approval/changes-requested
  decision it published. Its `summary` is the concise session result and may be
  shorter than the structured findings in the marker-owned Forgejo review.
- `implementation_lead_readiness` makes the lead explicitly return a merge
  green light, an unresolved concern, or a blocker after an approved review.
- `intervention` lets either the lead or reviewer answer a user at a safe
  paused boundary and explicitly classify the message as `guidance_applied`,
  `clarification_required`, or `replanning_required`.
- `toolchain_setup` returns a validated exact runtime proposal for project
  setup or imported-repository verification.
- `session_opening` is a session's first turn (ADR-019). The lead returns its
  reply in `message` and a short `title` for the session. The terminal result
  carries the title as `session_title`, with whitespace collapsed and shortened
  to 80 characters. A missing title is not an error: the session keeps its
  untitled name. Later session turns use no output contract.

The provider adapter enforces these shapes using the provider's structured
output mechanism; the coordinator does not infer actions by matching words in
agent prose. A review or implementation publication is valid only for the
matching output contract and terminal disposition. Unknown contracts and
contradictory result fields are rejected. Omitting the field preserves ordinary
conversational output.

### Token usage

A terminal result may include the turn's provider-reported token usage:

```json
"usage": {
  "input_tokens": 1200,
  "cached_input_tokens": 48000,
  "cache_write_tokens": 3000,
  "output_tokens": 900
}
```

`input_tokens` excludes cached reads and cache writes, so the four values add
up to everything the provider processed. Claude reports these totals on its
result record. Codex reports cumulative thread totals; the adapter subtracts
the total from before the turn, so earlier turns of a resumed thread are not
counted. Usage is advisory accounting: it is absent when the provider does not
report it, and a malformed or mismatched usage update never fails the turn.

## Concurrency

`GET /internal/v1/capabilities` reports `max_concurrent_attempts`; `0` means
the worker does not limit simultaneous attempts. Commitarium's workers report
`0`: each attempt is its own provider process with its own session, so one
agent can serve several work orders at once (ADR-016).

## Agent workers

A worker configured with a single role names it in
`COMMITARIUM_<PROVIDER>_FORGEJO_ROLE` and uses the unprefixed Forgejo and Git
identity settings. An agent worker serves both roles: it omits that setting
and instead has `COMMITARIUM_<PROVIDER>_LEAD_*` and
`COMMITARIUM_<PROVIDER>_REVIEWER_*` settings (`FORGEJO_TOKEN_FILE`,
`FORGEJO_LOGIN`, `GIT_AUTHOR_NAME`, `GIT_AUTHOR_EMAIL`, `WORKSPACE_ROOT`).
Each turn's assignment role selects its workspace tree and Forgejo identity;
roles without an identity, such as the assistants' consultant role, get no
Forgejo access and use the default workspace root.

The coordinator addresses the worker for agent `<id>` by convention: the URL
template `COMMITARIUM_AGENT_WORKER_URL_TEMPLATE` (default
`http://agent-{agent}-worker:8081`) and the bearer token file
`agent-<id>-worker-token` in `COMMITARIUM_AGENT_WORKER_TOKEN_DIR`. It reads the
token on demand, so a new agent's worker is reachable without a coordinator
restart. Assignments carry the agent ID as `agent_profile_id`; the worker's
Forgejo identities are `<id>-lead` and `<id>-reviewer`.

## Live activity stream

The event stream uses Server-Sent Events (SSE), a one-way HTTP stream from the
worker to the coordinator. Agent controls remain separate authenticated `POST`
requests; closing a stream releases only that subscription and does not stop or
pause the provider process.

Each event has a durable, attempt-local sequence number:

```text
id: 18
event: activity
data: {"session_id":"ses_123","attempt_id":"att_456","sequence":18,"type":"activity","text":"Running Go tests","occurred_at":"2026-09-08T14:00:18Z","redaction":{"count":0}}
```

The event name and JSON data describe safe normalized activity such as agent
messages, an explicitly submitted final plan, work summaries, requests for
input, pause/continue acknowledgements, recovery assessments, and terminal
results. The attempt inspection route is
still authoritative for whether the provider is currently starting, running,
paused, stopping, indeterminate, or terminal. Stream silence is not evidence
that the agent stopped working.

To reconnect, the coordinator sends the last sequence it durably accepted:

```http
Last-Event-ID: 17
```

The worker replays sequence 18 onward and then follows new events. The event
source opens durable replay and the live subscription as one operation. This
prevents an event from being lost in a timing gap between reading stored history
and beginning to listen for new activity.

The worker keeps an attempt's events for thirty days after the attempt ended
and then drops them; the attempt and its result stay. A cursor behind the
event count of such an attempt gets a normal JSON `invalid_event_stream`
error, and a cursor at the count an empty replay.

The HTTP layer validates that replay and live events:

- belong to the session and attempt in the URL;
- contain valid redacted event data; and
- have consecutive sequence numbers without gaps or duplicates.

Replay is completely checked before the `200 OK` stream begins. Invalid replay
therefore returns a normal JSON `invalid_event_stream` error. If invalid data is
encountered after live streaming has begun, the worker sends one final
`protocol_error` SSE frame and closes the connection. The coordinator can then
inspect the attempt and journal instead of treating questionable activity as
valid.

During quiet periods, `: keep-alive` comment frames keep intermediaries from
closing an otherwise healthy connection. They confirm only that the stream is
connected; they do not mean the agent performed work. Every event and heartbeat
uses a bounded write deadline so a client that stops reading cannot hold worker
resources forever.

The journal-backed service accepts provider activity only through a required
normalizer boundary. It assigns immutable identity, time, and sequence fields
after normalization, then stores an event before publishing it. If
normalization fails, it records only a generic `redaction_failure`, marks the
attempt indeterminate, and closes live delivery; the unsafe provider text is
not persisted. The provider-specific parser and concrete redaction rules are
not implemented yet. Provider-native transcripts, credentials, authentication
data, and hidden model reasoning are never valid activity-stream payloads.

## Coordinator client

The coordinator-side client turns normal Go method calls into requests to the
routes above. It validates IDs, commands, and start or resume data before using
the network. The client then validates the returned HTTP status, JSON fields,
protocol version, attempt identity, and assignment before the coordinator can
act on the response.

Client configuration requires:

- an `http` or `https` worker base URL without embedded credentials, paths,
  queries, or fragments;
- the worker bearer token; and
- a positive request timeout.

The timeout is a deadline for one complete request. A timeout means the result
is unknown, not that the worker definitely did nothing. Orchestration must
inspect the attempt or safely retry the same attempt and idempotency key before
it considers starting anything else.

The client does not allow Go's HTTP transport to replay a mutation body after
a connection failure. Commitarium must make that retry decision explicitly
after applying its recovery and duplicate-agent safety rules.

The client refuses redirects so an authentication token cannot be forwarded to
an unexpected address. Responses are limited to 256 KiB and must contain one
valid JSON object with no unknown fields.

The same client can open the worker's SSE activity stream from a caller-provided
durable sequence. Its `EventReader` returns one validated event from each
`Next` call while ignoring SSE retry advice and heartbeat comments. It limits
each SSE frame to 128 KiB, rejects unsupported or duplicate fields, strictly
decodes event JSON, and independently verifies the attempt identity, event
name, and next consecutive sequence.

The reader does not reconnect or acknowledge events automatically. The
coordinator now has a narrow ingestion boundary that handles one returned event
at a time. It validates the event again, applies the coordinator's independent
fail-closed filter, and then stores the public session activity and advances the
worker sequence in one SQLite transaction. It publishes live activity only
after that transaction commits. An exact replay returns the existing activity;
a gap, conflicting replay, or event from a different attempt is rejected
without moving the checkpoint.

The coordinator's single-attempt pump requests the next event only after the
current one is durable. It opens the stream from the last sequence SQLite
confirms was stored, so recreating the pump after a coordinator restart resumes
without duplicate public activity. A normal end of the HTTP body returns
`io.EOF`; the pump then inspects the attempt rather than assuming that EOF means
the agent finished. It reports terminal completion only when the attempt is
terminal and SQLite has accepted every event the worker says exists. Active,
indeterminate, contradictory, and terminal-but-not-yet-caught-up states remain
distinct results.

Automatic reconnection and retry timing remain future supervisor policy. The
pump handles one connection to one existing attempt and never starts or replaces
an agent.

A valid `protocol_error` frame becomes a typed stream-protocol error. Malformed
frames, network failures, and normal HTTP worker rejections remain separate
error categories, allowing orchestration to choose recovery behavior without
matching error-message text.

The ordinary request timeout is not placed on a live stream because that would
terminate healthy sessions after the timeout elapsed. The context passed to
`OpenEventStream` controls the stream lifetime and can cancel a blocked read.
Any timeout already configured on the supplied `http.Client` or its transport
still applies.

## Mutating requests and safe retries

`PUT` and `POST` requests require exactly one `Idempotency-Key` header. This
identifier lets the worker recognize a retried request and return its existing
journal record instead of performing the action twice.

The durable worker-journal foundation stores the key with a SHA-256 digest of
the validated request. It does not keep another copy of the raw request body.
The same key and digest is an exact retry; reusing the key for different input
is a conflict. The journal-backed service records a mutation as pending before
delivering it to the deterministic provider, then records whether it was
applied, rejected, or became uncertain. If the worker restarts while delivery
is unfinished, the journal marks that mutation indeterminate so it cannot be
silently repeated.

A newly created attempt returns `201 Created` with a `Location` header. An
existing attempt returned for a safe retry uses `200 OK`. Commands are accepted
with `202 Accepted`; force-stop and supersede return the inspected attempt with
`200 OK`.

For a worker that advertises `force_stop`, the journal-backed service records
the request as pending before it contacts the provider session. The provider
session must own a force-stoppable operating-system process handle for that
exact attempt. The service moves the attempt to `stop_requested`, invokes that
handle, and waits for the ordinary session watcher to store the terminal event
and result before marking the mutation applied. An exact retry reads the same
durable result and does not send another signal. A stale attempt cannot be used
to stop a newer attempt for the same logical session. If the worker cannot
prove whether termination occurred, both the attempt and mutation become
`indeterminate`, preventing automatic replacement or redelivery.

Supersede is a separate, idempotent fencing operation. It succeeds only for an
indeterminate attempt whose supervisor owns no live or unfenced provider
process. A live process returns `unsafe_concurrency`; the coordinator must keep
the run paused and must not launch a successor. Once safely superseded, the
attempt is terminal and an exact retry returns the same journaled result. This
creates a durable happens-before boundary between the old writer and any
replacement conversation.

## Request safety

JSON request bodies:

- must use `Content-Type: application/json`, optionally with parameters such as
  `charset=utf-8`;
- cannot exceed 128 KiB;
- must contain exactly one JSON object;
- cannot contain unknown fields; and
- must satisfy the protocol rules for IDs, assignments, modes, and commands.

The server rejects an operation that the worker did not advertise in its
capabilities. It also validates responses from the underlying service before
publishing them. A returned attempt must match the requested session ID,
attempt ID, start-or-resume mode, assigned configuration, and provider session
ID where applicable.

## Errors

Errors use a stable JSON envelope:

```json
{
  "error": {
    "code": "attempt_active",
    "message": "another attempt may still be active",
    "retryable": false
  }
}
```

Invalid JSON and fields return `400 Bad Request`; missing authentication returns
`401 Unauthorized`; unknown resources return `404 Not Found`; request conflicts
return `409 Conflict`; oversized bodies return `413 Content Too Large`;
unsupported media types return `415 Unsupported Media Type`; and operations not
advertised by the worker return `422 Unprocessable Content`.

Unexpected service failures return a generic `500 Internal Server Error`.
Internal error text is not sent to the coordinator.

The coordinator client returns a typed remote error for a valid worker
rejection. Coordinator code can inspect its protocol code and `retryable` flag
without comparing human-readable messages. Connection failures and malformed
responses use separate errors, so they cannot be mistaken for a deliberate
worker decision.

A failed provider turn ends its attempt with `outcome: "failed"` and an
`error` naming the provider's reason. When the provider says its login can no
longer be used — an expired subscription session or an invalid API key — the
code is `provider_login_required` (retryable), so the coordinator waits for
the agent to log in again instead of retrying a turn that cannot succeed
(ADR-017). Other provider failures use `internal_error` with the provider's
message.

## Current boundary

The HTTP handler depends on a small process-control service interface plus a
separate event-source interface. The journal-backed service now implements both
interfaces using the existing deterministic provider adapter and the worker's
separate SQLite database. It persists immutable launch assignments, early
provider session IDs, supervised attempt states, terminal results, idempotent
mutation records, and the complete normalized/redacted event JSON needed for
ordered replay.

Only one nonterminal attempt may exist for a coordinator session. A terminal
attempt releases that fence, but an indeterminate attempt continues blocking a
replacement. The original launch request is durable. On worker restart, a
cleanly running attempt with its exact provider-session identity and no pending
mutation reconnects to that provider conversation under the same attempt ID
and event sequence. Paused, starting, stopping, legacy, malformed, or
command-ambiguous attempts are marked indeterminate, and pending mutations are
marked indeterminate in the same transaction. Exact retries remain recognizable
after database reopen, while changed retries, event gaps, and altered event
replay are rejected.

Provider events are stored before live publication. Opening an SSE stream reads
history and registers the live subscriber under the same service lock, which
prevents an event from being lost between replay and subscription. Provider
completion adds a final durable `attempt_terminal` event before storing the
terminal result and closing subscribers. A resumed deterministic session
publishes its recovery assessment and waits at a durable paused boundary for a
continue or stop command.

Creating the service performs startup recovery before requests are served.
Eligible running attempts resume at a recovery boundary and emit a durable
recovery assessment before further work. Unsafe-to-resume attempts remain
fenced for explicit review. Retrying the original launch returns that same
durable record and never starts a second provider.
The same fence is applied when a provider process appears to start but does not
return the expected resumable provider session ID; the worker cannot safely
assume that such a process is absent merely because its identity is unusable.

### Launch environment resolution

For a newly created attempt, the journal-backed service passes the complete
HTTP assignment to a worker-local environment resolver before it starts the
provider. The resolver must return the same agent profile, project, feature,
role, and workspace. The service rejects a resolver result that changes any of
those values.

The included rooted resolver is configured with one provider profile, one
workspace root, and the explicit process variables for that worker. A valid
workspace ID selects the existing direct child at
`WORKSPACE_ROOT/WORKSPACE_ID`; there is no second manifest or predeclared
project/feature/role combination. The resolver canonicalizes both paths and
rejects a symlink that escapes the configured root. It also validates and
defensively copies the explicit `NAME=VALUE` process entries. Missing profiles
and workspaces produce durable `profile_unavailable` or
`workspace_unavailable` terminal results. No provider process starts in those
cases.

Resolution happens only after the launch request has been stored and
only when that request creates a new attempt. An exact idempotent retry returns
the existing attempt, including a prior resolution failure, without resolving
again or starting a different process. A caller can deliberately make a new
attempt after correcting a terminal failure; it cannot silently change the old
attempt.

Resolved working-directory and process-environment values exist only inside
the worker process. They are not fields in the HTTP contract and are not stored
in the worker journal or coordinator SQLite. The process environment is always
explicit: even an intentionally empty environment remains distinct from Go's
`nil` environment, which would inherit all variables from the worker service.
The worker may add trusted startup configuration for a specific role without
putting it in an attempt request. A real worker adds the Forgejo token file,
Forgejo URL/login, Git author identity, and a URL-scoped Git authentication
header of the attempt's role: lead attempts get the agent's lead identity and
reviewer attempts its reviewer identity. Consultant (assistant) attempts get
neither. The secret value is never stored in the
worker journal or coordinator database and is never returned through the API.
General project-secret provisioning is not implemented yet.

The simulated, real Codex, and real Claude workers use the same standalone Go
executable and select their provider adapter at startup. The simulated Compose
service serves the authenticated API on port 8081 inside the Compose network
and stores `worker.db` in the private `simulated-codex-worker-journal` volume. Its role
scripts repeat deterministically, so separate logical sessions do not consume a
finite test queue. The normal Compose configuration deliberately does not
publish port 8081 to the host.

On process startup, the journal-backed service performs recovery before the
HTTP server begins listening. A recreated container resumes an eligible active
turn against its exact provider conversation and pauses at a durable recovery
assessment; ambiguous state remains indeterminate. The repeatable
`scripts/test-compose-worker-restart.sh` check temporarily publishes a random
localhost port, interrupts an active attempt, recreates the container twice,
and verifies that the same provider session and attempt identities survive
both restarts while replacement attempts remain fenced.

A Codex agent worker (`agent-<id>-worker`, generated by the desktop from the
`codex-agent-template` Compose service) wires an operating-system provider
process into the standalone service. Its image contains a pinned Codex CLI,
the agent's profile volume is used as `CODEX_HOME`, its journal has a
different persistent volume, and both workspace trees are mounted read-write. The real worker advertises force-stop because the Codex
session owns an exact supervised process handle; it does not advertise
pause/continue because App Server cannot provide the required safe boundary.
Write-capable Codex turns run with the internal process sandbox disabled, so
Docker and the service's explicit mounts are their security boundary. Read-only
turns select Codex's `read-only` sandbox. The Codex services use
`docker/codex-seccomp.json`: Docker's default seccomp profile plus `clone`,
`unshare`, `mount`, `umount2`, and `pivot_root`, so the bundled `bwrap` can
create an unprivileged user namespace. Every other default rule stays in
force. Both agent worker templates drop all capabilities and set
`no-new-privileges`; they never receive `SYS_ADMIN`, privileged mode, or the
Docker socket. The nested sandbox then enforces read-only repository access
for clarification and planning. `scripts/generate-codex-seccomp.py`
regenerates the profile from a pinned upstream version.
The dedicated smoke-test child remains overlaid read-only, while coordinator-
prepared feature children may be selected for write-capable implementation.

The worker owns one configured profile (the agent ID) and a workspace root per
role. Each attempt selects a prepared workspace child by ID and supplies its
project, feature, and role identity. It does not require a configuration manifest, revision, or digest.
The worker passes `CODEX_HOME`, `HOME`, `LANG`, and a fixed executable `PATH` to
every Codex child. Lead and reviewer attempts additionally receive their
role's worker-private Forgejo/Git identity described above. Project secrets are not accepted through
the worker API. The coordinator's `real_agents` mode uses the client
and event pump for goal clarification, read-only collaborative planning, and
write-capable implementation publication. Write permission is controlled by
the selected mounted workspace, role-specific worker environment, and
phase-specific instructions; the worker HTTP contract itself does not infer
workflow policy.

Agent workers are not part of the normal development stack. For a manual check,
`scripts/smoke-real-codex-worker.sh` runs a standalone single-role worker from
the Codex template and provides the
explicit device-login, login-status, and read-only live-run operations used to
exercise it without exposing the worker port during normal operation. The live
operation requires both a successful repository command event and an expected
marker in Codex's terminal response, so a polite agent response after failed
workspace access does not produce a false-positive smoke result.

## Provider process supervision foundation

The worker codebase includes a provider-neutral operating-system process
supervisor, although the deterministic worker service does not use it yet. A
provider adapter can ask it to start a specific executable, argument list,
working directory, and environment for one attempt. The supervisor does not
interpret provider commands or output.

Each child starts in a separate process group. Gentle termination and forced
termination therefore target the supervised provider and the helper processes
it spawned, without signaling the worker itself. The returned handle is tied to
one attempt ID; there is no lookup by a possibly stale process ID in the public
API.

Standard input accepts serialized, context-bounded protocol frames. If a write
times out while blocked, the supervisor closes input because a partially sent
command makes the connection unsafe to reuse. Standard output and standard
error are read concurrently and published as immutable chunks with one
supervisor-assigned sequence. That sequence is the
order in which the worker observed the two pipes; operating systems do not
provide an exact shared write order across separate stdout and stderr pipes.
The channel is deliberately bounded. If an adapter stops consuming output, the
supervisor force-stops that process tree and returns `ErrOutputBackpressure`
instead of growing memory indefinitely or becoming unable to reap the process.

The context supplied to process start is used only during startup. Canceling an
HTTP launch request after the child has started does not kill the agent.
Lifetime is controlled explicitly through wait, gentle termination, and forced
termination operations. Exit results distinguish an ordinary nonzero exit code
from termination by an operating-system signal.

The separate-process-group implementation currently supports the Linux worker
container and macOS development tests. Other native platforms fail explicitly
with `ErrUnsupportedPlatform`; this does not prevent the worker container from
running on Docker Desktop for Windows.

## Codex App Server adapter foundation

`internal/codexadapter` is the first real provider adapter. It launches
`codex app-server --listen stdio://` through the process supervisor and speaks
newline-delimited JSON over the child's standard input and output. It performs
the required initialization handshake, starts a new thread or resumes the exact
recorded thread, captures the Codex thread ID before returning the session, and
then starts one turn with the assignment or recovery briefing.

The working directory and complete child-process environment now come from the
resolved launch environment attached to that individual session request. They
are no longer adapter-wide configuration. The same directory is also sent as
App Server's thread `cwd`, so the supervised process and Codex agree on the
assigned workspace. The adapter refuses to start when this resolved launch
environment is missing or invalid.

The adapter converts completed agent messages and generic command, file-change,
web-search, tool, plan, and delegated-agent lifecycle notices into the existing
provider-neutral activity model. Completed user-visible commentary and
provider-approved reasoning summaries become narration activity. Private
reasoning content and incremental message or reasoning deltas remain excluded;
the completed final message is still authoritative and later passes through the
worker safety filter before persistence or publication. Unknown optional
notifications are ignored, while malformed protocol messages, wrong thread or
turn identity, missing required identity, and event backpressure fail closed.

For `planning_lead`, the adapter supplies App Server's per-turn `outputSchema`
with two actions: `respond` and `submit_plan`. It strictly decodes the completed
assistant response, removes the private JSON wrapper, and publishes the content
as `message` or `plan_submitted`. A submitted plan must also include its
structured implementation checklist; an ordinary response must leave those
fields empty. `goal_clarification` similarly produces a message plus an
optional validated goal draft instead of asking the coordinator to infer a
proposal from prose. Invalid actions, empty content, extra fields, or trailing
JSON fail the attempt instead of being interpreted as agreement.

For `implementation_lead`, the output schema requires either `published` with a
concise summary, lowercase commit ID, and positive pull-request number, or
`blocked` with a summary, empty commit ID, and the known PR number. Strict
decoding rejects extra fields, malformed object IDs, and contradictory action
combinations. The worker stores valid publication facts in the terminal result
for exact coordinator recovery; it does not derive them from prose.

User messages use App Server's `turn/steer` operation. Cooperative stop uses
`turn/interrupt`, and forced stop targets the exact supervised process tree.
App Server does not currently expose Commitarium's safe-pause meaning, so this
adapter rejects pause and continue. Approval forwarding is also deferred; the
adapter currently requires the `never` approval policy. The adapter defaults to
a read-only sandbox for native use. The Compose worker uses
`danger-full-access` as its write-capable default inside the containing Docker
boundary, while per-turn `workspace_access: "read_only"` overrides that default
and uses Codex's nested read-only sandbox.

Unit tests execute a deterministic fake App Server as a real child process.
They do not log in, contact OpenAI, or consume model usage. Codex agent
workers select this adapter; the normal development stack continues to use
only the simulated worker.

## Claude Code stream adapter foundation

`internal/claudeadapter` runs one Claude Code non-interactive process for each
worker attempt using `--print --output-format stream-json`. A new attempt gets a
coordinator-independent UUID before process launch and supplies it through
`--session-id`, which lets the worker durably record provider identity as soon
as the process starts. A later attempt uses `--resume` with that exact UUID and
the recovery or follow-up briefing, preserving one logical Claude conversation
across bounded turns.

The adapter checks that Claude's initialization record reports both the
expected session UUID and assigned working directory. It converts completed
assistant text and tool start/finish records into provider-neutral message and
activity events. Private thinking, raw tool inputs/results, stderr, and
provider-specific metadata are not published. Unknown optional records are
ignored for forward compatibility, while malformed JSON, wrong identity,
wrong working directory, output after the terminal result, oversized records,
and event backpressure fail the attempt closed.

Commitarium's structured planning, implementation, review, and merge-readiness
schemas now live in `internal/worker`, because they describe workflow meaning
rather than either provider's protocol. Claude receives the relevant schema via
`--json-schema`; only the validated `structured_output` from its terminal result
becomes an observable workflow event or publication fact. Codex uses the same
schema and strict interpreter through App Server. This keeps provider behavior
consistent without asking the coordinator to infer decisions from prose.

The real lead workers also contain `commitarium-artifact`. For an implementation
attempt the worker injects trusted coordinator, project, and feature identity;
the lead uses `plan show`, `plan start <step-id>`, and
`plan complete <step-id> <commit-id>` to update the coordinator-owned checklist.
It cannot select an arbitrary feature or filesystem path. Each accepted update
is durable before the helper exits and produces the existing feature-level SSE
notification. The helper never creates a repository file.

Claude's print process cannot accept safe mid-turn steering. The adapter
therefore advertises start, exact-session resume, cooperative stop, forced stop,
and event replay, but not message, pause, or continue. User or peer-agent
guidance becomes a new resume attempt after the current bounded turn ends.

A Claude agent worker (generated from the `claude-agent-template` Compose
service) has its own Claude configuration/session volume, worker journal,
worker API token, and a lead and a reviewer Forgejo/Git identity.
`CLAUDE_CONFIG_DIR` and `HOME` point at that private provider-state mount. Each
attempt receives only its role's Forgejo credential, and no worker receives an
upstream Git credential. Claude runs with `bypassPermissions` because no human can answer a
CLI permission prompt inside the headless worker; the unprivileged container,
scoped mounts, role instructions, and internal Forgejo repository are the
security boundary.

In `real_agents` mode the coordinator routes each role of a run to the worker
of the agent the run snapshot names for that role.
