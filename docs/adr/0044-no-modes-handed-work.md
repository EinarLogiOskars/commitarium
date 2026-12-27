# ADR-044: No modes: what the user asks for, Mayka finishes

- Status: Accepted (replaces the level of [ADR-041](0041-one-mayka-with-her-own-say.md); her words, take or ask, and the hard limits stand)
- Date: 2026-12-27

## Context

ADR-041 gave Mayka's say a level per project and workspace: Ask first or
Build everything. The level was a switch the user had to manage, and it was
blunt. One project could not hold both a large feature she builds for two
days on her own and a small change the user wants to do together with her:
under Build everything the small change merged by itself, and under Ask
first the large feature stopped at every merge. Building a plan flipped the
whole project to Build everything and left it there.

The user already says which one they mean every time they talk to her.

## Decision

- **One rule instead of two levels.** What the user asked for, Mayka
  finishes, merging included, however long it takes. What she thinks of
  herself, she asks about first.
- **The say is her words only.** Each project and workspace keeps how the
  user likes her to work, in her own words ("ask me before every merge",
  "advise only", "deploy after each change"). `set_say` records words; there
  is no level to set, in the chat or in settings.
- **Work is handed over, not a project.** Two facts say what is hers to
  finish:
  - *A goal.* The open vision items the user handed her: a plan they built
    (Build it, or their word), a new app's whole vision at the end of its
    launch, or a priority or the rest of the vision (`start_autopilot`, from
    the Vision page or by their word). One goal holds everything handed to
    her in a project; more work joins the goal that is on. While a goal is
    on she is woken when its work is idle, and its banner shows the
    progress and Stop.
  - *A work order that merges by itself.* A work order she creates for a
    goal's item, or one the user asked for and left to her (`finish` with
    `asked` on `create_work_order`), runs to completion and merges once its
    gates pass. Any other work order of hers keeps the project's own
    policies, so its merge waits for the user's word.
- **The coordinator checks facts, never meaning.** She reads the user's
  words and marks what they asked for (`asked`, `finish`). The coordinator
  only checks what it knows as data: whether the user's own message started
  the turn (otherwise `asked` is cleared, and `finish` with it), and whether
  the work order an action acts on is handed (its merge policy, or the
  goal). It never reads text to decide. On a turn the user did start,
  whether she understood them is her judgement.
- **Hard limits that remain.** Premium models, the user's hand-made work
  orders unless asked, creating an app or a project, building a plan or
  taking a goal unless asked, merging or sending back to Ready work that is
  not handed unless asked, and everything on the server.

## Consequences

- The Project and Workspace settings lose the level; they show her words.
  `PUT /projects/{id}/assistant-mode` and the `assistant_mode` fields are
  gone, and `PUT /groups/{id}/say` takes words only. The stored columns stay
  unread.
- A project that was on Build everything holds no goal after the update:
  telling her to build the rest hands it over again.
- Stop on the goal's banner ends her driving. Work orders already running
  finish as they were created.
- An app made from a sentence still builds by itself: its project merges
  after gates by its own policy, and its launch hands her the vision.
