# Agents Check Web Apps in a Browser: Design Note

**Status:** agreed 2026-12-02 for 0.16.0, next to actions as tools and
project docs. The browser was already in the images (helpers, HELPERS_PLAN
H6); built 2026-12-05 as the brief lines below.

## Why

Agents change web apps they never open. Helpers that test an app already
drive a throwaway preview with Playwright and the headless Chromium baked
into both worker images (HELPERS_PLAN H6), but no brief asks the agents of
a work order to look. So the implementer and the reviewer check the UI only
when their model decides to. The preview check (ADR-028) proves the app
starts and answers HTTP, not that a change works on screen.

## Decision

1. **The browser is already there.** Playwright 1.64.1 and its headless
   Chromium sit under `/opt/commitarium-browser` in both worker images,
   apart from any project's own; agents use them the way helpers do, with
   `PLAYWRIGHT_BROWSERS_PATH` and `NODE_PATH` set.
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

## Built

The implementation brief (planned and quick change) and the first-pass
review brief carry the lines (prompts.go `browserCheckImplement`,
`browserCheckReview`); a test checks they name the images' paths and stay
out of planning, re-review and merge-only review.
