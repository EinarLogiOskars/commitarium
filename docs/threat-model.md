# Threat model

- Status: Initial baseline
- Last reviewed: 2026-11-01
- Scope: Local desktop use with the bundled Docker Compose stack, and a
  headless host used from paired devices (see [Remote operation](#remote-operation))

## Scope and intent

Commitarium is a harness around an agent-assisted development workflow. It is
not intended to be a hostile multi-user platform or a general-purpose sandbox.

Its security goal is deliberately narrow: code and agents running in worker
containers must not be able to damage the user's host system or directly affect
the user's original or upstream repositories.

Internal Forgejo exists primarily to provide isolated Git history, pull
requests, reviews, and an audit trail. Agent work is allowed to be experimental
or destructive inside its managed workspace because that workspace and its
internal history are separated from the user's repository.

## Trust assumptions

Commitarium currently supports one user running the desktop application and
Docker locally. It trusts:

- the signed-in user and applications they intentionally run;
- the host operating system and filesystem;
- Docker Desktop or Docker Engine, Compose, and the Docker daemon;
- the Commitarium desktop application and Tauri backend; and
- the user's host Git and provider CLI installations.

A process with access to the user's account or Docker daemon can already inspect
local files, containers, and volumes. Protecting against a compromised host,
administrator, Docker daemon, or application running as the same user is outside
this threat model.

Repository content and agent-produced commands are untrusted relative to the
host and upstream repositories. They are intentionally allowed broad capability
inside the assigned worker and managed workspace.

## Protected assets

The boundary protects three things:

1. **The host system.** Workers must not receive arbitrary access to host files,
   processes, applications, or the Docker daemon.
2. **The user's repository.** Workers must not operate directly on the original
   repository or plain folder. They work in Commitarium-managed workspaces.
3. **Upstream repositories and credentials.** Workers and Compose services must
   not receive the user's GitHub, GitLab, Azure DevOps, SSH, Git credential-helper,
   or other upstream credentials.

## Boundary

```text
                    trusted host

 user repository <--- Tauri backend ---> upstream repository
                          | loopback API, token (ADR-040)
                    commitarium-host
                          |
                   explicit operations
                          |
             +------------+-------------+
             |      Docker Compose      |
             |                          |
             | workers <--> Forgejo     |
             |    |        internal Git |
             | managed workspace        |
             +--------------------------+
```

The Docker boundary is the main containment mechanism. Workers run as non-root
users with all capabilities dropped and `no-new-privileges` set, under Docker's
default seccomp profile (Codex workers add only the namespace syscalls its
read-only sandbox needs). They do not receive the host Docker socket, the
original repository path, or upstream credentials. They receive managed workspaces, their own provider
state, and credentials for internal Forgejo. Each agent (one provider account,
ADR-016) has one worker holding its lead and reviewer Forgejo tokens; a turn
receives only its role's token, so an agent's reviewer approves under its own
identity and the audit trail shows which account wrote and which approved.
Lead and reviewer of one agent share the account's provider state but run as
separate sessions.

On this computer an app's real app (HELPERS_PLAN.md, H7) runs as the
project's deployment: the same validated Compose rewrite as a preview, in a
Compose project of its own (`<project>-live`) with its own volumes, and never
given the test accounts file. The preview, which gets that file, is a separate
stack, so the test logins and the preview's Reset data never reach the data
the user keeps. App windows can start the real app only on this computer, and
only at the default branch's head the coordinator reports.

A helper that tests the app (HELPERS_PLAN.md, H6) is the one time a worker
joins another network: for the length of that helper, the host connects the
agent's worker to the network of a throwaway preview of the project's default
branch, and disconnects it before removing the preview. While connected,
every turn on that worker can reach the preview's containers, which hold test
data only, and those containers can reach the worker's listening ports, whose
API asks for its token. The worker gets no Docker access for this; the host
picks the network and the container from validated IDs and Compose labels.

A turn's role token reaches git through a credential helper that reads the
token file only when git asks, so it is not in the agent's environment, and
the worker redacts known token values from activity (PR #77). Agents still
read the token file to call the Forgejo API, so the token is not secret from
them; the aim is that it does not leak into transcripts. Up to v0.7.2 the
token was in the environment, and agents that listed it put it into their
provider transcripts. Forgejo listens only on loopback, so such a token is
useful only on that machine; the exposed tokens were rotated on 2026-10-19,
and the desktop rotating them for existing installs is in progress.

The desktop bundles a trusted host (ADR-040) that serves a loopback HTTP API.
Unlike Tauri commands, a port can be reached by any local process and any page
the user opens. So each launch of the app makes a random token and gives it to
the host over stdin, never on a command line. Every route needs that token, the
exact `127.0.0.1` Host, which stops names rebound to loopback, and a known
Origin, and the host sends no CORS headers. Only the main window can ask for
the token. App windows and the apps they frame cannot, and app windows keep
their narrow Tauri commands (ADR-029). Workers do not receive it and cannot
reach the host's loopback port. The token dies with the launch, and the host
exits when the app's pipe to it closes.

The coordinator's API, on its own loopback port, wants a token too
(COORDINATOR_ACCESS_PLAN.md). Its owner token is a random file that only the
coordinator mounts; the host, the main window, app windows and the gateway
send it, and no worker holds it. Agents' containers sit on the stack's Docker
network and so reach the coordinator by name, past loopback; what they hold is
a run token, an HMAC of their project and work order under the owner token,
which opens only reading that work order's artifacts and moving its plan
steps (`commitarium-artifact`). It is per work order,
not per role, and the agent's container keeps the tokens of every work
order it ran. Every other route, with
no token or another work order's, is refused. The same check stops a web page
on the user's machine: it cannot set the header, and a name rebound to
loopback gets no token. Every refusal is 401. `GET /health` alone is open. `scripts/check-isolation.sh`
checks the refusal from the stack's network.

The coordinator never calls the host (THIN_CLIENT_PLAN.md, T1). The host
asks it, with the owner token, for the server cards waiting for it: adding a
domain, authentik, who may open an app, Homelab, deploying, and the apps page.
So what the coordinator can make the host do is limited to those seven typed
changes, each one a card that the user approved or asked for outright. The
host checks each field the same way its own routes do, and never runs
free-form input. A job is claimed once, by one run of the host. A job still
held when the host restarts, or whose host stops saying it is still applying
it, fails instead of running again, and a card whose job finished is never
queued again. A job that has
waited an hour for a host that is not running fails too, so an old approval
never runs days later. The host also sends the server's facts. They are a
description with no secrets in it.

Since RH2 step 4 that API is the way to the host's real work, not just to
status. Its routes start and stop the stack, run previews, validation and
image builds, delete preview data, drive agent logins, and carry login codes,
API keys and the Forgejo viewer password in POST bodies. So the token now gives
everything those Tauri commands gave, and a leak of it during a launch would
let a local process act on the stack, though it would still have no route to
the user's repositories, upstream credentials or arbitrary commands: routes are
fixed, and they take identifiers, never programs, paths or Docker arguments.
The event stream behind the same check carries login links and device codes.

A POST gets the same one check before its body is read, so a page that cannot
set the token cannot reach work with a form or a no-CORS request. Bodies are
limited to 1 MiB, are cleared after use, and are never logged, and a body that
cannot be parsed is refused without repeating it. App windows still reach this
work only through Rust forwarders of the commands their capability allows, so
their limits have not changed. The forwarders use the loopback connection with
no proxy.

The host process now holds this work alone, with the app's environment, and it
reaches the npm registry itself over TLS. It runs as the same user, so this
adds no privilege. If the app crashes, the host stops previews, the local
real apps and logins and exits, and it never outlives the pipe. Host and app are both trusted; the
boundary around workers has not moved.

Import, local synchronization, and upstream publication cross the boundary
through narrow Tauri operations, which stay in the app. These operations verify repository state and
exact revisions, stop on dirty, diverged, conflicting, or ambiguous state, and
do not automatically reset, clean, delete, or force-push the user's repository.
Upstream publication is a separate user-controlled action that uses host-side
authentication.

## Intended worker freedom

Workers are intentionally given broad freedom inside the environment created for
them. They may edit, replace, or delete workspace files; run shells; install
dependencies; execute builds and tests; contact their AI provider; and interact
with internal feature branches and pull requests.

Language runtimes use the project toolchain helper. If implementation needs an
operating-system package, the lead returns a structured request and waits for
the user. Approval changes Commitarium's managed worker images, not the host
system. The trusted Tauri backend fetches the approved names from the
coordinator; the renderer cannot supply package names or Docker arguments to the
native command. The approved package union is applied to the Codex and Claude
agent worker images so agents do not silently use different systems.

The assigned provider state and internal Forgejo credential are working tools,
not boundary failures. Managed workspaces and internal Git exist so agents can
work relatively unrestricted, make mistakes, revise their work, and leave an
auditable history without operating on the user's repository. If a workspace or
internal branch is left in a bad state, it is the environment Commitarium was
designed to inspect, recover, or replace.

The security boundary is successful when those effects remain inside the
managed environment and do not provide direct access to the host system, the
user's repository, or an upstream provider.

Commitarium relies on Docker to enforce this boundary. It does not claim to
defend against an operating-system or container-runtime vulnerability that
allows container escape.

## Isolated validation

When configured for a project, isolated validation is an independent workflow
gate, not a restriction on the development agents. The coordinator pins a job
to the exact commit approved by the lead and reviewer. Tauri launches it in a
disposable container with the same approved runtime and system-package
environment, a read-only managed workspace source, and no provider state,
Forgejo token, worker token, upstream credential, host repository, or Docker
socket. Projects without validation may merge on mutual agent approval alone;
the desktop presents that as an explicit reduction in assurance.

Before executing the project-configured commands, the container copies the
managed workspace into temporary storage and resets tracked source to the exact
approved commit. Ignored dependency caches may be reused so ordinary builds
remain useful, but they are not merge authority. The validation container has
no network and uses fixed CPU, memory, process-count, per-command, and total
time limits. Results are bounded, stored by the coordinator, and summarized in
the workflow and internal pull request. When commands are configured, a merge
is refused unless every command passed for the exact still-approved commit.

Validation repository code is still untrusted inside its disposable container.
Its allowed failure mode is to corrupt or exhaust that job's temporary
workspace within the limits; it does not receive credentials or host paths that
would turn that failure into host or upstream access.

## Forgejo default-branch workflow

Default-branch protection is a normal development-workflow rule, not a boundary
protecting the host or upstream repository. Commitarium configures it so Forgejo
matches the feature-branch, pull-request, review, and merge workflow the product
already follows.

The required behavior is:

- agents can create and push feature branches;
- agents can create, update, comment on, and review pull requests;
- agents cannot push, force-push, or delete the default branch; and
- the coordinator can complete an approved merge according to project policy.

Repository provisioning configures this protection after creating or importing
the default branch. Before a work order starts, Commitarium reconciles the rule
again, which also brings repositories bound by older versions or manually into
the current workflow. The rule requires one approval and allows only the
coordinator identity to merge. It leaves agent feature-branch work unrestricted.

A work order without a reviewer (ADR-018) gets that approval at the merge gate
from a dedicated `commitarium-merge-gate` identity. The coordinator opens every
pull request and Forgejo rejects an author's own approval, so the coordinator
creates this user with a password nobody knows, gives it write access to the
repository, and approves as it through its administrator token's `Sudo` header.
No agent ever holds a token for it. The review body states that no reviewer
took part and whether the user or the auto-merge policy approved. No second
model has checked such a change, so the project's validation commands and the
user's merge decision are the only checks before the default branch. This does
not weaken the rule for other work orders: it is still one approval, and still
only the coordinator merges.

## Session previews

A session's preview (ADR-019) runs the project's validated Compose file from
the session's working copy on the host, including changes the agent has not
committed and nobody has reviewed. The same Compose validation applies as for
the default-branch preview. Build contexts and bind mounts must stay inside
the working copy, and the host-access keys stay forbidden. The preview runs
under its own Compose project with no host environment. The user starts it
explicitly, and it runs code the user is actively directing. Its working copy
is never removed by the preview.

## Background work orders

Commitarium starts some quick changes by itself, such as setting up a
project's preview. They merge without the user looking: no reviewer, the
automatic merge policy, and the merge gate identity's approval. They are bound
by the same agent isolation, project validation, and branch protection as any
work order. Their prompts come only from the coordinator, with a failed
preview's own output as the only outside text. They stay visible as work
orders with pull requests in Forgejo.

## Backup and restore boundary

Backup and restore are trusted-host operations implemented behind fixed Tauri
commands. The renderer may provide only an absolute directory selected by the
user; it cannot choose Docker containers, images, mounts, archive sources,
component paths, or shell text. Commitarium stops its own services, operates
only on the fixed `commitarium` Compose project, verifies the versioned
manifest and SHA-256 checksums before restore, and takes a rollback snapshot
before replacing state.

The ordinary backup format excludes provider-state volumes, provider
credentials, native provider transcripts, and generated token files. It does
contain managed source, Forgejo history, coordinator conversations, worker
journals, and trusted handoff receipts, so the user's normal host-disk and
backup-location protections remain responsible for confidentiality. Protecting
backup files from the trusted signed-in local user remains outside this model.
ADR-011 records the format and compatibility decision.

## Remote operation

A headless host (ADR-040) runs on a Linux server and is used from paired
devices. The local model above still holds on that server, with the server
taking the place of the user's computer. This section adds what changes when a
network can reach it.

**What must hold**

- Nothing on the host answers a machine that is not a paired device.
- Only someone who can run a command on the server, or who holds a paired
  device, can pair a new device.
- A device can tell its host from a fake one, even at a new address.
- Workers, previews and published apps gain no way in through the gateway.

**The gateway is the only door.** It listens on one port with TLS 1.3. The
coordinator, Forgejo, previews and the host's API stay on loopback, and the
loopback API keeps its token and checks. A device reaches them only through the
gateway, which adds the token itself, so a device never holds it.

**Devices.** The host and each device hold an Ed25519 key, and each presents a
self-signed certificate. Each pins the other's certificate fingerprint at
pairing. There is no certificate authority to trust, and a host's address can
change without weakening this. A connection is checked at the handshake, and a
revoked device's open connections end at once.

**Pairing.** Pairing is closed unless someone opens it, from the server or a
paired device. It lasts 5 minutes, for one device. Its code has 40 bits of
randomness and is never sent: SPAKE2 proves both sides know it, which gives an
attacker one guess per attempt, and only 3 attempts are allowed. The key from
that exchange authenticates both certificate fingerprints, so a machine in the
middle, which the client's first unverified TLS connection allows, fails
pairing instead of joining it.

| Threat | What happens |
| --- | --- |
| Scanner or attacker on the internet | TLS works, but any path without a device certificate is refused, and pairing routes answer only while pairing is open. They see a port, not a product. |
| Guessing a code | 3 guesses against 40 bits, inside 5 minutes, while someone opened pairing. |
| Machine in the middle at pairing | The fingerprint check under the SPAKE2 key fails, and nothing is stored. |
| Fake host after pairing | The pinned fingerprint does not match, and the device does not connect. |
| Stolen device | It has full access until revoked, from the server or another device. This is the largest risk here. The key sits in the OS keychain, so it is as safe as the device's login. |
| Lost every device | `commitarium-host pair` on the server recovers access. |
| Stolen or compromised server | Everything on it is exposed: code, agent logins, Forgejo. A VPS means trusting its provider. Device keys do not help here. |
| Compromised worker or preview | It can reach the gateway's port through Docker's network, and is refused like any stranger. Pairing is the one route it could try while open, with the same limits. A worker also reaches the coordinator directly by name; it holds only run tokens, never the owner token. Each opens one work order's artifact reads and its plan-step transitions. The agent's container keeps the tokens of every work order it ran (its worker's journal, its own processes' environment), so a compromised agent can move those work orders' plans, which review and the merge gate still check. |
| Deployed app (PUBLISHING_PLAN.md) | It runs on its own Docker network. Commitarium's ports listen on loopback, which another network cannot reach; its containers sit on a separate network; other apps' ports are loopback too. The cloud's metadata service, which can hold the server's setup secrets, is dropped for every container by a rule the installer keeps in Docker's `DOCKER-USER` chain. It reaches the gateway like any stranger. `scripts/check-isolation.sh` checks all of this on a running server. |
| Projects in one workspace (WORKSPACE_NETWORK_PLAN.md) | Deliberately less closed off: the service each project opens also sits on the workspace's private network, one for previews and one for deployed apps, and can call the opened services of the workspace's other projects there, past their password or company sign-in. Their other services, such as databases, stay on the project's own network. The owner chooses what shares a workspace; a project outside one is as isolated as before. |
| Visitor to a published app | Caddy routes only published names, to their deployment only. A private app asks for its password over HTTPS; how strong it is, is the owner's choice. Caddy's admin API is a socket inside its container. |
| Someone on the server | The connection file and data directory are readable only by the service user and root. The `docker` group is root-equivalent, so nobody else belongs in it. |
| Denial of service | Out of scope for a single-user host. A firewall or Tailscale is the answer. |

**The bridge.** In remote mode the app runs a loopback server that holds what the
device can do, so it has the host API's checks: exact Host, a known Origin and
a per-launch token. App windows hold a second token that reaches only the
coordinator, as they do locally. Their commands remain limited by ADR-029.

**Limits.** All devices are `owner` and can do everything, including agents and
stack updates. A paired device cannot run arbitrary commands, because the
routes stay fixed, but it can direct agents, which run code in their
containers. Tailscale adds a second layer but is not relied on.

## Outside the current model

The following do not change the current host and upstream isolation guarantee:

- strict worker network or resource policies;
- installer signing; and
- multi-user access.

These may be valuable reliability, release, or future security features, but
they are not unfinished parts of the current containment boundary. Multi-user
operation will require its own threat model before it is supported.

## Review triggers

Review this document when a change:

- mounts a new host path or the Docker socket into a service;
- gives a container an upstream credential or the user's repository path;
- adds a host command, filesystem, Git, synchronization, or publication
  capability to Tauri or to the host's API;
- moves a Tauri command to the host, or changes who can get the host's token;
- changes backup components, credential exclusions, archive handling, or
  restore compatibility;
- changes Forgejo permissions, branch protection, or merge rules; or
- adds remote or multi-user operation.

The review needs to answer only two questions: can worker-controlled code affect
the host, and can it affect an upstream repository without an explicit trusted
host action?
