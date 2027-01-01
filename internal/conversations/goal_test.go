package conversations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

type visionStub struct{ plan featureartifact.VisionPlan }

func (stub *visionStub) Get(context.Context, string) (vision.Vision, error) {
	return vision.Vision{Plan: stub.plan}, nil
}

type featuresStub struct{ features []feature.Feature }

func (stub *featuresStub) List(context.Context, string) ([]feature.Feature, error) {
	return stub.features, nil
}

func TestAutopilotDrivesAGoalAndEndsWhenItIsDone(t *testing.T) {
	plan := featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{
			{ID: "log", Title: "Log a meal", FeatureID: "fea_log"},
			{ID: "list", Title: "Show the log"},
			{ID: "edit", Title: "Correct entries", FeatureID: "fea_edit"},
			{ID: "old", Title: "Already there", Done: true},
		}},
		{Level: 1, Items: []featureartifact.VisionItem{{ID: "goal", Title: "Calorie goal"}}},
	}}
	visions := &visionStub{plan: plan}
	features := &featuresStub{features: []feature.Feature{
		{ID: "fea_log", State: feature.StateCompleted}, {ID: "fea_edit", State: feature.StateDraft},
	}}
	service, worker := newTestService(t)
	service.config.Visions, service.config.Features = visions, features

	if _, err := service.StartGoal(t.Context(), "prj_test", 5); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a goal with nothing to do started: %v", err)
	}
	conversation, err := service.StartGoal(t.Context(), "prj_test", 0)
	if err != nil {
		t.Fatal(err)
	}
	goal := conversation.Goal
	if goal == nil || goal.Status != GoalActive || len(goal.Items) != 2 ||
		goal.Items[0].Label != "P0.2" || goal.Items[1].WorkOrderID != "fea_edit" {
		t.Fatalf("goal = %+v", goal)
	}
	// Handing her the same work again changes nothing.
	again, err := service.StartGoal(t.Context(), "prj_test", 0)
	if err != nil || len(again.Goal.Items) != 2 || again.Goal.Title != goal.Title || len(again.Messages) != len(conversation.Messages) {
		t.Fatalf("handed the same priority twice: %+v err=%v", again.Goal, err)
	}

	// The first look wakes the assistant to start on the goal.
	current := map[string]work{"fea_log": {State: feature.StateCompleted}, "fea_edit": {State: feature.StateDraft}}
	snapshot := func(context.Context, string) (view, error) { return view{Work: current, Plan: &visions.plan}, nil }
	if err := service.observe(t.Context(), "prj_test", snapshot); err != nil {
		t.Fatal(err)
	}
	if len(worker.puts) != 1 || !strings.Contains(worker.puts[0].Instructions, "Autopilot is on") ||
		!strings.Contains(worker.puts[0].Instructions, "P0.2 Show the log (item list): open") {
		t.Fatalf("the goal did not start a turn: %+v", worker.puts)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Starting P0.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Next", Title: "Show the log", VisionItemID: "list", Steps: "quick"},
			{Type: featureartifact.AssistantStartWorkOrder, Reason: "Next", WorkOrderID: "fea_edit", LeadModel: "claude-fable-5-1"},
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Aside", Title: "Dark mode", Steps: "quick"},
		}},
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].Title != "Show the log" {
		t.Fatalf("autopilot takes over %+v err=%v", apply, err)
	}
	conversation, _ = service.Get(t.Context(), "prj_test")
	if last := conversation.Messages[len(conversation.Messages)-1].Text; !strings.Contains(last, "claude-fable-5-1") {
		t.Fatalf("the premium action was not left for the user: %q", last)
	}
	if again, _ := service.autopilotActions(t.Context(), "prj_test"); len(again) != 0 {
		t.Fatalf("autopilot took an action over twice: %+v", again)
	}

	// Both items merge: the goal ends and the assistant reports.
	visions.plan.Priorities[0].Items[1].FeatureID = "fea_list"
	current["fea_list"] = work{State: feature.StateCompleted}
	current["fea_edit"] = work{State: feature.StateCompleted}
	if err := service.observe(t.Context(), "prj_test", snapshot); err != nil {
		t.Fatal(err)
	}
	conversation, _ = service.Get(t.Context(), "prj_test")
	if conversation.Goal.Status != GoalDone || conversation.Goal.EndedAt == nil || len(worker.puts) != 2 ||
		!strings.Contains(worker.puts[1].Instructions, "Autopilot finished: Finish P0 is done.") {
		t.Fatalf("the goal did not end: %+v puts=%d", conversation.Goal, len(worker.puts))
	}
	if strings.Contains(worker.puts[1].Instructions, "Autopilot is on.") {
		t.Fatal("the report turn still says autopilot is on")
	}
}

func TestStoppingAutopilotLeavesActionsForTheUser(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "list", Title: "Show the log"}}},
	}}}
	service.config.Features = &featuresStub{}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	if goals, err := service.ActiveGoals(t.Context()); err != nil || goals["prj_test"].Title != "Finish P0" {
		t.Fatalf("active goals = %+v err=%v", goals, err)
	}
	conversation, err := service.StopGoal(t.Context(), "prj_test")
	if err != nil || conversation.Goal.Status != GoalStopped {
		t.Fatalf("stop = %+v err=%v", conversation.Goal, err)
	}
	if apply, _ := service.autopilotActions(t.Context(), "prj_test"); len(apply) != 0 {
		t.Fatalf("a stopped autopilot applied %+v", apply)
	}
	if goals, _ := service.ActiveGoals(t.Context()); len(goals) != 0 {
		t.Fatalf("a stopped goal is still listed: %+v", goals)
	}
}

// Autopilot recovers one work order at most maxAutoContinues times across its
// blockers; the coordinator bounds each failure itself (ADR-032).
func TestAutopilotRecoversABlockedWorkOrderBoundedTimes(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "list", Title: "Show the log", FeatureID: "fea_list"}}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", State: feature.StateImplementing}}}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	continues := 0
	for turn := 1; turn <= maxAutoContinues+1; turn++ {
		if _, err := service.Send(t.Context(), "prj_test", "Go on", fmt.Sprintf("msg-%d", turn)); err != nil {
			t.Fatal(err)
		}
		worker.finish(workerhttp.TerminalResult{
			Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Retrying.",
			AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
				{Type: featureartifact.AssistantContinueWorkOrder, Reason: "Blocked", WorkOrderID: "fea_list", Guidance: "Fix it."},
			}},
		})
		if _, err := service.Get(t.Context(), "prj_test"); err != nil {
			t.Fatal(err)
		}
		apply, err := service.autopilotActions(t.Context(), "prj_test")
		if err != nil {
			t.Fatal(err)
		}
		continues += len(apply)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	if continues != maxAutoContinues || !strings.Contains(conversation.Messages[len(conversation.Messages)-1].Text, "yours to approve") {
		t.Fatalf("continues = %d, last = %q", continues, conversation.Messages[len(conversation.Messages)-1].Text)
	}
}

// Autopilot keeps a blocked goal item to itself until the assistant has
// answered without continuing it, or its continues run out.
func TestAutopilotHandlesABlockerUntilItGivesUp(t *testing.T) {
	service, worker := newTestService(t)
	plan := featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "list", Title: "Show the log", FeatureID: "fea_list"}}},
	}}
	service.config.Visions = &visionStub{plan: plan}
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", State: feature.StateImplementing}}}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	running := work{Title: "Show the log", State: feature.StateImplementing, RunID: "run_1",
		RunStatus: execution.RunStatusRunning}
	current := map[string]work{"fea_list": running}
	snapshot := func(context.Context, string) (view, error) { return view{Work: current, Plan: &plan}, nil }
	observe := func() {
		if err := service.observe(t.Context(), "prj_test", snapshot); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(actions ...featureartifact.AssistantAction) {
		worker.finish(workerhttp.TerminalResult{
			Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "On it.",
			AssistantTurn: &featureartifact.AssistantTurn{Actions: actions},
		})
		if _, err := service.Get(t.Context(), "prj_test"); err != nil {
			t.Fatal(err)
		}
	}
	block := func() time.Time {
		blockedAt := time.Now()
		current["fea_list"] = work{Title: "Show the log", State: feature.StateImplementing, RunID: "run_1",
			RunStatus: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker}
		observe()
		return blockedAt
	}
	observe()
	answer()
	if service.AutopilotHandles(t.Context(), "prj_test", "fea_other", time.Now()) {
		t.Fatal("autopilot claims a work order outside its goal")
	}

	// The assistant hears of the block, then proposes a continue autopilot applies.
	blockedAt := block()
	if !service.AutopilotHandles(t.Context(), "prj_test", "fea_list", blockedAt) {
		t.Fatal("a blocker the assistant has yet to answer was not autopilot's")
	}
	answer(featureartifact.AssistantAction{
		Type: featureartifact.AssistantContinueWorkOrder, Reason: "Blocked", WorkOrderID: "fea_list", Guidance: "Fix it.",
	})
	if !service.AutopilotHandles(t.Context(), "prj_test", "fea_list", blockedAt) {
		t.Fatal("a continue waiting to be applied was not autopilot's")
	}
	if apply, err := service.autopilotActions(t.Context(), "prj_test"); err != nil || len(apply) != 1 {
		t.Fatalf("autopilot applied %+v err=%v", apply, err)
	}

	// It blocks again and the assistant answers without a continue: the user's.
	current["fea_list"] = running
	observe()
	blockedAt = block()
	answer()
	if service.AutopilotHandles(t.Context(), "prj_test", "fea_list", blockedAt) {
		t.Fatal("a blocker the assistant answered without a continue stayed autopilot's")
	}
}

func TestTheAssistantHearsWhatBecameOfItsActions(t *testing.T) {
	text := recentActions([]Action{
		{AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantContinueWorkOrder, WorkOrderID: "fea_log"},
			Status: ActionApplied, AutoTried: true, Result: "Continued “Show the log” with guidance."},
		{AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Sync"},
			Status: ActionProposed},
	}, nil)
	if !strings.Contains(text, "applied by autopilot — Continued “Show the log” with guidance.") ||
		!strings.Contains(text, `"Sync" at 1 Jan 0001 00:00 UTC: waiting for the user's approval`) {
		t.Fatalf("recent actions = %q", text)
	}
}

func TestAutopilotCreatesOneWorkOrderPerItem(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 1, Items: []featureartifact.VisionItem{{ID: "goal", Title: "Calorie goal"}, {ID: "repeat", Title: "Repeat meals"}}},
	}}}
	service.config.Features = &featuresStub{}
	// A draft card proposed before autopilot, and the same item again in its
	// first turn.
	if _, err := service.Send(t.Context(), "prj_test", "Plan P1.1", "msg-1"); err != nil {
		t.Fatal(err)
	}
	create := func(title string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Next", Title: title,
			VisionItemID: "goal", Steps: "quick"}
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: "Drafted.", AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{create("Goal, first")}}})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartGoal(t.Context(), "prj_test", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Go", "msg-2"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: "Starting.", AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{create("Goal, again")}}})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].Title != "Goal, first" {
		t.Fatalf("autopilot applied %+v err=%v", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	if last := conversation.Messages[len(conversation.Messages)-1].Text; !strings.Contains(last, "already has a work order") {
		t.Fatalf("the second create was not left for the user: %q", last)
	}
}

func TestAutopilotClosesOnlyItsOwnDuplicates(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 1, Items: []featureartifact.VisionItem{{ID: "goal", Title: "Calorie goal", FeatureID: "fea_real"}}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_real", State: feature.StateImplementing}}}
	if _, err := service.StartGoal(t.Context(), "prj_test", 1); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	closeCard := func(id, workOrder string) Action {
		return Action{ID: id, Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCloseWorkOrder, Reason: "Duplicate", WorkOrderID: workOrder}}
	}
	stored.Actions = append(stored.Actions,
		Action{ID: "act_made_real", Status: ActionApplied, AutoTried: true, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, VisionItemID: "goal", WorkOrderID: "fea_real"}},
		Action{ID: "act_made_dup", Status: ActionApplied, AutoTried: true, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, VisionItemID: "goal", WorkOrderID: "fea_dup"}},
		closeCard("act_close_dup", "fea_dup"),
		closeCard("act_close_real", "fea_real"),
		closeCard("act_close_users", "fea_users"),
	)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_close_dup" {
		t.Fatalf("autopilot closes %+v err=%v", apply, err)
	}
}

// modeProjectsStub is a project with an app flag.
type modeProjectsStub struct {
	projectsStub
	app bool
}

func (stub modeProjectsStub) GetByID(ctx context.Context, id string) (project.Project, error) {
	stored, err := stub.projectsStub.GetByID(ctx, id)
	stored.App = stub.app
	return stored, err
}

// Whatever her say, the work orders the user created by hand stay theirs
// (ADR-041): a start she takes on one is left for the user with the reason,
// unless the user asked for it in the chat; her own start applies.
func TestTheUsersWorkOrdersStayTheirsWhateverTheSay(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects = modeProjectsStub{app: true}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_users", Title: "Prevent logging future nights", State: feature.StateDraft, CreatedBy: feature.CreatedByUser},
		{ID: "fea_asked", Title: "Dark mode", State: feature.StateDraft, CreatedBy: feature.CreatedByUser},
		{ID: "fea_ours", Title: "Weekly chart", State: feature.StateDraft, CreatedBy: feature.CreatedByAssistant},
	}}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	card := func(id string, workOrder string, asked bool) Action {
		return Action{ID: id, Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, Reason: "The draft has been waiting", WorkOrderID: workOrder,
			Take: true, Asked: asked}}
	}
	stored.Actions = append(stored.Actions, card("act_start_users", "fea_users", false),
		card("act_start_asked", "fea_asked", true), card("act_start_ours", "fea_ours", false))
	stored.Watched = map[string]string{"fea_users": "draft", "fea_ours": "draft"}
	// She holds a goal, which hands her none of the user's own work orders.
	stored.Goal = &Goal{Title: "Finish P0", Status: GoalActive, Items: []GoalItem{{ID: "chart", Title: "Weekly chart"}}}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	if service.AutopilotHandles(t.Context(), "prj_test", "fea_users", time.Now()) {
		t.Fatal("holding a goal, autopilot claims the user's work order")
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 2 || apply[0].ID != "act_start_asked" || apply[1].ID != "act_start_ours" {
		t.Fatalf("applies %+v err=%v, want the asked start and her own", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	for _, action := range conversation.Actions {
		if action.ID == "act_start_users" && (!action.LeftForUser ||
			action.LeftReason != "“Prevent logging future nights” is your work order, so it waits for you.") {
			t.Fatalf("the user's start = %+v, want it left for them with the reason", action)
		}
	}
}

// Her instructions are one set, with the app's part following the app flag;
// everywhere an action she takes applies and one she asks for stays a card
// (ADR-041, ADR-044).
func TestHowTheAssistantWorksFollowsTheProjectsSetting(t *testing.T) {
	for _, test := range []struct {
		name    string
		project modeProjectsStub
	}{
		{"an app", modeProjectsStub{app: true}},
		{"a project", modeProjectsStub{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, worker := newTestService(t)
			service.config.Projects = test.project
			service.config.Features = &featuresStub{}
			if _, err := service.Send(t.Context(), "prj_test", "Make the buttons blue", "msg-1"); err != nil {
				t.Fatal(err)
			}
			instructions := worker.puts[0].Instructions
			// One set of instructions everywhere, with no modes.
			if !strings.Contains(instructions, "How you carry the work here:") ||
				!strings.Contains(instructions, "report it in one or two short lines") ||
				strings.Contains(instructions, "Your say here is") || strings.Contains(instructions, "Under Build everything") ||
				strings.Contains(instructions, "Under Ask first") {
				t.Fatalf("instructions lack the one set of work instructions:\n%s", instructions)
			}
			if app := strings.Contains(instructions, "This project is an app the user uses"); app != test.project.app {
				t.Fatalf("app instructions = %t, want %t", app, test.project.app)
			}
			worker.finish(workerhttp.TerminalResult{
				Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Making them blue.",
				AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
					{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked", Title: "Blue buttons", Steps: "quick", Take: true},
					{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Next", Title: "Round corners", Steps: "quick"},
				}},
			})
			if _, err := service.Get(t.Context(), "prj_test"); err != nil {
				t.Fatal(err)
			}
			apply, err := service.autopilotActions(t.Context(), "prj_test")
			if err != nil || len(apply) != 1 || apply[0].Title != "Blue buttons" {
				t.Fatalf("applied %+v err=%v, want only the action she took", apply, err)
			}
		})
	}
}

// A goal the user starts hands the assistant the work orders its items have
// then; one the user makes for an item later stays theirs.
func TestAGoalHandsOverTheWorkOrdersItStartsWith(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{
			{ID: "log", Title: "Log a night", FeatureID: "fea_handed"}, {ID: "chart", Title: "Chart the week"},
		}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_handed", Title: "Log a night", State: feature.StateDraft},
		{ID: "fea_later", Title: "Chart the week", State: feature.StateDraft},
	}}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Goal.Handed) != 1 || stored.Goal.Handed[0] != "fea_handed" {
		t.Fatalf("handed = %v", stored.Goal.Handed)
	}
	// The user then makes the second item's work order by hand.
	stored.Goal.Items[1].WorkOrderID = "fea_later"
	start := func(id, workOrder string) Action {
		return Action{ID: id, Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, Reason: "Next", WorkOrderID: workOrder}}
	}
	stored.Actions = append(stored.Actions, start("act_handed", "fea_handed"), start("act_later", "fea_later"))
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_handed" {
		t.Fatalf("autopilot applies %+v err=%v", apply, err)
	}
}

type creatorMarkerStub struct{ marked map[string][]string }

func (stub *creatorMarkerStub) MarkCreatedByAssistant(_ context.Context, projectID string, ids []string) error {
	stub.marked[projectID] = append(stub.marked[projectID], ids...)
	return nil
}

// Work orders from before their creator was stored are the assistant's when
// its conversation shows it created them.
func TestTheAssistantsEarlierWorkOrdersAreMarkedAsItsOwn(t *testing.T) {
	service, _ := newTestService(t)
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	create := func(id string, status ActionStatus, workOrder string) Action {
		return Action{ID: id, Status: status, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Title: id, WorkOrderID: workOrder}}
	}
	stored.Actions = append(stored.Actions,
		create("act_applied", ActionApplied, "fea_made"),
		create("act_waiting", ActionProposed, ""),
		create("act_dismissed", ActionDismissed, ""),
		Action{ID: "act_start", Status: ActionApplied, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, WorkOrderID: "fea_users"}},
	)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	marker := &creatorMarkerStub{marked: map[string][]string{}}
	if err := service.MarkCreatedWork(t.Context(), marker); err != nil {
		t.Fatal(err)
	}
	if len(marker.marked) != 1 || len(marker.marked["prj_test"]) != 1 || marker.marked["prj_test"][0] != "fea_made" {
		t.Fatalf("marked = %v", marker.marked)
	}
}

// Sending work back to Ready throws it away, so autopilot leaves it to the
// user (ADR-032) when the work is not hers to finish: her own work order
// whose merge waits for the user's word, outside any goal.
func TestAutopilotLeavesBackToReadyToTheUser(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant}}}
	if _, err := service.Send(t.Context(), "prj_test", "Go on", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Starting over.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Unusable", WorkOrderID: "fea_list", How: "back_to_ready",
				Take: true},
		}},
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	conversation, _ := service.Get(t.Context(), "prj_test")
	if err != nil || len(apply) != 0 || !strings.Contains(conversation.Messages[len(conversation.Messages)-1].Text, "needs your approval") {
		t.Fatalf("apply = %+v err=%v last=%q", apply, err, conversation.Messages[len(conversation.Messages)-1].Text)
	}
}

// A work order the user made and handed her with a goal is hers to start
// over when it is stuck, though it does not merge by itself.
func TestAutopilotSendsWorkAGoalHandedHerBackToReady(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "list", Title: "Show the log", FeatureID: "fea_list"}}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", Title: "Show the log",
		State: feature.StateImplementing, CreatedBy: feature.CreatedByUser}}}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "act_over", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Unusable", WorkOrderID: "fea_list", How: "back_to_ready"}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_over" {
		t.Fatalf("apply = %+v err=%v, want the goal's handed work started over", apply, err)
	}
	// Once the goal is stopped it hands her nothing: the same action waits.
	if _, err := service.StopGoal(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	stored, _ = service.read("prj_test")
	stored.Actions[len(stored.Actions)-1].AutoTried, stored.Actions[len(stored.Actions)-1].Take = false, true
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	if apply, err := service.autopilotActions(t.Context(), "prj_test"); err != nil || len(apply) != 0 {
		t.Fatalf("apply = %+v err=%v, want nothing once the goal stopped", apply, err)
	}
	if card, _ := service.Action(t.Context(), "prj_test", "act_over"); !card.LeftForUser {
		t.Fatalf("card = %+v, want it left for the user", card)
	}
}

// Work that is hers to finish (it merges by itself once its gates pass) she
// may start over herself when it is stuck, as she may close and replace it.
func TestAutopilotSendsHandedWorkBackToReady(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Projects = modeProjectsStub{app: true}
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyAutoAfterGates}}}
	if _, err := service.Send(t.Context(), "prj_test", "Go on", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Starting over.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Unusable", WorkOrderID: "fea_list", How: "back_to_ready",
				Take: true},
		}},
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].How != "back_to_ready" {
		t.Fatalf("apply = %+v err=%v", apply, err)
	}
}

// replacementSetup starts a goal whose one item is delivered by fea_old, and
// proposes the assistant's replacement: a fresh work order for the item, and
// closing the old one, in that order.
func replacementSetup(t *testing.T, old feature.Feature, exhausted bool) *Service {
	t.Helper()
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "edit", Title: "Edit and delete single items", FeatureID: old.ID}}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{old}}
	service.config.RecoveryExhausted = func(_ context.Context, workOrderID string) bool {
		return exhausted && workOrderID == old.ID
	}
	if _, err := service.StartGoal(t.Context(), "prj_test", 0); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions,
		Action{ID: "act_rebuild", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Reason: "Replace it", Title: "Edit and delete single items (rebuild)",
			VisionItemID: "edit", Steps: "quick"}},
		Action{ID: "act_close_old", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCloseWorkOrder, Reason: "Recovery ran out", WorkOrderID: old.ID}},
	)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	return service
}

func TestAutopilotReplacesAGoalWorkOrderWhoseRecoveryRanOut(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing}
	service := replacementSetup(t, old, true)
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 2 || apply[0].ID != "act_close_old" || apply[1].ID != "act_rebuild" || apply[1].HoldStart {
		t.Fatalf("autopilot applies %+v err=%v, want the close, then the replacement created and started", apply, err)
	}
	// The watcher applies them in order; the goal item follows the new one.
	if _, err := service.Resolve(t.Context(), "prj_test", "act_close_old", ActionApplied, "Closed.", Created{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Resolve(t.Context(), "prj_test", "act_rebuild", ActionApplied, "Created and started.",
		Created{WorkOrderID: "fea_new", ProjectID: "prj_test"}); err != nil {
		t.Fatal(err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	if item := conversation.Goal.Items[0]; item.WorkOrderID != "fea_new" {
		t.Fatalf("the goal item follows %q, want the replacement", item.WorkOrderID)
	}
}

func TestAutopilotDoesNotCloseAHealthyGoalWorkOrder(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing}
	service := replacementSetup(t, old, false)
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 0 {
		t.Fatalf("autopilot applies %+v err=%v, want nothing", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	if last := conversation.Messages[len(conversation.Messages)-1].Text; !strings.Contains(last, "already has a work order") {
		t.Fatalf("the replacement was not left for the user: %q", last)
	}
}

func TestAutopilotLeavesClosingTheUsersOwnWorkOrderToTheUser(t *testing.T) {
	users := feature.Feature{ID: "fea_users", Title: "Edit and delete single items", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByUser}
	service := replacementSetup(t, feature.Feature{ID: "fea_gone"}, true)
	service.config.Features = &featuresStub{features: []feature.Feature{users}}
	service.config.RecoveryExhausted = func(context.Context, string) bool { return true }
	// The user created the item's work order by hand after the goal started.
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Goal.Items[0].WorkOrderID = users.ID
	stored.Actions[len(stored.Actions)-1].WorkOrderID = users.ID
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 0 {
		t.Fatalf("autopilot applies %+v err=%v, want nothing", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	var text strings.Builder
	for _, message := range conversation.Messages {
		text.WriteString(message.Text + "\n")
	}
	if !strings.Contains(text.String(), "“Edit and delete single items” is your work order") {
		t.Fatalf("closing the user's work order was not left for them: %q", text.String())
	}
}

func TestAClosedWorkOrderNoLongerClaimsItsVisionItem(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateCancelled}
	service := replacementSetup(t, old, false)
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	// An earlier create autopilot applied for the item, now closed.
	stored.Actions = append(stored.Actions[:len(stored.Actions)-1], Action{ID: "act_made_old", Status: ActionApplied,
		AutoTried: true, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, VisionItemID: "edit", WorkOrderID: old.ID}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_rebuild" {
		t.Fatalf("autopilot applies %+v err=%v, want the replacement", apply, err)
	}
}

// blockedReplacement is replacementSetup whose old work order is blocked (or
// not) without its recovery running out, and where Mayka takes the close and
// the replacement (takes) or asks for them.
func blockedReplacement(t *testing.T, old feature.Feature, takes, blocked bool) *Service {
	t.Helper()
	service := replacementSetup(t, old, false)
	service.config.Projects = modeProjectsStub{}
	if takes {
		stored, err := service.read("prj_test")
		if err != nil {
			t.Fatal(err)
		}
		for index := range stored.Actions {
			stored.Actions[index].Take = true
		}
		if err := service.write(stored); err != nil {
			t.Fatal(err)
		}
	}
	service.config.Blocked = func(_ context.Context, workOrderID string) bool {
		return blocked && workOrderID == old.ID
	}
	return service
}

// When she takes it, a blocked goal work order is replaced in one move: the
// close and the replacement both apply, and the replacement starts.
func TestAutopilotReplacesABlockedGoalWorkOrderSheTakes(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant}
	service := blockedReplacement(t, old, true, true)
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 2 || apply[0].ID != "act_close_old" || apply[1].ID != "act_rebuild" || apply[1].HoldStart {
		t.Fatalf("autopilot applies %+v err=%v, want the close, then the replacement created and started", apply, err)
	}
}

func TestAutopilotLeavesReplacingTheUsersBlockedWorkOrderToTheUser(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByUser}
	service := blockedReplacement(t, old, true, true)
	// The user created it after the goal started, so the goal did not hand
	// it over.
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Goal.Handed = nil
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 0 {
		t.Fatalf("autopilot applies %+v err=%v, want nothing", apply, err)
	}
}

// When she asks for them, a blocked work order's close and replacement wait
// for the user.
func TestAutopilotLeavesABlockedReplacementSheAsksForToTheUser(t *testing.T) {
	old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant}
	service := blockedReplacement(t, old, false, true)
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != 0 {
		t.Fatalf("autopilot applies %+v err=%v, want nothing", apply, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	for _, action := range conversation.Actions {
		if action.Status != ActionProposed {
			t.Fatalf("%s is %s, want it waiting for the user", action.ID, action.Status)
		}
	}
}

// Autopilot starts every work order she takes that is ready at
// once, up to the safety cap; the rest wait for a slot, with a plain note, and
// start when running work reaches the merge queue or ends (ADR-036).
func TestAutopilotStartsWorkSideBySideUpToTheSafetyCap(t *testing.T) {
	service, _ := newTestService(t)
	// An older saved ceiling no longer lowers the cap.
	if err := writeJSON(service.settingsPath(), Settings{Agent: "claude", Model: "claude-sonnet-5-5", MaxRunning: 4}); err != nil {
		t.Fatal(err)
	}
	if settings, err := service.Settings(t.Context()); err != nil || settings.MaxRunning != 0 {
		t.Fatalf("settings = %+v err=%v, want the old max_running dropped", settings, err)
	}
	service.config.Projects = gapProjects{}
	features := &featuresStub{}
	service.config.Features = features
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= SafetyCap+2; index++ {
		id := fmt.Sprintf("fea_%02d", index)
		features.features = append(features.features, feature.Feature{ID: id, Title: "Screen " + id, State: feature.StateReady,
			CreatedBy: feature.CreatedByAssistant})
		stored.Actions = append(stored.Actions, Action{ID: "act_" + id, Status: ActionProposed,
			AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder, WorkOrderID: id,
				Take: true}})
	}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	apply, err := service.autopilotActions(t.Context(), "prj_test")
	if err != nil || len(apply) != SafetyCap {
		t.Fatalf("applied %d err=%v, want %d at once", len(apply), err, SafetyCap)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	if last := conversation.Messages[len(conversation.Messages)-1]; !strings.Contains(last.Text,
		"16 work orders already run here, the most at once") {
		t.Fatalf("last note = %q", last.Text)
	}
	for index := range SafetyCap {
		features.features[index].State = feature.StateImplementing
	}
	if apply, _ := service.autopilotActions(t.Context(), "prj_test"); len(apply) != 0 {
		t.Fatalf("started beyond the safety cap: %+v", apply)
	}
	// One reaches the merge queue: its slot frees.
	features.features[0].State = feature.StateReadyToMerge
	apply, err = service.autopilotActions(t.Context(), "prj_test")
	if next := fmt.Sprintf("fea_%02d", SafetyCap+1); err != nil || len(apply) != 1 || apply[0].WorkOrderID != next {
		t.Fatalf("applied %+v err=%v, want %s in the freed slot", apply, err, next)
	}
}

// An action autopilot leaves for the user says so on itself, for the app to
// show, and stops saying so once it is applied.
func TestAnActionLeftForTheUserIsMarkedUntilApplied(t *testing.T) {
	service, worker := newTestService(t)
	// Her own work order, whose merge waits for the user: not hers to
	// start over.
	service.config.Features = &featuresStub{features: []feature.Feature{{ID: "fea_list", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant}}}
	if _, err := service.Send(t.Context(), "prj_test", "Go on", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Starting over.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Unusable", WorkOrderID: "fea_list", How: "back_to_ready",
				Take: true},
		}},
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.autopilotActions(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	left := conversation.Actions[len(conversation.Actions)-1]
	if !left.LeftForUser {
		t.Fatalf("left = %+v", left)
	}
	applied, err := service.Resolve(t.Context(), "prj_test", left.ID, ActionApplied, "Sent back to Ready.", Created{})
	if err != nil {
		t.Fatal(err)
	}
	if action := applied.Actions[len(applied.Actions)-1]; action.LeftForUser || action.Status != ActionApplied {
		t.Fatalf("applied = %+v", action)
	}
}

// An item the user said to skip is dropped from the goal with why: the goal
// shows it as dropped, and finishes once the rest is done.
func TestADroppedItemLetsTheGoalFinish(t *testing.T) {
	visions := &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 1, Items: []featureartifact.VisionItem{
			{ID: "csv", Title: "CSV import", FeatureID: "fea_csv"},
			{ID: "bc", Title: "Business Central"},
		}},
	}}}
	service, _ := newTestService(t)
	service.config.Visions, service.config.Features = visions, &featuresStub{}
	if _, err := service.StartGoal(t.Context(), "prj_test", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.DropGoalItem(t.Context(), "prj_test", "nope", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dropped an item not in the goal: %v", err)
	}
	result, err := service.DropGoalItem(t.Context(), "prj_test", "bc", "The user skips it for now")
	if err != nil || result != "Dropped P1.2 “Business Central” from the goal: The user skips it for now." {
		t.Fatalf("drop = %q err=%v", result, err)
	}
	conversation, _ := service.Get(t.Context(), "prj_test")
	goal := conversation.Goal
	if len(goal.Items) != 1 || len(goal.Dropped) != 1 || goal.Dropped[0].Reason != "The user skips it for now" {
		t.Fatalf("goal = %+v", goal)
	}
	if text := goalInstructions(goal); !strings.Contains(text, "P1.2 Business Central (item bc): dropped, The user skips it for now") {
		t.Fatalf("the goal's instructions do not show the drop: %q", text)
	}
	current := map[string]work{"fea_csv": {State: feature.StateCompleted}}
	snapshot := func(context.Context, string) (view, error) { return view{Work: current, Plan: &visions.plan}, nil }
	if err := service.observe(t.Context(), "prj_test", snapshot); err != nil {
		t.Fatal(err)
	}
	if conversation, _ := service.Get(t.Context(), "prj_test"); conversation.Goal.Status != GoalDone {
		t.Fatalf("the goal did not finish without its dropped item: %+v", conversation.Goal)
	}
	if _, err := service.DropGoalItem(t.Context(), "prj_test", "csv", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dropped from a finished goal: %v", err)
	}
}

// drop_goal_item is always taken; a start_autopilot the user did not ask for
// is never applied on its own, whatever she marked (ADR-044).
func TestMaykaNeverStartsAGoalHerself(t *testing.T) {
	if !taken(Action{AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantDropGoalItem}}) {
		t.Fatal("drop_goal_item is not taken at once")
	}
	service, _ := newTestService(t)
	service.config.Projects = gapProjects{}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "act_goal", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartAutopilot, Reason: "Finish it", Priority: 0, Take: true}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	if apply, err := service.autopilotActions(t.Context(), "prj_test"); err != nil || len(apply) != 0 {
		t.Fatalf("applied %+v err=%v", apply, err)
	}
	if card, _ := service.Action(t.Context(), "prj_test", "act_goal"); !card.LeftForUser || card.Status != ActionProposed {
		t.Fatalf("card = %+v", card)
	}
}

// A work order the user made and handed her with a goal is still work she
// did not create: closing it while its recovery has not run out waits for
// the user, even when she takes it (ADR-041). Her own she may close.
func TestTakingACloseOfAHandedWorkOrderWaitsForTheUser(t *testing.T) {
	for _, test := range []struct {
		name      string
		createdBy feature.Creator
		applies   bool
	}{
		{"handed by the user", feature.CreatedByUser, false},
		{"her own", feature.CreatedByAssistant, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			old := feature.Feature{ID: "fea_old", Title: "Edit and delete single items", State: feature.StateImplementing,
				CreatedBy: test.createdBy}
			service := replacementSetup(t, old, false)
			stored, err := service.read("prj_test")
			if err != nil {
				t.Fatal(err)
			}
			stored.Actions = stored.Actions[len(stored.Actions)-1:]
			stored.Actions[0].Take = true
			if err := service.write(stored); err != nil {
				t.Fatal(err)
			}
			apply, err := service.autopilotActions(t.Context(), "prj_test")
			if err != nil || (len(apply) == 1) != test.applies {
				t.Fatalf("applies %+v err=%v, want applied %t", apply, err, test.applies)
			}
			if !test.applies {
				conversation, _ := service.Get(t.Context(), "prj_test")
				if action := conversation.Actions[0]; !action.LeftForUser ||
					action.LeftReason != "“Edit and delete single items” is your work order, so it waits for you." {
					t.Fatalf("the close = %+v, want it left for the user", action)
				}
			}
		})
	}
}

// A goal's instructions agree with how she works: outside the goal she
// takes or asks as that says, rather than every action waiting for approval
// (ADR-041, ADR-044).
func TestGoalInstructionsLeaveTheRestToHerSay(t *testing.T) {
	text := goalInstructions(&Goal{Title: "Finish P0", Status: GoalActive})
	if strings.Contains(text, "still wait for approval") ||
		!strings.Contains(text, "Outside the goal, take or ask as How you work here says.") {
		t.Fatalf("goal instructions = %s", text)
	}
}

// Build it hands her a plan's slices as a goal of exactly those open vision
// items; work handed to her while a goal is on joins it, and the goal she
// then holds is one over everything handed (ADR-044).
func TestHandItemsStartsAGoalAndLaterWorkJoinsIt(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{
			{ID: "share", Title: "Share by link", FeatureID: "fea_share"},
			{ID: "revoke", Title: "Revoke a link"},
			{ID: "old", Title: "Already there", Done: true},
			{ID: "merged", Title: "Sign in", FeatureID: "fea_merged"},
		}},
		{Level: 1, Items: []featureartifact.VisionItem{
			{ID: "export", Title: "Export as CSV", FeatureID: "fea_export"}, {ID: "print", Title: "Print a page"},
		}},
	}}}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_share", Title: "Share by link", State: feature.StateDraft},
		{ID: "fea_merged", Title: "Sign in", State: feature.StateCompleted},
		{ID: "fea_export", Title: "Export as CSV", State: feature.StateDraft},
	}}
	ctx := t.Context()
	if service.Driving(ctx, "prj_test") {
		t.Fatal("she drives a project before anything was handed to her")
	}
	if _, err := service.HandItems(ctx, "prj_test", "Sharing", []string{"old", "merged", "gone"}); !errors.Is(err, ErrNothingLeft) {
		t.Fatalf("a plan with nothing left to build was handed over: %v", err)
	}
	if _, err := service.HandItems(ctx, TopLevel, "Sharing", []string{"share"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("items handed outside a project: %v", err)
	}
	if service.Driving(ctx, "prj_test") {
		t.Fatal("a hand-over of nothing left her driving the project")
	}

	conversation, err := service.HandItems(ctx, "prj_test", "Sharing", []string{"share", "revoke", "old", "merged", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(goal *Goal) string {
		found := make([]string, 0, len(goal.Items))
		for _, item := range goal.Items {
			found = append(found, item.ID)
		}
		return strings.Join(found, " ")
	}
	goal := conversation.Goal
	if !goal.active() || ids(goal) != "share revoke" || goal.Title != "Finish “Sharing”" ||
		len(goal.Handed) != 1 || goal.Handed[0] != "fea_share" {
		t.Fatalf("goal = %+v, want exactly the plan's open items", goal)
	}
	if !goal.Holds("revoke") || goal.Holds("print") || goal.Holds("old") || !goal.Hands("fea_share") || goal.Hands("fea_export") {
		t.Fatalf("the goal holds or hands the wrong work: %+v", goal)
	}
	if !service.Driving(ctx, "prj_test") {
		t.Fatal("she holds a goal, yet is not driving the project")
	}
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	// The chat says so; it wakes no one, since a project being set up has
	// nothing to start yet, and cards dismissed before no longer stand.
	if stored.BuildEverythingSince == nil || len(stored.PendingEvents) != 0 ||
		!strings.Contains(lastEvent(stored.Conversation), "“Sharing” (2 items)") {
		t.Fatalf("the chat says %q, she hears %q (since %v)", lastEvent(stored.Conversation), stored.PendingEvents,
			stored.BuildEverythingSince)
	}
	started, since := goal.StartedAt, *stored.BuildEverythingSince

	// A second plan joins the goal that is on; an item it already holds is
	// not held twice.
	conversation, err = service.HandItems(ctx, "prj_test", "Exports", []string{"export", "revoke"})
	if err != nil {
		t.Fatal(err)
	}
	goal = conversation.Goal
	if !goal.active() || ids(goal) != "share revoke export" || goal.Level != HandedItems ||
		goal.Title != "Finish what you handed her" || !goal.StartedAt.Equal(started) ||
		!goal.Hands("fea_share") || !goal.Hands("fea_export") {
		t.Fatalf("after a second hand-over, goal = %+v", goal)
	}
	stored, _ = service.read("prj_test")
	if len(stored.PendingEvents) != 0 || !strings.Contains(lastEvent(stored.Conversation), "“Exports” (1 more item)") ||
		!stored.BuildEverythingSince.Equal(since) {
		t.Fatalf("the chat says %q, she hears %q", lastEvent(stored.Conversation), stored.PendingEvents)
	}
	// A priority the user then tells her to build joins it the same way,
	// and she hears of that at once.
	conversation, err = service.StartGoal(ctx, "prj_test", 1)
	if err != nil || ids(conversation.Goal) != "share revoke export print" {
		t.Fatalf("after handing her P1, goal = %+v err=%v", conversation.Goal, err)
	}
	if stored, _ = service.read("prj_test"); len(stored.PendingEvents) != 1 ||
		!strings.Contains(stored.PendingEvents[0], "P1 (1 more item)") ||
		!strings.Contains(stored.PendingEvents[0], "it is yours to finish, its merges included") {
		t.Fatalf("handed P1, she hears %q", stored.PendingEvents)
	}
	// Handing her what she already holds says nothing more.
	messages := len(conversation.Messages)
	if conversation, err = service.HandItems(ctx, "prj_test", "Sharing", []string{"share", "revoke"}); err != nil ||
		len(conversation.Messages) != messages || len(conversation.Goal.Items) != 4 {
		t.Fatalf("handed the same items again: %+v err=%v", conversation.Goal, err)
	}

	// Once it is stopped, the next hand-over starts a goal of its own.
	if _, err := service.StopGoal(ctx, "prj_test"); err != nil {
		t.Fatal(err)
	}
	if service.Driving(ctx, "prj_test") {
		t.Fatal("she drives a project whose goal was stopped")
	}
	if conversation, err = service.HandItems(ctx, "prj_test", "Printing", []string{"print"}); err != nil ||
		!conversation.Goal.active() || ids(conversation.Goal) != "print" {
		t.Fatalf("a hand-over after a stopped goal: %+v err=%v", conversation.Goal, err)
	}
}

// A goal over a built plan stands for no priority: the user's word to
// finish one still hands it over, and an item she dropped counts again
// once it is handed to her anew.
func TestAPlansGoalLeavesAPriorityToBeHanded(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{
		{Level: 0, Items: []featureartifact.VisionItem{{ID: "share", Title: "Share by link"}}},
		{Level: 1, Items: []featureartifact.VisionItem{{ID: "export", Title: "Export as CSV"}}},
	}}}
	service.config.Features = &featuresStub{}
	ctx := t.Context()
	conversation, err := service.HandItems(ctx, "prj_test", "Sharing", []string{"share"})
	if err != nil {
		t.Fatal(err)
	}
	card := Action{AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartAutopilot, Priority: 1}, Status: ActionProposed}
	if conversation.Goal.covers(card) {
		t.Fatal("a plan's goal made handing over P1 needless")
	}
	if _, err := service.StartGoal(ctx, "prj_test", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.DropGoalItem(ctx, "prj_test", "export", "Not now"); err != nil {
		t.Fatal(err)
	}
	conversation, err = service.StartGoal(ctx, "prj_test", 1)
	if err != nil {
		t.Fatal(err)
	}
	if goal := conversation.Goal; !goal.Holds("export") || len(goal.Dropped) != 0 || goal.covers(card) {
		t.Fatalf("goal = %+v, want export held again, nothing dropped", goal)
	}
}
