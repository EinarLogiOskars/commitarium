# Production Builds for Deployments: Implementation Plan

**Status:** proposal written 2026-12-15, after Our Week was found serving a
development build on the homelab. Planned for 0.21.0. Not started.

A deployed app should serve a production build: built output, no dev server,
no live reload, no source folders mounted in. The preview should keep
development mode, with live reload. Today Commitarium has no idea of a
production build. A deployment runs the same compose file as the preview,
and each app decides on its own, if at all, which mode to run in.

## Where things are today

| Piece | Today | File |
|---|---|---|
| Which compose file | One root file (`compose.yaml` and the other standard names), for previews, checks, sessions and deployments alike | `desktop/src-tauri/host/src/preview_compose.rs` `find_compose_file` |
| Dev or production | Only `COMMITARIUM_PREVIEW=1`, set everywhere except a server's deployment (ADR-029). An app that wants production must switch on it itself; Our Week's `docker-start.sh` runs `npm run dev` or `npm start` on it | `preview_compose.rs` `RunsAs`, `preview.rs` `runs_as` |
| What agents are told | The setup brief asks for dev servers with live reload and bind-mounted source, and says "the same compose file also runs the real app" | `internal/httpapi/preview_setup.go` `previewRules`, `internal/orchestration/remote_lead.go` conventions, `internal/conversations/turn.go` |
| What is checked | The preview check builds and starts the preview (dev) stack only; the production stack is never started before it is deployed | `desktop/src-tauri/host/src/preview_check.rs` |
| Deploy order | The old deployment stops, then the new commit builds and starts; a failed build leaves the app down | `preview.rs` `start_preview` (`stop_project` first) |

Two consequences:

- Whether a deployment is a production build depends on an agent having
  written the switch, and on no later change breaking it. The docs site
  shipped `pnpm dev` in November; Our Week served a dev build before its
  `docker-start.sh` existed.
- The local real app (the user's own computer) runs over plain http, so it
  gets `COMMITARIUM_PREVIEW=1` too. An app that switches on it runs its
  local real app in development mode.

## The proposal

Use Docker's own split: **`compose.yaml` is production, and
`compose.override.yaml` adds development on top.** `docker compose up` loads
both on its own, so a person running the project by hand still gets
development mode, as the README says.

- **Deployments** (server and local) run `compose.yaml` alone.
- **Previews, session previews and preview checks** run `compose.yaml`
  with `compose.override.yaml` when the override exists.
- An app with no override previews its production build. That is the safe
  default: nothing in development mode is ever deployed by accident.
- `COMMITARIUM_PREVIEW=1` keeps only its ADR-029 meaning, "served over plain
  http in a framed window, so use plain-http cookies". It no longer picks
  dev or production, and the rules say so.

What goes where:

| `compose.yaml` (production) | `compose.override.yaml` (development) |
|---|---|
| `build` with the production target; the image serves built output (for example `vite build` and a static server, `node dist`, `uvicorn` without `--reload`) | `command` for the dev server (`vite`, `uvicorn --reload`, `nodemon`) |
| Named volumes for data | Bind mounts of the source folders the dev server watches |
| Ports, healthchecks, `x-commitarium-preview` | Development-only settings and environment |

## Steps

**P1. The host loads the override for previews only.**
- `find_compose_file` also finds a root `compose.override.yaml` (or `.yml`),
  with the same symlink and inside-the-repository rules.
- `normalize_and_rewrite` passes `-f compose.yaml -f compose.override.yaml`
  for `RunsAs::Preview` stacks, and `compose.yaml` alone for deployments.
  The raw validation (`validate_raw_compose`) runs on both files, and the
  merged model goes through the same allowlist.
- Which files to load becomes its own setting, apart from `RunsAs`, so the
  local real app gets the production file with `COMMITARIUM_PREVIEW=1`.
- Tests: a deployment never sees the override's command or mounts; a
  preview does; no override means both run the base file.

**P2. Agents and Mayka are told the split.**
- `previewRules` (setup and fix briefs), the lead's conventions in
  `remote_lead.go`, and Mayka's "how apps run" paragraph in `turn.go`:
  `compose.yaml` builds and serves the production build. It has no dev
  servers, no watch mode and no source bind mounts. Live reload goes in
  `compose.override.yaml`. Never use `COMMITARIUM_PREVIEW` to choose dev or
  production.
- Reviewers flag a `compose.yaml` that runs a dev server or bind-mounts
  source.
- The setup work order's title stays; its description asks for both files.

**P3. The production stack is checked before it can be deployed.**
- When an override exists, the preview check also builds and starts
  `compose.yaml` alone, in its own isolated compose project. It runs the
  same health and HTTP checks and reports both. The work merges only when
  both pass. When there is no override, the one check covers both.
- Cost: an extra image build per check, only for apps with an override.

**P4. A deploy builds before it stops the old app.**
- `docker compose build` the new commit's production stack first. Only when
  it succeeds, stop the old deployment and start the new one. A failed build
  leaves the old app serving, and is reported as a failed deploy with its
  output, as today.
- Data volumes are unchanged; the compose project ID stays the same.

**P5. The existing apps move over by hand.**
- There are no outside users yet, so there is no automatic migration. In
  each app's chat, Our Week, Coin Flip, Recipes API and the docs site, ask
  Mayka for one work order: "Split production from development:
  `compose.yaml` serves the production build, and live reload moves to
  `compose.override.yaml`." Then deploy.
- Until an app has moved, its deployment behaves as today, because its
  single file is still loaded alone.

## Open questions

1. **The override's name:** `compose.override.yaml` (Docker's convention,
   and `docker compose up` picks it up) or `compose.preview.yaml` (says what
   it is for, but plain `docker compose up` would then run production).
   The proposal uses `compose.override.yaml`.
2. **Hard rule or reviewer rule:** should a deployment refuse a
   `compose.yaml` that bind-mounts repository folders? That would catch most
   dev setups for certain, but an app that has not moved over yet would stop
   deploying. The proposal keeps it as a reviewer rule.
3. **Is P3 worth its build time?** The alternative is to check production
   only at deploy time, which P4 already makes safe, since a failed build
   keeps the old app. P3 catches the failure earlier, before the work order
   merges.
