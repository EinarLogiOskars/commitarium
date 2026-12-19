# App Design: Implementation Plan

**Status:** proposal written 2026-12-19, after Our Week and Grocery List
came out plain and stayed plain through two rounds of the user's feedback.
Approved the same day. D1–D4 built (#339, #340) and checked live on the
homelab by making an app. D6 done: the native bar works on iOS. Still to
do: D5 and D8 (the user's tests), and D7's Android half.

The apps Mayka makes work, but they look generic, and telling her so does
not fix it. Nothing in Commitarium asks for an app to have a look of its
own, nobody owns the design, and what the user says about the look stays in
the chat. This plan gives every app a design direction that is researched,
written down in the app's repository, built first, and checked in review.
It also stops Commitarium's own phone buttons from covering the apps.

## Where things are today

| Piece | Today | File |
|---|---|---|
| Research | Mayka's `research` helper searches the web, but her rules limit it to "facts the user should not have to supply (tax rules, official requirements, standards, file formats)" | `internal/conversations/turn.go` (research rule), `planning.go` `knowledge` |
| The look, in planning | Planning mode lists "look (layout, density, colours, light or dark, an app it should feel like)" as part of a good plan | `internal/conversations/planning.go` `planningInstructions` |
| The look, for a quick app | A clear, self-contained app goes straight to `create_app`. Its only design default is light and dark. `app_brief` carries purpose, decisions and research, nothing on the look | `turn.go` (New apps) |
| The plan | The vision writer plans features only: "Prefer a small plan that ships a useful first version" | `internal/vision/vision.go` |
| The start | "Scaffold a minimal app on this stack that starts and shows a simple start page" | `internal/httpapi/project_setup.go` |
| Builders | No design guidance. They look at a change in a browser to see that it works | `internal/orchestration/prompts.go` `browserCheckImplement` |
| Review | "Request changes only for defects and missed requirements; put polish in non-blocking notes" | `prompts.go` (review) |
| Where the look is kept | Nowhere. The README, ADRs and `ARCHITECTURE.md` are kept in the repository and read by every agent; the look has no such file | `prompts.go` (project docs) |
| On a phone | A deployed app opens at its own address in the phone's one window, and Commitarium lays a round back button over its top-left corner. It covers the app's title | `desktop/src-tauri/src/apps.rs` `BACK_BUTTON`, `open_live_in_main` |
| Mayka's button | It lives on Commitarium's own app page, which frames the preview. Since the Apps page opens the deployed app (#319), the user never sees that page, so the button is gone | `desktop/src/views/AppWindow.tsx` |

Seen in the two apps on 2026-12-19: the back button over "Saturday",
"Month" and "Grocery List"; a camera emoji on Grocery List's add row after
the user asked for no emoji icons; Our Week's task rows cramped, with
titles wrapped and a stray small circle.

## What changes

### Part A: research, whenever it helps

Mayka's rules stop steering her away from research. She uses it whenever an
outside look would make the work better: facts, how other apps solve a
problem, what people praise or complain about in their reviews, a library
or a pattern worth choosing. When to use it is her judgment. What stays: no
research for what she knows well, and what is the user's to choose is still
asked.

### Part B: every app gets a design direction

1. **UX research when an app starts.** For a new app with a screen, Mayka
   researches apps of its kind: what the good ones do, what their users
   complain about in reviews, and the patterns people expect. It adds no
   round of questions: she starts it when she knows what the app is, says
   so in a line, and proposes the app when it is back, a few minutes later.
   "Just build it" skips the wait.
2. **A design brief, kept in the repository.** The findings become
   `docs/DESIGN.md`: the direction in a few sentences (what the app should
   feel like, and why that fits its purpose), palette, type, density, the
   key interactions, icons (outline, never emoji), and the pitfalls to
   avoid. The vision holds it (`design`) until the setup writes the file;
   from then on the file is the copy agents read and keep true. It names
   the component library and the icon set the app is built
   with, chosen to fit the stack and the direction from the well-known
   ones (for a React app, the likes of shadcn/ui or Radix): well-made,
   accessible parts, without Commitarium keeping a kit of its own. It is written when the app is scaffolded, from `app_brief`.
   Mayka lists the direction among her assumptions, where the user can
   correct it. Nothing waits on that: an app the user asked for is made and
   built at once, as today, and a correction later is a work order that
   changes the brief and the screens.
   The brief ends with "What we learned": the research in a few lines (what
   similar apps do well, what their users complain about) with its sources.
   The Vision page shows the brief under the plan, read from the file, so
   the user sees the direction and the research without opening the
   repository.
3. **The look is built first.** The plan's first item, the shared
   foundation every feature builds on, starts with the look: the design
   system from `docs/DESIGN.md` (colours, type, the shared parts every
   screen uses), shown on the main page. It is part of the foundation, not
   an item before it, so the features still build side by side (ADR-037).
   The setup already gives the start page the brief's direction and sets
   up the library it names.
4. **Builders follow it; review checks it.** Agents read `docs/DESIGN.md`
   as they read the ADRs. A screen that goes against it is a defect, not
   polish, and the reviewer looks at the screen in the browser to judge it.
5. **Feedback on the look lands in the brief.** When the user says how the
   app should look, or sends pictures of other apps, the work order changes
   `docs/DESIGN.md` along with the screens, so the next work order keeps to
   it.
6. **The baseline for any phone screen**, in the brief by default: respect
   the device's safe areas, keep controls reachable with a thumb, and never
   rely on anything Commitarium lays over the page.
7. **Mayka looks, at moments that make sense** (decided 2026-12-19, after
   Plant Pal). Its screens held to the brief, but nine of sixteen work
   orders had no reviewer, and the reviews that ran read code, not screens.
   So the look is checked on the running app, not per work order: after a
   batch of screen work has merged, and before she says a new app is ready,
   Mayka sends a testing helper (HELPERS_PLAN H6) to a test copy, with the
   brief's essentials in its brief. It opens every screen and state at the
   widths the brief names (B.9), light and dark, and reports each break
   with a screenshot; she turns breaks into work orders.
8. **A test copy fills itself with sample data.** The host sets
   `COMMITARIUM_SAMPLE_DATA=1` in every container of a test copy (the
   development build: the preview, a test preview, a preview check), never
   in the real app, on a server or on the user's computer. The app then
   fills an empty store with made-up data that shows every state its
   screens have; work orders that add a screen or a state keep it current.
   Without it the check sees one plant that is not due.
9. **The brief says where the app is used** (decided 2026-12-19): on a
   phone, on a computer, or both, and which parts are mainly for which when
   they differ (logging time on the phone, reports at a desk). Mayka writes
   it from what the user said and shows it among her assumptions; it is
   never a question of its own, and when nothing says, it is both. Builders
   and every check of the look use those widths: a phone's and a computer's
   by default, and a part given to one is held to the brief there and need
   only stay usable at the other. A tablet is not checked by default: when
   the user says a screen looks wrong on one, the work order that fixes it
   adds the tablet to the brief, and it is built and checked for from then
   on.

### Part C: Commitarium's phone bar

Commitarium stops laying buttons over apps. On a phone a deployed app sits
under a thin Commitarium bar with the way back and Mayka's button, and the
app's page starts below it. The app is never covered, needs to know nothing
about Commitarium, and looks the same opened in a browser.

- **Mayka's button** opens the project's chat. It is in the bar for every
  app the user owns, deployed or preview.
- **How the bar is drawn** needs a short trial first. The phone has one
  window, and the deployed app loads in it at its own address, so the bar
  cannot be part of Commitarium's page. The first choice is a native bar
  with the web view made shorter beneath it (iOS and Android each). If
  that proves not to work, the choice comes back to the user before
  anything else is built.
- **The trial (D6), 2026-12-19:** it works on iOS with the first approach
  tried. The bar is a native view over the top of the screen, and the
  view controller's safe area grows by its height, so a page starts below
  it whether or not it handles safe areas itself
  (`desktop/src-tauri/src/app_bar_ios.rs`). Mayka's button opens the
  project's chat full screen; closing it reopens the app. The swipe in
  from the left edge that the round button had is gone on iOS for now.
  Android keeps the round button until its own bar is built.
- **On a computer** the deployed app has a window of its own; whether
  Mayka's button is missing there too is checked in the same step.

## Steps

| Step | What | Size |
|---|---|---|
| D1 | Part A: widen the research rule (`turn.go`, `planning.go`) | Small, instructions only |
| D2 | Part B.1–B.2: UX research on new apps; `app_brief` carries the design direction; the scaffold writes `docs/DESIGN.md` | Small to medium |
| D3 | Part B.3: the plan's foundation item starts with the look | Small |
| D4 | Part B.4–B.6: builders read `docs/DESIGN.md`; review treats a break with it as a defect; feedback on the look updates it | Small |
| D5 | Live test: make one new app, and ask for a look change on Our Week | The user |
| D6 | Part C trial: a native bar over a shortened web view, on iOS first | Half a day; report back |
| D7 | Part C: the bar with back and Mayka's button, iOS and Android; the round button removed | Medium |
| D8 | Live test on the phone | The user |

D1–D4 are one pull request: they are instructions, with their tests and
`docs/MAYKA_SCENARIOS.md`. D6–D7 are a second one. They do not depend on
each other.

## Open questions

1. **Research on every new app, or by her judgment?** Proposed: every app
   people will use on a screen; she may skip it for a throwaway tool. It
   costs one research run, a few minutes and some usage, per new app.
2. **Existing apps.** Our Week and Grocery List have no `docs/DESIGN.md`.
   Proposed: no automatic change; the next time the user asks Mayka for a
   look change, that work order writes the file. Built so: agents write a brief
   only when the goal is about the look, and review holds screens to a
   brief only where the project has one.
3. **Pictures the user sends.** Answered: a picture named in a work order's
   goal is copied into the agents' checkout and shown to them
   (`internal/orchestration/attachments.go`). Mayka is told to name the
   pictures in the work order.
4. **The bar's height.** A bar takes about 44 points from every app screen.
   Proposed: accept it; it is what makes the app safe from being covered.

## Later, decided after D5

- **A design agent.** If a builder following the brief is not enough, the
  "Give the app its look" item and the look check in review go to a
  designer role with a model of its own in the model guide. Nothing in
  this plan has to change for it.
- **What the user likes carries over.** This comes with the plan, not
  later: Mayka remembers what the user likes and dislikes in a look (her
  memory, scope "you") and the next brief starts from it.
- **Start from a Marketplace app.** Once the Marketplace holds more apps,
  a new app could start from one that already does the same job, then be
  restyled to the user's direction and changed to what they need. Not
  planned here; it waits for a fuller Marketplace.

## Out of scope

- A component kit, Commitarium's or the user's own, that apps start from.
  Each app gets a direction of its own, built from an existing library.
- Redesigning Our Week and Grocery List as part of this work.
