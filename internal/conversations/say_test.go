package conversations

import (
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

func limitAction(kind featureartifact.AssistantActionType, change func(*featureartifact.AssistantAction)) Action {
	action := featureartifact.AssistantAction{Type: kind, Reason: "Because", Take: true}
	if change != nil {
		change(&action)
	}
	return Action{ID: "act_1", Status: ActionProposed, AssistantAction: action}
}

// The hard limits stop what is never Mayka's to take, whatever her say
// (ADR-041), and say why in plain words; everything else is hers.
func TestHardLimits(t *testing.T) {
	theirs := Limits{Theirs: "Dark mode"}
	for _, test := range []struct {
		name   string
		action Action
		limits Limits
		want   string
	}{
		{"her own start", limitAction(featureartifact.AssistantStartWorkOrder, nil), Limits{}, ""},
		{"a premium model", limitAction(featureartifact.AssistantCreateWorkOrder, nil),
			Limits{Premium: []string{"claude-fable-5-1"}}, "it uses claude-fable-5-1, which needs your approval."},
		{"the user's work order", limitAction(featureartifact.AssistantStartWorkOrder, nil), theirs,
			"“Dark mode” is your work order, so it waits for you."},
		{"the user's work order, asked for in the chat", limitAction(featureartifact.AssistantStartWorkOrder,
			func(action *featureartifact.AssistantAction) { action.Asked = true }), theirs, ""},
		{"closing the user's work order unasked", limitAction(featureartifact.AssistantCloseWorkOrder, nil), theirs,
			"“Dark mode” is your work order, so it waits for you."},
		{"closing the user's work order they asked her to close", limitAction(featureartifact.AssistantCloseWorkOrder,
			func(action *featureartifact.AssistantAction) { action.Asked = true }), theirs, ""},
		{"back to Ready when the user asked", limitAction(featureartifact.AssistantRecoverWorkOrder,
			func(action *featureartifact.AssistantAction) { action.How, action.Asked = "back_to_ready", true }), Limits{}, ""},
		{"closing her own work", limitAction(featureartifact.AssistantCloseWorkOrder, nil), Limits{}, ""},
		{"merging on her own idea", limitAction(featureartifact.AssistantMergeWorkOrder, nil), Limits{},
			"merging it waits for your word."},
		{"merging when the user said to", limitAction(featureartifact.AssistantMergeWorkOrder,
			func(action *featureartifact.AssistantAction) { action.Asked = true }), Limits{}, ""},
		{"merging work handed to her", limitAction(featureartifact.AssistantMergeWorkOrder, nil),
			Limits{Handed: true}, ""},
		{"merging the user's own work order, though handed", limitAction(featureartifact.AssistantMergeWorkOrder, nil),
			Limits{Handed: true, Theirs: "Dark mode"}, "“Dark mode” is your work order, so it waits for you."},
		{"a new app", limitAction(featureartifact.AssistantCreateApp, nil), Limits{},
			"a new app or project waits for your approval."},
		{"a project to plan", limitAction(featureartifact.AssistantPlanProject, nil), Limits{},
			"a new app or project waits for your approval."},
		{"building the plan", limitAction(featureartifact.AssistantBuildPlan, nil), Limits{},
			"building the plan waits for your word."},
		{"building the plan though she holds handed work", limitAction(featureartifact.AssistantBuildPlan, nil),
			Limits{Handed: true}, "building the plan waits for your word."},
		{"building the plan when the user said to", limitAction(featureartifact.AssistantBuildPlan,
			func(action *featureartifact.AssistantAction) { action.Asked = true }), Limits{}, ""},
		{"taking a goal", limitAction(featureartifact.AssistantStartAutopilot, nil), Limits{},
			"handing Mayka that work waits for your word."},
		{"taking a goal though she holds handed work", limitAction(featureartifact.AssistantStartAutopilot, nil),
			Limits{Handed: true}, "handing Mayka that work waits for your word."},
		{"taking a goal when the user said to", limitAction(featureartifact.AssistantStartAutopilot,
			func(action *featureartifact.AssistantAction) { action.Asked, action.Priority = true, AllPriorities }), Limits{}, ""},
		{"writing a plan is hers", limitAction(featureartifact.AssistantUpdatePlan, nil), Limits{}, ""},
		{"a deploy", limitAction(featureartifact.AssistantDeployApp, nil), Limits{Handed: true},
			"changes on the server wait for your approval."},
		{"Homelab", limitAction(featureartifact.AssistantSetHomelab, nil), Limits{Handed: true},
			"changes on the server wait for your approval."},
		{"back to Ready on her own idea", limitAction(featureartifact.AssistantRecoverWorkOrder,
			func(action *featureartifact.AssistantAction) { action.How = "back_to_ready" }), Limits{},
			"sending work back to Ready needs your approval."},
		{"back to Ready, work handed to her", limitAction(featureartifact.AssistantRecoverWorkOrder,
			func(action *featureartifact.AssistantAction) { action.How = "back_to_ready" }), Limits{Handed: true}, ""},
		{"another recovery of work not handed to her", limitAction(featureartifact.AssistantRecoverWorkOrder,
			func(action *featureartifact.AssistantAction) { action.How = "continue" }), Limits{}, ""},
		{"her say", limitAction(featureartifact.AssistantSetSay, nil), Limits{}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := HardLimit(test.action, test.limits); got != test.want {
				t.Fatalf("HardLimit = %q, want %q", got, test.want)
			}
		})
	}
}

// An action she takes applies and one she asks for stays a
// card; a taken one a hard limit stops is left for the user with the reason
// on its card (ADR-041).
func TestTakenActionsApplyAndAskedOnesStayCards(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects = gapProjects{}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_users", Title: "Dark mode", State: feature.StateDraft, CreatedBy: feature.CreatedByUser},
	}}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	card := func(id string, action featureartifact.AssistantAction, premium ...string) Action {
		action.Reason = "Because"
		return Action{ID: id, Status: ActionProposed, AssistantAction: action, Premium: premium}
	}
	stored.Actions = append(stored.Actions,
		card("act_brief", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Sort",
			Steps: "quick", Take: true}),
		card("act_asked", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Filter",
			Steps: "quick"}),
		card("act_premium", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Rewrite",
			Steps: "full", Take: true}, "claude-fable-5-1"),
		card("act_users", featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder,
			WorkOrderID: "fea_users", Take: true}),
	)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_brief" {
		t.Fatalf("applied %+v err=%v, want only the action she took", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	left := map[string]string{}
	for _, action := range conversation.Actions {
		if action.ID == "act_asked" && (action.AutoTried || action.LeftForUser) {
			t.Fatalf("the action she asked for = %+v, want an untouched card", action)
		}
		if action.LeftForUser {
			left[action.ID] = action.LeftReason
		}
	}
	if left["act_premium"] != "It uses claude-fable-5-1, which needs your approval." ||
		left["act_users"] != "“Dark mode” is your work order, so it waits for you." || len(left) != 2 {
		t.Fatalf("left for the user = %v", left)
	}
	if last := conversation.Messages[len(conversation.Messages)-1]; !strings.HasPrefix(last.Text, "Mayka left") {
		t.Fatalf("last note = %q", last.Text)
	}
}

// Her turn's say is always taken, and a server card never: the user's app
// applies those it was asked for.
func TestATurnTakesItsSayAndNeverAServerCard(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Features = &featuresStub{}
	if _, err := service.Send(t.Context(), "prj_test", "Just build it all, but never deploy", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Noted.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantSetSay, Reason: "The user said so", Asked: true,
				Words: "Never deploy."},
			{Type: featureartifact.AssistantSetHomelab, Reason: "Asked", How: "on", Take: true},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil || len(conversation.Actions) != 2 {
		t.Fatalf("actions = %+v err=%v", conversation.Actions, err)
	}
	if !conversation.Actions[0].Take || conversation.Actions[1].Take {
		t.Fatalf("take = %t, %t; want the say taken and the server card asked for",
			conversation.Actions[0].Take, conversation.Actions[1].Take)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].Type != featureartifact.AssistantSetSay {
		t.Fatalf("applied %+v err=%v, want the say", apply, err)
	}
}

// Her words are kept with the project and shown in her state; there is no
// level beside them (ADR-044).
func TestHerSayIsKeptAndDescribed(t *testing.T) {
	service, _ := newTestService(t)
	if say := service.SayOf("prj_test"); say.Words != "" {
		t.Fatalf("a new project's say = %+v", say)
	}
	if err := service.SetSay(t.Context(), "prj_test", "  Advise only, change nothing.  "); err != nil {
		t.Fatal(err)
	}
	if err := service.SetSay(t.Context(), TopLevel, "Anything"); err == nil {
		t.Fatal("the top level kept a say")
	}
	if err := service.SetSay(t.Context(), "prj_test", strings.Repeat("x", featureartifact.MaxSayWordsBytes+1)); err == nil {
		t.Fatal("kept words past the bound")
	}
	say := service.SayOf("prj_test")
	if say.Words != "Advise only, change nothing." || say.UpdatedAt.IsZero() {
		t.Fatalf("say = %+v", say)
	}
	// A chat's write keeps it.
	if _, err := service.Send(t.Context(), "prj_test", "Hello", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if conversation, _ := service.Get(t.Context(), "prj_test"); conversation.Say == nil ||
		conversation.Say.Words != "Advise only, change nothing." {
		t.Fatalf("the conversation's say = %+v", conversation.Say)
	}
	describer := StateDescriber{Projects: modeProjectsStub{}, Agents: agentsStub{}, Say: service.SayOf}
	state, err := describer.Describe(t.Context(), "prj_test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state, "Your say here, how the user likes you to work: Advise only, change nothing.") {
		t.Fatalf("state = %s", state)
	}
	for _, gone := range []string{"Ask first", "Build everything", "How much you do here"} {
		if strings.Contains(state, gone) {
			t.Fatalf("the state still names a level (%q): %s", gone, state)
		}
	}
}

// Only the user's message asks for an action: a turn woken by events cannot
// mark one asked and so take over the user's work order (ADR-041).
func TestAnEventTurnAsksForNothing(t *testing.T) {
	for _, test := range []struct {
		name  string
		start func(service *Service) error
		want  bool
	}{
		{"the user's message", func(service *Service) error {
			_, err := service.Send(t.Context(), "prj_test", "Get Dark mode going", "msg-1")
			return err
		}, true},
		{"an event", func(service *Service) error {
			if err := service.Wake(t.Context(), "prj_test", "Note", "Dark mode is not started."); err != nil {
				return err
			}
			return service.wakeChats(t.Context(), "prj_test")
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, worker := newTestService(t)
			service.config.Features = &featuresStub{}
			if err := test.start(service); err != nil {
				t.Fatal(err)
			}
			worker.finish(workerhttp.TerminalResult{
				Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "On it.",
				AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
					{Type: featureartifact.AssistantStartWorkOrder, Reason: "Asked", WorkOrderID: "fea_users",
						Take: true, Asked: true},
				}},
			})
			conversation, err := service.Get(t.Context(), "prj_test")
			if err != nil || len(conversation.Actions) != 1 {
				t.Fatalf("actions = %+v err=%v", conversation.Actions, err)
			}
			if got := conversation.Actions[0].Asked; got != test.want {
				t.Fatalf("asked = %t, want %t", got, test.want)
			}
		})
	}
}

// Her say follows the user: a turn woken by events records none, whatever
// its words (ADR-041).
func TestAnEventTurnLeavesHerSayAlone(t *testing.T) {
	woken := func(service *Service) error {
		if err := service.Wake(t.Context(), "prj_test", "Note", "Dark mode merged."); err != nil {
			return err
		}
		return service.wakeChats(t.Context(), "prj_test")
	}
	for _, test := range []struct {
		name      string
		start     func(service *Service) error
		wantCount int
	}{
		{"the user's message", func(service *Service) error {
			_, err := service.Send(t.Context(), "prj_test", "Skip P1.3 for now", "msg-1")
			return err
		}, 1},
		{"an event", woken, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, worker := newTestService(t)
			if err := test.start(service); err != nil {
				t.Fatal(err)
			}
			worker.finish(workerhttp.TerminalResult{
				Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Noted.",
				AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
					{Type: featureartifact.AssistantSetSay, Reason: "Say", Words: "Skip P1.3.", Take: true},
				}},
			})
			conversation, err := service.Get(t.Context(), "prj_test")
			if err != nil || len(conversation.Actions) != test.wantCount {
				t.Fatalf("actions = %+v err=%v", conversation.Actions, err)
			}
			if test.wantCount == 1 && (conversation.Actions[0].Words != "Skip P1.3." || !taken(conversation.Actions[0])) {
				t.Fatalf("her say = %+v, want it taken with her words", conversation.Actions[0])
			}
		})
	}
}

// Finishing work without the user is only ever handed to her: a new work
// order keeps finish when the user's own message asked for it, and loses it
// when she marked it herself or a turn events woke proposed it (ADR-044).
// Taking a goal follows the user's word the same way.
func TestOnlyAnAskedWorkOrderKeepsFinish(t *testing.T) {
	service, _ := newTestService(t)
	now := time.Now()
	create := func(asked bool) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Because",
			Title: "Sorting", Steps: "quick", Take: true, Finish: true, Asked: asked}
	}
	admitted := func(role string, proposed featureartifact.AssistantAction) Action {
		t.Helper()
		stored := record{Conversation: Conversation{Scope: "prj_test"}, LastTurn: &turnInput{Role: role}}
		if reason := service.admit(t.Context(), &stored, proposed, "act_1", "msg_1", now); reason != "" {
			t.Fatal(reason)
		}
		return stored.Actions[0]
	}
	if action := admitted("user", create(true)); !action.Finish || !action.Asked || !action.Take {
		t.Fatalf("asked for by the user: %+v", action.AssistantAction)
	}
	if action := admitted("user", create(false)); action.Finish || !action.Take {
		t.Fatalf("her own idea: %+v, want finish cleared and the action still taken", action.AssistantAction)
	}
	if action := admitted("event", create(true)); action.Finish || action.Asked {
		t.Fatalf("from a turn events woke: %+v", action.AssistantAction)
	}

	goal := featureartifact.AssistantAction{Type: featureartifact.AssistantStartAutopilot, Reason: "Finish P1",
		Priority: 1, Take: true}
	if action := admitted("user", goal); taken(action) || HardLimit(action, Limits{}) == "" {
		t.Fatalf("a goal she thought of: %+v, want a card", action.AssistantAction)
	}
	goal.Asked, goal.Take = true, false
	if action := admitted("user", goal); !taken(action) || HardLimit(action, Limits{}) != "" {
		t.Fatalf("a goal the user's message asked for: %+v, want it taken", action.AssistantAction)
	}
	if action := admitted("event", goal); taken(action) || action.Asked {
		t.Fatalf("a goal from a turn events woke: %+v, want a card", action.AssistantAction)
	}
}
