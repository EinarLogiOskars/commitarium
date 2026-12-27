# ADR-043: A plan is something Mayka makes, not a mode

- Status: Accepted (replaces the mode of [ADR-039](0039-planning-is-a-mode-of-the-chat.md); its written plan, slices and Build it stand)
- Date: 2026-12-26

## Context

ADR-039 made planning a mode of the chat: the user switches it on, or
approves Mayka's "Plan this first?" card, and switches it off again. In use
the card scrolled out of sight while she waited for it, and the switch asked
the user to manage a state that only matters to her. Questions, research and
helpers already work in every chat; the mode only added the plan itself.

Two facts shaped the replacement:

- "Nothing is built until Build it" was only an instruction. Under Build
  everything, nothing in the coordinator stopped a work order while a plan
  was open.
- A plan field that was optional on ordinary turns was tried on 2026-10-24
  and failed: she never filled it in. A required plan on every planning turn
  fixed it.

## Decision

Reshaped on 2026-12-26, the day it was written, after the user's direction.
The first version kept an open plan as a state of one chat: she opened it
with `start_planning`, her turns there used a planning contract, and the
vision held the plan's items from the start. That still made a plan a mode.
What stands:

- **No mode, and no open plan.** Planning is talk in an ordinary chat:
  questions, research, mockups, whatever helps. No plan needs to exist while
  they talk, and nothing in the coordinator knows that a project "is being
  planned".
- **A plan is a kept item.** It has a title, a goal, the written plan with
  its slices, decisions, open questions, a stack where it needs one, the
  research and files it drew on by name, and a status: not started, or
  built. A project keeps any number of plans, and any number unbuilt. An
  unbuilt plan blocks nothing and changes nothing else.
- **Written in one step.** She writes or revises a plan with one
  `update_plan` among an ordinary turn's actions, whole. It is hers to take.
  When she has enough she suggests writing the plan, in words, and the user
  may say no; when the user asks for one she writes it, and where she
  genuinely lacks something she may first ask to talk it through. "No, go
  for it" gets the plan with her guesses as its open questions.
- **Vision items only at Build it.** Building a plan is the user's word.
  The same reply that writes a plan carries `build_plan` for it. When the
  user's message said to build it ("plan it and build it", or "build it"
  for a plan already written, typed or spoken), she marks it `asked` and it
  is built at once, without a card. Otherwise it is a Build it card the
  user approves, by tap or by a spoken yes on a call, and she never builds
  a plan on her own idea, whatever her say. Only then do the plan's slices
  become vision items, in priorities after those of the vision that still have work to do
  (priorities whose items are all delivered are used again), and the plan is
  marked built with those items recorded. A Build it card always names the
  one plan it builds: the plan its own reply wrote, or one named by ID. A
  card that can name none is not kept, so no card builds a plan other than
  the one it was offered for. Building is optional and may come at any time or
  never. There is no snapshot of the vision to put back: a plan that is not
  built never touched it, and one that is not wanted is deleted. Built plans
  stay as records.
- **A stale plan is checked, not blocked.** A plan written before work
  merged is marked stale wherever it is shown. Her brief tells her to check
  it against the code as it is now, revise it, and say what changed before
  she offers to build it. Build it works all the same.
- **Research belongs to the project.** Findings are kept with the project
  whenever research finishes, whether or not a plan is ever written (from a
  workspace's chat or Mayka's own, with the project the research names);
  helpers'
  files stay where they are. A plan only names what it used, so deleting a
  plan deletes nothing else, and another plan may use the same research.
- **A new project starts the same way.** It is created with its goal as the
  vision's statement and no items, and she is woken in its chat to plan it
  toward its first plan, titled "Initial plan", with Build it.
- **Planning tools, not planning steps.** Questions, research, mockups for
  anything the user will see, and design research are hers to offer where
  they help and the user's to ask for. Her brief names them; nothing orders
  them.
- Build it still raises the project to Build everything. Plans are written
  in Developer mode, wherever the user talks to her about a project: its own
  chats, its workspace's, and her own chat, where calls run. From the last
  two the plan names its project, as every action on one does.

## Consequences

- `start_planning`, the planning turn's contract, the open and paused
  planning states, and the routes to start, pause, finish and discard
  planning are gone. A stored `start_planning` card settles without doing
  anything. Planning records stored before this are not carried over, there
  being no users yet; built plans still read.
- The app's pinned plan card, plan switch and "Planning" pill have no state
  to show. Plans become a list of the project's own, each with Build it and,
  while unbuilt, a way to delete it.
- The risk named in the context is back in a new shape: the plan is no
  longer required on every turn, so it is written only when she chooses to.
  One deliberate, named action that carries the whole plan is the
  mitigation; it has not been tried against a live model.
- The checklist of what a plan covers, tracked step by step, went with the
  planning turn. Her brief says what a good plan covers; nothing counts it.
- A workspace's chat and her own carry the brief on plans too. Her own
  chat's Developer mode turn is 58,301 bytes of system prompt with it, of
  64 KiB.
- Her whole brief is cut at 64 KiB without a test to say so. The ordinary
  Developer mode turn in a project grew from 46,810 to 51,720 bytes of
  system prompt with the brief on plans in it, leaving about 13.5 KiB.
