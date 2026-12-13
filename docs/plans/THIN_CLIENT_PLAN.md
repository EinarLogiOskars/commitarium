# The App as a Thin Client: Implementation Plan

**Status:** proposal written 2026-12-12 from a code audit; not started. Needs
the user's go-ahead. Finishes what ADR-040 started ("background work the
React app drives today moves into the host, so work no longer waits for an
open window").

## Why

On 2026-12-12 the Our Week calendar redesign merged on the homelab while the
user was away from the Mac. Mayka posted a deploy card, and nothing could run
it. On a server, only the desktop app carries out her server cards, and only
while that chat is open. The user's call: this is a bad design. Mayka must
act herself, and no work may depend on a window being open. It is also the
first step towards controlling the homelab from a phone.

## The rule

**Everything is backend work that clients attach to.** The backend decides
and acts. Every piece of work (a Mayka turn, a deploy, a preview, a sign-in,
a validation) keeps running and keeps its own state whether or not anything
is watching. Clients come and go: the Mac app, the phone, more than one at
once. A client shows state, streams events, passes the user's input on, and
does only what needs this device.

When work needs the user, it waits as an open item (a card, a question, an
approval) that any attached client can answer. When it needs this device (a
local folder, the device's git credentials), it waits as an item for that
device, which picks it up when it next attaches. A chat is no exception: the
turn runs on the backend, and the window only shows the conversation.

Device-only work, which stays in the app:

- the files and folders on this computer: bring in, open, pull, handoff;
- this device's key in the keychain, and pairing;
- OS notifications, which the app delivers but does not decide;
- choosing which backend to show, and launching the local backend;
- the app's own updates;
- git provider CLI credentials on this machine.

## What moves (from the audit)

Highest impact first: things that break when the app is closed or on a phone.

### T1: Mayka's server actions run on the backend

- Server cards: `deploy_app`, `add_domain`, `set_apps_page`,
  `list_on_apps_page`, access and password changes, and sign-in setup. Today
  they run in `desktop/src/views/serverCards.tsx` (212–325). The app also
  auto-applies asked cards only while they are rendered (337–356, 483–495),
  and keeps its dedup in a per-window Set, so a reload or a second window can
  apply a card twice.
- Server facts: the app writes the description of the server that Mayka
  reads, and attaches it to every message (`attention/serverFacts.ts`,
  `api/assistant.ts`). Without the app, Mayka is blind.
- **Design:** the host executes the cards. The coordinator keeps the approval
  policy: what was asked applies at once, and the rest waits for the user's
  approval ([direct requests apply]). The host pulls approved server actions
  from the coordinator (a stream or long poll), runs them, and reports the
  outcome. Pulling means the coordinator, which sits next to the agents,
  never gets power over the host. The host also publishes the server facts
  to the coordinator whenever they change.
- The same path serves local mode: the local host runs the cards, and the
  window does not need to be open.
- `set_homelab` moves too. Only choosing the address this device uses after
  the move stays in the app.
- Mayka's instructions change: `internal/conversations/turn.go:588` says
  "Their app applies each through the server".
- Errors reach the user in plain words with one action. For example, "the
  server cannot reach the internet", not "her agent stopped with an error".

#### T1 design (2026-12-13)

- **Coordinator:** approving a server card, or Mayka proposing one the user
  asked for, marks it `applying` and queues a typed job in a new
  `internal/serveractions` store, modelled on test previews. A new
  `ActionApplying` status keeps the card out of a client's hands while it
  runs. The host finishes it as applied or failed, or hands it back for
  approval when a deploy would move or drop an address.
- **Host:** `server_actions.rs` long-polls the coordinator over loopback with
  the owner token, claims each job, runs it and reports. The logic moves from
  `serverCards.tsx` into Rust. `server_facts.rs` rebuilds the server facts
  and pushes them on every change. The coordinator stores the facts on disk
  and gives them to Mayka with no client involved. On this computer the
  facts say there is no server.
- **At most once:** a claim is atomic. A job held by a host run that
  restarted fails with a plain message and is not run again. An approved
  card waits for a host that is down for up to 1 hour, then fails and Mayka
  says so.
- **Locally:** `deploy_app` deploys the real app on this computer. Domain and
  apps-page cards answer that they need a server.
- **Desktop:** it shows cards and "Applying on the server…" and sends the
  user's approval. Nothing more. `API_VERSION` goes to 2, so a mismatched app
  and server refuse each other. There are no real users yet, so there is no
  compatibility shim.
- **Slices:** (1) the host publishes the server facts; (2) server actions
  run on the host, shipped as one unit; (3) the expiry, the "waiting for the
  server" state and the threat-model update.

#### Who may open a new app (2026-12-13)

Found in the live test: a new app Mayka deployed had no address until the
user chose its access on its Deployment page. Now `deploy_app` takes `how`
(public, private or company) and gives a new app its address at once, named
after the project unless the card names it. With `how` empty, a new app
opens to anyone in Homelab, and on the internet goes behind the server's
default app password (Settings → Server), which each app copies. With no
default password on the internet, Mayka asks the user first. Passwords never
pass through the chat.

### T2: Lifecycle work moves into the host and coordinator

| Today, in the app | Moves to |
| --- | --- |
| Redeploy the real app when work merges, only while its window is open (`AppWindow.tsx` 111–132) | host: `follow_head` reacts to merges |
| Preview setup, then start, then automatic fix on failure (`usePreviewSetup.ts`), and preview failure reports (`AppWindow.tsx` 170–179) | host and coordinator |
| Prune session previews every 60 s (`ProjectPages.tsx` 60–80) | host, on session merge or discard |
| After an agent sign-in, start the stack and resume paused work (`Agents.tsx` 73–82) | host sees the sign-in and tells the coordinator |
| Provision an environment after approval (`EnvironmentApproval.tsx` 61–86) | coordinator and host, so an approval from any client provisions |
| Create the validation job on `merge_not_ready` (`MergeView.tsx` 92–97) | coordinator |
| Delete a project: coordinator, then host previews (`import.rs` 482–541) | one backend call; local cleanup stays |
| Reconcile a server's stack on every app launch (`useBoot.ts` 193–215) | the server host itself; local launch stays |

### T3: Decisions the client makes move to the backend

- Picking lead and reviewer agents and models (`workChoice.ts`,
  `useWorkSuggestion.ts`) goes to the coordinator, which already holds the
  usage and the limits.
- Deploy domain, default address, version history and the "behind" count
  (`DeployCard.tsx`) go to the host, behind one endpoint. Saving a password
  plus switching to private becomes one call.
- The follow-up after a diverged Pull (`GitRemote.tsx` 57–70) and the
  chain after bring-in (`ProjectSyncCard.tsx` 188–200) move to the
  coordinator. Preparing the local folder stays in the app.
- The "fix with agent" prompt (`PreviewView.tsx`) moves to the coordinator.
- Which attention items notify (`attention/notifications.ts`) becomes a
  coordinator tag, which the phone needs anyway.
- Compatibility: the host says whether a client version can work with it.
  The app keeps only "can I talk to it at all".

#### T3 design (2026-12-13)

Audited the same day. 0.18.0 waits for T3 (the user's call: no users yet,
so no reason to ship early). Slices, each its own PR:

1. **Compatibility gate.** The host keeps `API_VERSION` and a lowest
   client API it accepts. `GET /v1/version` reads the client from an
   `X-Commitarium-Client` header (`<semver>; api=<n>; kind=desktop|phone`)
   and answers `client: ok | update_app | update_server` with a plain
   `message`. The app checks on connect and on switching servers, not only
   in Settings. `/v1/version` and the update route stay stable for good.
   Once it lands, the other slices need no fallbacks for older servers.
   Built 2026-12-13: `API_VERSION` and `MIN_CLIENT_API` are 4 (`compat.rs`).
   The app checks whenever its window opens on a server, which connecting,
   pairing and switching all do, again once the server is reachable, and
   every 15 seconds while a check fails. It shows a banner with one action
   (update the server, or the app when an update is out). A server update
   waits for running work orders, in the app and in the host's update route.
   Moving a server to another address does not check: the banner says it
   after the reload. The app still reads a host from before this (no
   `client`) as needing a server update.
2. **Work choice on the coordinator.** `suggestWorkChoice` moves next to
   `checkWorkChoice` (`internal/httpapi/work_choice.go`), from the same
   reads: agents at their limit drop out, the least-used goes first, the
   reviewer from another provider when there is one, models by the model
   guide's tiers outside `ask_before`. `GET /api/v1/work-choice/suggestion`
   answers `{agent_providers, agent_models, reason}` or 409
   `no_agent_available` in plain words; the models response gains
   `suggested_model` per catalog, so every client picks the same default.
   The coordinator suggests and still never imposes: the user and Mayka
   choose (ADR-0027 amended). The app keeps the form and the user's
   overrides.
   The "fix with agent" button becomes one call, `POST
   /api/v1/projects/{id}/preview-fix-session`: the coordinator picks the
   agents, opens the session and sends its first message from its own
   `previewRules`, which the app's copy had fallen behind.
   Built 2026-12-13: a session created without agents also runs on the
   suggestion. Not taken: the `?project_id=` filter on the suggestion, since
   nothing in it differs by project yet.
3. **Which items notify.** Each attention item gains `notify`
   (`attention`, `failure`, `auto_merge` or none), set where its kind is
   set. The app keeps seen-tracking, the foreground rule and the user's
   switches. `recovery_exhausted`, which never notified, now does.
   Built 2026-12-13: `recovery_exhausted` notifies as `attention`, since it
   needs the user. The app's kind table is gone, with no fallback for older
   coordinators.
4. **The deploy page from the host.** `GET /v1/publishing/app?project_id=`
   answers everything the page shows: the deployment and its state, the
   published app, the suggested address, versions, the last five deploys
   and how many merged versions are not deployed. The versions come from
   a new coordinator read, `GET /api/v1/projects/{id}/merged-versions`,
   which replaces the app's one-call-per-work-order chain; without the
   coordinator the page still shows, with no versions. Saving a password
   can make the app private in the same call, and a refusal for a missing
   password carries a code instead of the app guessing. The app's
   `apps.rs` join uses the same endpoint.
5. **After Pull and Bring in.** A diverged Pull tells Mayka itself, once
   per head commit, and answers `told_mayka`. Bring in becomes `POST
   /api/v1/projects/{id}/bring-in`: the app prepares the patch from its
   folder and confirms it with the user; the coordinator stores it and
   creates the work order with its exact title, once per head commit.
   Built 2026-12-13: the coordinator first created and started that work
   order itself, on the suggested agents. Changed the same day: Mayka
   creates it, so she chooses its agents, models and efforts as before
   (ADR-027); the coordinator asks her once per head commit (again after
   10 minutes) and starts one of hers that has not started. A pull Mayka
   cannot be told of still succeeds; a bring-in keeps the patch and asks
   the user to try again.

### T4: The phone (separate plan, after T1–T3)

A phone web app served by the host over Tailscale only, with the same React
screens cut down to: the chat with Mayka, cards and approvals, work order
status, deploys and the Apps list. Pairing needs a browser answer, because
mutual TLS with a key in a phone browser is awkward: a one-time code or QR
from a paired device, giving a revocable device session. Settings, Developer
mode and setup stay on the Mac.

## Open questions

- Whether backups and restore on the Mac (`desktop_services.rs` 339–400)
  move into the host, to match `server_backups.rs`.
- The `apps.rs` join of deployments and publishing: one host endpoint, or
  keep it.
- Whether the apps-page offer memory moves from localStorage to the server.

## Order

Agreed 2026-12-13: 0.17.1 carries only fixes from the 0.17.0 UI test.
**0.18.0 is T1 and T2**, so no work waits for an open window. T3 follows in
its own release. The tech-tree graph moves to 0.19.0.

T4 becomes a Tauri mobile app (iOS and Android from the same React code),
planned once T1 is in. It opens built apps in their own native windows, as
the desktop does, and keeps its device key in the phone's keychain, so it
pairs like the desktop. Without a paid Apple developer account, an iPhone
install has to be renewed every 7 days.

[direct requests apply]: ../adr/0041-one-mayka-with-her-own-say.md
