# Agents Check Web Apps in a Browser: Design Note

**Status:** agreed 2026-12-02 for 0.16.0, next to actions as tools and
project docs.

## Why

Agents change web apps they never open. The worker images carry the system
libraries a headless browser needs (#44, after Pop Shelf asked for the same
packages twice), but not the browser, and no brief asks an agent to look.
So an agent checks the UI only when its model decides to, and then downloads
Chromium into that project first. The preview check (ADR-028) proves the
app starts and answers HTTP, not that a change works on screen.

## Decision

1. **The browser ships in the worker images.** Both images install the
   Playwright CLI and its Chromium at a pinned version, next to the CLI pins,
   in a shared browsers path, so no project downloads or approves anything.
   The images grow by roughly 300–400 MB.
2. **The briefs ask for a look.** For a change a user would see in a web
   app, the implementer starts the app inside its own container on
   127.0.0.1, uses the changed part in the headless browser, stops the app,
   and says in its report what it checked. The first-pass reviewer does the
   same for what the plan promised. When the app cannot run there (it needs
   a database or another service the container lacks), the agent says so
   and checks the code instead; it never points the browser at the preview
   or a deployed app.

This keeps ADR-013's reasons intact: nothing listens beyond 127.0.0.1, no
port is published, and the app runs only for the check, inside the turn.
The user's preview still runs from the stack.

## Not doing (now)

- Screenshots shown on the work order. The agent describes what it saw; a
  later step can attach its screenshots as outputs.
- Browsing the preview or a deployed app from a worker.
- Visual-diff or test-suite tooling; a project adds its own UI tests if it
  wants them.

## Slices

1. Images: Playwright and Chromium pinned in both worker Dockerfiles, a
   check that `playwright --version` and a headless page load work in CI.
2. Briefs: the implementation and first-pass review lines (prompts.go), with
   tests that they are in those briefs and not in planning or merge-only
   review.
