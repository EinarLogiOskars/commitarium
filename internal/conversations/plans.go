package conversations

import (
	"context"
	"log"
	"time"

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

// noteResearch keeps the research helper's findings with the project it was
// for: its chat's own, or the one research from a workspace's chat or
// Mayka's own named. Research for no project is kept by its chat alone.
func (service *Service) noteResearch(ctx context.Context, projectID, title, findings string) {
	noter, ok := service.config.Visions.(ResearchNoter)
	if !ok || !inProject(projectID) {
		return
	}
	if err := noter.AddResearch(ctx, projectID, title, findings); err != nil {
		log.Printf("note the research on %q for %s: %v", title, projectID, err)
	}
}

// planOfReply is the plan the reply messageID wrote for a project (its
// update_plan, by her tool or among its actions): its ID once it is
// written, or coming while that update_plan is still to be applied.
func (stored *record) planOfReply(messageID, projectID string) (planID string, coming bool) {
	for _, action := range stored.Actions {
		if action.Type != featureartifact.AssistantUpdatePlan || action.MessageID != messageID ||
			action.ProjectID != projectID {
			continue
		}
		switch {
		case action.Status == ActionApplied && action.PlanID != "":
			planID, coming = action.PlanID, false
		case action.LeftForUser:
			// It could not be written: nothing is coming until the user
			// settles it, and a build must not hang on that.
		case action.Status == ActionProposed || action.Status == ActionApplying:
			planID, coming = "", true
		}
	}
	return planID, coming
}

// PlanNotWritten is the result of a Build it card whose plan was never
// written: the update_plan of its reply failed, or is gone.
const PlanNotWritten = "The plan it was for was not written."

// dropUnboundOffers dismisses the Build it cards that name no plan and have
// none coming from their own reply, so no card can build a plan other than
// the one it was offered for. It reports whether it dismissed any.
func (stored *record) dropUnboundOffers(at time.Time) bool {
	dropped := false
	for index := range stored.Actions {
		offer := &stored.Actions[index]
		if offer.Type != featureartifact.AssistantBuildPlan || offer.PlanID != "" || offer.Status != ActionProposed {
			continue
		}
		if planID, coming := stored.planOfReply(offer.MessageID, offer.ProjectID); planID != "" {
			offer.PlanID = planID
		} else if !coming {
			offer.LeftForUser, offer.LeftReason = false, ""
			offer.Status, offer.Result, offer.UpdatedAt = ActionDismissed, PlanNotWritten, at
			dropped = true
		}
	}
	return dropped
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
- Writing a plan builds nothing and changes nothing else: Commitarium keeps it at once, under Plans in the state, and its slices become vision items only when it is built. In the same reply, add build_plan (plan_id empty for the plan you just wrote, otherwise its ID). When the user's message said to build it ("plan it and build it", or "build it" for a plan already written), set asked and it is built at once, no card. Otherwise it is the Build it card: say the plan is written and theirs to build now, later or never, and never ask them to press Build it without that card. Built, the slices join the vision after what it has and are yours to build, a work order each.
- Plans block nothing. The project may keep any number of plans that are not built, and all other work goes on as always. Revise one with update_plan and its plan_id, sending the plan in full, and say in a line what changed. A built plan is a record: what comes next is a new plan.
- A plan marked stale was written before work that has merged since. Before build_plan for it, check it against the code as it is now, revise it, and tell the user what changed.`

// planInstructionsAcross is the same brief for a workspace's chat and
// Mayka's own, which carry much else: when to plan, and how a plan is
// written and built. What a good plan covers and how to get there she knows
// as a capable model; the fields' own descriptions say what each holds.
const planInstructionsAcross = `

Plans: a plan is something you make and a project keeps, like a work order. There is no plan mode: planning is talk in this chat, and its research and helpers' files are kept whether or not a plan is written. Plans block nothing: a project keeps any number that are not built while all other work goes on.
- When: suggest planning first when a request is big or vague enough that guessing would build the wrong thing, or when the user asks for a plan; small, clear requests you build as usual. On the way, ask only what nothing settles, research what the user should not have to supply, and offer once to mock up what they will see.
- Writing it: once you have enough, suggest writing the plan; the user may say no. When they ask for one, write it; if you truly lack something, ask whether to talk it through first, and if they say go, write it with your guesses in open_questions. Write the whole plan in one update_plan, each field as it is described: every slice one commit that leaves the app working, the shared foundation first and then features that need only it, so most are built at the same time.
- Writing a plan builds nothing: Commitarium keeps it, under Plans in the state, and its slices become vision items only when it is built. In the same reply, add build_plan (plan_id empty for the plan you just wrote, else its ID): with asked when their message said to build it, it is built at once; otherwise it is the Build it card, theirs to press now, later or never.
- Revise a plan that is not built with update_plan and its plan_id, sending it in full. A plan marked stale was written before work that has merged since: before build_plan, check it against the code as it is now, revise it, and tell the user what changed.`

// planBrief is the brief on plans for a chat that writes them: in full in a
// project's own chat, and in short in one that acts across projects.
func planBrief(stored record) string {
	if inProject(stored.Scope) {
		return planInstructions
	}
	return planInstructionsAcross
}

// settingsBySite is how where an app runs decides its settings and secrets.
const settingsBySite = `Where the app runs decides how it gets settings and secrets: only in Commitarium (the default), a settings screen of its own, kept in its data volume; run directly or deployed elsewhere, environment variables with a .env.example and a README note; for more than one, one settings layer that reads saved settings, then environment variables, then defaults.`
