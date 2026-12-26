# ADR-043: A plan is something Mayka makes, not a mode

- Status: Accepted (replaces the switch of [ADR-039](0039-planning-is-a-mode-of-the-chat.md); its written plan, slices and Build it stand)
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

- **No mode to switch.** Mayka opens a plan herself with `start_planning`
  when the user asks for one or the work is too big or vague to build
  without it. It is taken at once, without a card, and only in a turn that
  answers the user's message. The user asks for a plan in words.
- **An open plan is still a state.** While it is open, her turns in that
  chat use the planning contract with its required plan, which is what keeps
  the plan written.
- **The gate is real.** While a project's plan is open, or she opens one
  in the same reply, work she would take on her own there (a new or started
  work order, a preview or stack set-up) is kept as a card for the user that
  says why, whatever her say. Not held: what the user asked for in their
  message (`asked`), a work order they asked her about before (its start
  after a brief, or after it went back to Ready), the items of a goal they
  handed her, and work already running. A set-aside plan holds nothing.
  It becomes a card rather than a refusal so that nothing is lost or
  retried in a loop, and the user can still say yes.
- **One plan, where it is.** She opens a plan only while the project has
  none open; a plan open in another chat is moved by the user, from the
  Plan card. A "Plan this first?" card stored from before stays a card.
- **The open plan is always in sight**, pinned above the message box with
  Open, Build it and a way to drop it, so a forgotten plan cannot quietly
  hold a project.
- **Planning tools, not planning steps.** Questions, research, mockups for
  anything the user will see, and design research are hers to offer where
  they help and the user's to ask for. Her brief names them; nothing orders
  them. A mockup is a helper's image of the screen in the app's own look,
  revised as the user reacts and named in the written plan.
- Build it still locks the plan and raises the project to Build everything.
  Planning stays in a project's own chats in Developer mode.

## Consequences

- The "Start plan mode" card, the plan switch, `/plan` as a toggle and the
  "Planning" pill go away in the app.
- Her judgement decides when a plan is in order. She will sometimes build
  what the user wanted to talk through first; "stop, let's plan this" always
  works.
- The gate is checked when she proposes work, not when an earlier proposal
  is applied: work she queued before the plan opened still starts.
- Her whole brief is cut at 64 KiB without a test to say so; the planning
  brief now leaves about 9 KiB of room.
