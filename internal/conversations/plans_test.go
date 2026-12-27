package conversations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// keptVision is a project's vision with the plans and research it keeps.
type keptVision struct {
	vision   *featureartifact.VisionPlan
	plans    []vision.PlanRecord
	research []string
}

func (stub *keptVision) Get(_ context.Context, projectID string) (vision.Vision, error) {
	if stub.vision == nil {
		return vision.Vision{}, vision.ErrNotFound
	}
	return vision.Vision{ProjectID: projectID, Plan: *stub.vision, Plans: stub.plans}, nil
}

func (stub *keptVision) Kept(context.Context, string) (vision.Kept, error) {
	return vision.Kept{Plans: append([]vision.PlanRecord{}, stub.plans...)}, nil
}

func (stub *keptVision) AddResearch(_ context.Context, projectID, title, findings string) error {
	stub.research = append(stub.research, projectID+": "+title+": "+findings)
	return nil
}

func sharingPlan() featureartifact.AssistantAction {
	return featureartifact.AssistantAction{
		Type: featureartifact.AssistantUpdatePlan, Reason: "The user asked for a plan", Title: "Sharing",
		PlanDocument: "# Sharing\n\n- [ ] 1. Share links", PlanItems: []featureartifact.PlanItem{{Title: "Share links"}},
	}
}

// There is no plan mode: a Developer mode project chat is briefed on plans
// in its ordinary turn, writes one with a single update_plan that is hers
// to take, and offers to build it with a card. Research is kept with the
// project though nothing is being planned.
func TestAPlanIsWrittenInAnOrdinaryTurn(t *testing.T) {
	service, worker := newTestService(t)
	ctx := t.Context()
	visions := &keptVision{}
	service.config.Visions = visions
	if _, err := service.Send(ctx, "prj_test", "Hello", "msg-0"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(worker.puts[0].Instructions, "Write the whole plan in one update_plan") {
		t.Fatal("a chat outside Developer mode is briefed on plans")
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: "Here is a plan.", AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{sharingPlan()}}})
	if conversation, err := service.Get(ctx, "prj_test"); err != nil || len(conversation.Actions) != 0 {
		t.Fatalf("a plan written outside Developer mode = %+v, %v", conversation.Actions, err)
	}

	if err := service.SetDeveloperMode(ctx, "prj_test", true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(ctx, "prj_test", "Plan sharing for me", "msg-1"); err != nil {
		t.Fatal(err)
	}
	put := worker.puts[len(worker.puts)-1]
	if put.OutputContract != workerhttp.OutputContractAssistantTurn {
		t.Fatalf("contract = %q, want the ordinary turn's", put.OutputContract)
	}
	for _, want := range []string{"There is no plan mode", "several screens or parts, an outside service",
		"Build small, clear requests as usual", "these are tools you offer or the user asks for, not steps",
		"Want me to mock this up first?", "suggest writing the plan, in words; the user may say no",
		"ask whether to talk it through first", "Write the whole plan in one update_plan",
		"offer to build it with build_plan", "Never ask them to press Build it without that card",
		"Plans block nothing", "its plan_id, sending the plan in full", "A plan marked stale",
		"Where the app runs decides how it gets settings and secrets"} {
		if !strings.Contains(put.SystemPrompt, want) {
			t.Fatalf("the Developer mode turn lacks %q", want)
		}
	}
	for _, gone := range []string{"start_planning", "A plan is open", "every reply carries it in plan"} {
		if strings.Contains(put.Instructions, gone) {
			t.Fatalf("the turn still says %q", gone)
		}
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: "Here is the plan. Shall I build it?", AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			sharingPlan(), {Type: featureartifact.AssistantBuildPlan, Reason: "Offer to build it", Take: true},
		}}})
	conversation, err := service.Get(ctx, "prj_test")
	if err != nil || len(conversation.Actions) != 2 {
		t.Fatalf("actions = %+v, %v", conversation.Actions, err)
	}
	write, build := conversation.Actions[0], conversation.Actions[1]
	if !taken(write) || HardLimit(write, Limits{}) != "" || HardLimit(build, Limits{Builds: true}) == "" {
		t.Fatalf("the plan = %+v, its Build it = %+v", write, build)
	}
	// On a call, a spoken yes approves Build it.
	if said := saidYesTo(conversation.Actions, []string{build.ID}); len(said) != 1 {
		t.Fatalf("Build it approved aloud = %v", said)
	}

	// Once the plan is written it has an ID, and so has the offer to build
	// it from the same reply.
	if _, err := service.Resolve(ctx, "prj_test", write.ID, ActionApplied, "Wrote the plan “Sharing”.", Created{PlanID: "plan-1a2b3c"}); err != nil {
		t.Fatal(err)
	}
	conversation, _ = service.Get(ctx, "prj_test")
	if conversation.Actions[0].PlanID != "plan-1a2b3c" || conversation.Actions[1].PlanID != "plan-1a2b3c" ||
		conversation.Actions[1].Status != ActionProposed {
		t.Fatalf("after writing: %+v", conversation.Actions)
	}

	helper := Helper{ID: "rsc_1", Kind: HelperResearch, Title: "Sharing in other apps", Agent: "codex"}
	startedHelper(t, service, helper)
	if err := service.helpersChanged(ctx, "prj_test", map[string]HelperState{
		"rsc_1": {Status: HelperProposes, Turn: 1, Text: "By link.\n\nSources:\n- https://example.com/"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(visions.research) != 1 || !strings.Contains(visions.research[0], "prj_test: Sharing in other apps: By link.") {
		t.Fatalf("research = %v", visions.research)
	}
}

// Each plan has a Build it card of its own: an offer for one plan leaves
// another plan's standing, and a card settles once its plan was built some
// other way or deleted.
func TestBuildItCardsFollowTheirPlans(t *testing.T) {
	service, _ := newTestService(t)
	now := time.Now()
	stored := record{Conversation: Conversation{Scope: "prj_test", Developer: true}}
	for index, planID := range []string{"plan-a", "plan-b", "plan-a", ""} {
		id := []string{"act_1", "act_2", "act_3", "act_4"}[index]
		if reason := service.admit(t.Context(), &stored, featureartifact.AssistantAction{
			Type: featureartifact.AssistantBuildPlan, Reason: "Build it", PlanID: planID,
		}, id, "msg_"+id, now); reason != "" {
			t.Fatalf("%s: %s", id, reason)
		}
	}
	if stored.Actions[0].Status != ActionDismissed || stored.Actions[1].Status != ActionProposed ||
		stored.Actions[2].Status != ActionProposed {
		t.Fatalf("cards = %+v", stored.Actions)
	}
	everything := func(Action) bool { return true }
	if !stored.settleStale(everything, nil, nil, nil, false, map[string]bool{"plan-a": true}, now) {
		t.Fatal("nothing settled")
	}
	if b, a, unnamed := stored.Actions[1], stored.Actions[2], stored.Actions[3]; b.Result != PlanGone || !b.Settled ||
		a.Result != AlreadyBuilt || !a.Settled || unnamed.Status != ActionProposed {
		t.Fatalf("settled = %+v", stored.Actions)
	}
	// Where plans cannot be read, the cards wait.
	stored.Actions[3].PlanID = "plan-c"
	if stored.settleStale(everything, nil, nil, nil, false, nil, now) {
		t.Fatal("a card settled without knowing its plan")
	}
}

// The state always shows the vision as it is. The plans the project keeps
// are in a section of their own, with the written plan of those not built,
// and a plan written before work merged is marked stale.
func TestPlansAreDescribedApartFromTheVision(t *testing.T) {
	written := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	built := written.Add(-48 * time.Hour)
	kept := vision.Kept{
		Plans: []vision.PlanRecord{
			{ID: "plan-1", Title: "Initial plan", Status: vision.PlanBuilt, BuiltAt: &built, Document: "# Built long ago",
				Items: []featureartifact.PlanItem{{Title: "Read stock"}}},
			{ID: "plan-a1", Title: "Sharing", Status: vision.PlanNotStarted, WrittenAt: written, UpdatedAt: written,
				Document: "# Sharing\n\n- [ ] 1. Share links", Items: []featureartifact.PlanItem{{Title: "Share links"}},
				Questions: []string{"Who may share?"}, Uses: []string{"share-sheet.png"}},
			{ID: "plan-b2", Title: "Digest", Status: vision.PlanNotStarted, WrittenAt: written, UpdatedAt: written.Add(72 * time.Hour),
				Document: "# Digest\n\n" + strings.Repeat("x", maxPlanDocumentShown)},
		},
		Research: []vision.ResearchNote{{Title: "Sharing in other apps", Sources: []string{"https://example.com/"}}},
	}
	vision.MarkStale(kept.Plans, feature.LastMerged([]feature.Feature{
		{State: feature.StateCompleted, UpdatedAt: written.Add(24 * time.Hour)},
		{State: feature.StateImplementing, UpdatedAt: written.Add(96 * time.Hour)},
	}))
	var builder strings.Builder
	writeKept(&builder, kept)
	text := builder.String()
	for _, want := range []string{"### Plans", "- plan-1 “Initial plan”: built 2026-12-18\n  Slices: Read stock",
		"- plan-a1 “Sharing”: not built, stale (work has merged since it was written); written 2026-12-20, last changed 2026-12-20",
		"  Slices: Share links", "  Open questions: Who may share?", "  Uses: share-sheet.png", "- [ ] 1. Share links",
		"- plan-b2 “Digest”: not built; written 2026-12-20, last changed 2026-12-23", "…(cut)",
		"### Research kept with this project\n- Sharing in other apps (https://example.com/)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the plans lack %q:\n%.2000s", want, text)
		}
	}
	if strings.Contains(text, "# Built long ago") {
		t.Fatal("a built plan's document is in the state")
	}
	builder.Reset()
	if writeKept(&builder, vision.Kept{}); builder.Len() != 0 {
		t.Fatalf("a project without plans or research = %q", builder.String())
	}
}

// A plan that is not built changes nothing in what the project lacks: the
// facts read the vision only. A new project, whose vision has its goal and
// no items until its first plan is built, has no stack to set up yet.
func TestAnUnbuiltPlanLeavesTheProjectsFactsAlone(t *testing.T) {
	stored := record{Conversation: Conversation{Scope: "prj_test"}}
	if facts := projectFacts(projectState{}, stored); len(facts) != 1 || facts[0].Kind != factVision {
		t.Fatalf("a project without a vision lacks %+v", facts)
	}
	goalOnly := &featureartifact.VisionPlan{Statement: "Keep stock in step."}
	if facts := projectFacts(projectState{Vision: goalOnly}, stored); len(facts) != 0 {
		t.Fatalf("a new project waiting for its first plan lacks %+v", facts)
	}
	withItems := &featureartifact.VisionPlan{Statement: "Keep stock in step.", Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "read", Title: "Read stock"}}}}}
	facts := projectFacts(projectState{Vision: withItems}, stored)
	if len(facts) != 2 || facts[0].Kind != factStack || facts[1].Kind != factOpen {
		t.Fatalf("a project with a built plan lacks %+v", facts)
	}
}

func TestAProjectProposalLeavesTheQuestionsToPlanning(t *testing.T) {
	text := newAppInstructions(true)
	for _, want := range []string{"a reply proposing plan_project asks no question cards", "until they press Build it"} {
		if !strings.Contains(text, want) {
			t.Fatalf("Developer mode's new-app instructions lack %q", want)
		}
	}
	if strings.Contains(text, "planning workspace") {
		t.Fatal("the new-app instructions still send the user to the planning workspace")
	}
}

// Plans are written wherever the user talks to her about a project in
// Developer mode: a workspace's chat and her own, where calls run, write
// one for the project it names, and are briefed on plans whole.
func TestAPlanIsWrittenFromAChatAcrossProjects(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	for _, chat := range []struct{ name, scope, chat string }{
		{"a workspace's chat", "grp_shop", ""}, {"her own chat", TopLevel, OwnChat},
	} {
		in := InChat(ctx, chat.chat)
		if err := service.SetDeveloperMode(in, chat.scope, true); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Send(in, chat.scope, "Plan sharing for the API", "msg-"+chat.scope); err != nil {
			t.Fatal(err)
		}
		put := worker.puts[len(worker.puts)-1]
		for _, want := range []string{"Write the whole plan in one update_plan", "A plan marked stale"} {
			if !strings.Contains(put.SystemPrompt, want) {
				t.Fatalf("%s is not briefed on plans: lacks %q in %d bytes", chat.name, want, len(put.SystemPrompt))
			}
		}
		if strings.Contains(put.SystemPrompt, "the rest is left out to fit") {
			t.Fatalf("%s: the brief no longer fits: %d bytes", chat.name, len(put.SystemPrompt))
		}
		if !strings.Contains(put.Instructions, "update_plan names the project it is for") {
			t.Fatalf("%s is not told to name the plan's project", chat.name)
		}
		plan := sharingPlan()
		plan.ProjectID = "prj_api"
		worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
			Summary: "Here is the plan. Shall I build it?", AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
				plan, sharingPlan(),
				{Type: featureartifact.AssistantBuildPlan, Reason: "Offer to build it", ProjectID: "prj_api"},
				{Type: featureartifact.AssistantBuildPlan, Reason: "Offer to build another", ProjectID: "prj_ui"},
			}}})
		conversation, err := service.Get(in, chat.scope)
		if err != nil || len(conversation.Actions) != 3 {
			t.Fatalf("%s: actions = %+v, %v (a plan for no project is refused)", chat.name, conversation.Actions, err)
		}
		write := conversation.Actions[0]
		if write.Type != featureartifact.AssistantUpdatePlan || write.ProjectID != "prj_api" || !taken(write) {
			t.Fatalf("%s: the plan = %+v", chat.name, write)
		}
		// The plan's ID goes to the offer for the same project only.
		if _, err := service.Resolve(in, chat.scope, write.ID, ActionApplied, "Wrote the plan “Sharing”.", Created{PlanID: "plan-1a2b3c"}); err != nil {
			t.Fatal(err)
		}
		conversation, _ = service.Get(in, chat.scope)
		if conversation.Actions[1].PlanID != "plan-1a2b3c" || conversation.Actions[2].PlanID != "" {
			t.Fatalf("%s: offers = %+v", chat.name, conversation.Actions[1:])
		}
	}

	// Outside Developer mode no chat writes plans.
	stored := record{Conversation: Conversation{Scope: "grp_shop"}}
	plan := sharingPlan()
	plan.ProjectID = "prj_api"
	if reason := service.admit(ctx, &stored, plan, "act_1", "msg_1", time.Now()); !strings.Contains(reason, "Developer mode") {
		t.Fatalf("a plan from a workspace's chat outside Developer mode: %q", reason)
	}
}
