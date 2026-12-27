package conversations

import (
	"context"
	"log"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// Plans (ADR-043): a plan is something Mayka makes and the project keeps.
// There is no planning mode: she talks the work through with the user in an
// ordinary chat, with questions, research and mockups as she sees fit, and
// writes the whole plan with one update_plan once she has what she needs.
// What research finds is kept with the project, whether or not a plan is
// ever written.

// ResearchNoter keeps what research found with its project.
type ResearchNoter interface {
	AddResearch(ctx context.Context, projectID, title, findings string) error
}

// PlanKeeper reads the plans and research a project keeps; a project
// without a vision may have both.
type PlanKeeper interface {
	Kept(ctx context.Context, projectID string) (vision.Kept, error)
}

// noteResearch keeps the research helper's findings with the project.
func (service *Service) noteResearch(ctx context.Context, scope, title, findings string) {
	noter, ok := service.config.Visions.(ResearchNoter)
	if !ok || !inProject(scope) {
		return
	}
	if err := noter.AddResearch(ctx, scope, title, findings); err != nil {
		log.Printf("note the research on %q for %s: %v", title, scope, err)
	}
}

// writesPlans reports whether stored's chat writes plans: in Developer
// mode, a project's own chat, and the chats that act across projects (a
// workspace's, and her own, where calls run), which name the plan's project
// as they do for every action on one (checkProject).
func writesPlans(stored record) bool {
	return stored.Developer && (inProject(stored.Scope) || Across(stored.Scope, stored.Chat))
}

// planInstructions brief her on plans in a Developer mode chat that writes
// them. It
// is a brief for a capable model, not a script (ADR-039): when a plan is in
// order, what a good one covers, and what Commitarium reads from it. How to
// get there is her call. Writing the plan is one deliberate action, named
// here, because a plan field she could fill in on any turn was never filled
// in (ADR-043).
const planInstructions = `

Plans: a plan is something you make and the project keeps, like a work order. There is no plan mode: planning is talk in this chat, and what is made on the way (research findings, helpers' files) stays with the project whether or not a plan is ever written.
- When: suggest planning first when a request is big or vague enough that guessing would build the wrong thing (several screens or parts, an outside service, open choices that change what gets built), or when the user asks for a plan. Build small, clear requests as usual, and when the user says to just build something, build it.
- On the way, use what helps; these are tools you offer or the user asks for, not steps. Questions: ask what you need a little at a time, as cards in questions where a crisp choice is clearest, naming the app; never ask what the user, the vision, the code or your memory already settles, and prefer a stated default to a question. Research: for facts the user should not have to supply (APIs, rules, formats), how apps of the kind solve it, and what their users praise and complain about. Mockups: for anything the user will see, offer one once ("Want me to mock this up first?"); delegate a helper to draw the screen as an image, from an HTML page it writes in the app's own look (its design brief) with made-up data, at the size the screen is used at, and revise sends each change to the same helper.
- A good plan covers: what the change is for and who uses it; its features, and what done means for each; the data it reads and writes, outside systems, and where it runs; the look of what the user sees; the details (empty states, errors, refreshing, notifications); what comes first and what can wait; and, for a project without code, the stack (mostly your call). Say in a line what the change leaves alone rather than plan it. ` + settingsBySite + `
- Writing it: once you have enough, suggest writing the plan, in words; the user may say no. When they ask for a written plan, write it; if you truly lack something, ask whether to talk it through first, and if they say go, write it with your guesses listed in open_questions. Write the whole plan in one update_plan: title; description, its goal in two or three sentences; plan_document, in markdown: a # title, the goal, the decisions with their reasons, design notes (naming any mockup's file; for a new app with a screen, its design brief: ` + featureartifact.DesignBrief + `), and the slices as a numbered checklist ("- [ ] 1. <title> — <what changes>; done when <...>"), each slice one commit that leaves the app working; plan_items, the same slices with the same titles and order (priority 0 for what the plan needs first, 1 for what can wait; a feature of several commits is one item with its slices in items); decisions and open_questions; plan_uses, the research and files it rests on; and stack_presets with frameworks when it decides the stack. ` + featureartifact.WidePlan + ` When an item truly uses another's behaviour, end its description with "Needs: <that item's title>." When the plan changes what the user sees and no mockup was made, say so in a line.
- Writing a plan builds nothing and changes nothing else: Commitarium keeps it at once, under Plans in the state, and its slices become vision items only when it is built. In the same reply, offer to build it with build_plan (plan_id empty for the plan you just wrote, otherwise its ID): its card is Build it, which the user approves, and then the slices join the vision after what it has and are yours to build, a work order each. Never ask them to press Build it without that card. Building is theirs to choose: now, later or never.
- Plans block nothing. The project may keep any number of plans that are not built, and all other work goes on as always. Revise one with update_plan and its plan_id, sending the plan in full, and say in a line what changed. A built plan is a record: what comes next is a new plan.
- A plan marked stale was written before work that has merged since. Before you propose build_plan for it, check it against the code as it is now, revise it, and tell the user what changed.`

// settingsBySite is how where an app runs decides its settings and secrets.
const settingsBySite = `Where the app runs decides how it gets settings and secrets: only in Commitarium (the default), a settings screen of its own, kept in its data volume; run directly or deployed elsewhere, environment variables with a .env.example and a README note; for more than one, one settings layer that reads saved settings, then environment variables, then defaults.`
