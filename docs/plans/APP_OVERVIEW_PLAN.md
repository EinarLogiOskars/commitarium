# Mayka knows what each app offers (0.20.0)

## Why

Mayka lists every project in every chat: its name, ID, workspace and the
first line of its vision. Deployed apps' addresses come from the server's
facts. That says an app exists, not what it does. A homelab or a server is a
collection of apps that should complement each other: before building
something, Mayka should know whether an app already offers it, and say so.

Workspaces stay the place for reading another project's code. This is a
short overview of every app, everywhere, not its code.

## Decisions

1. **One short overview per project:** what it does for the user and what it
   offers other apps (an API, a feed, a login), at most a few sentences
   (500 characters). Kept by the coordinator with the project's say and notes.
2. **Mayka keeps it.** A new `set_overview` action (`project_id` from a
   workspace chat, the project itself in its own chat) applies at once, like
   `set_say`: it changes only what she knows. She writes it when an app is
   created, from what she planned, and updates it when merged work changes
   what the app does or offers.
3. **Shown everywhere.** Each project's line in her state carries its
   overview, or the vision's first line when it has none. Its address, when
   deployed, comes from the server's facts as today.
4. **Look before building.** Her instructions say, in every chat: before
   proposing a new app or a large feature, check what existing apps offer;
   when one covers it, say so and suggest using or extending it instead.
5. **Only Commitarium's apps for now.** Apps the user runs outside
   Commitarium (other containers on the server) are not listed. That needs
   the host to report containers that aren't Commitarium's: a separate
   decision.

## Slices

- **AO1** this plan.
- **AO2** coordinator: stored overview, `set_overview` (schema, validate,
  admit, apply at once), the overview in the Projects lines, the
  instructions. Tests.
- **AO3** live test on the homelab: an app's overview written at creation;
  a new chat asked for something an existing app covers.

The tech tree (TECH_TREE_PLAN.md, T1–T3) ships in the same release, after
AO2.
