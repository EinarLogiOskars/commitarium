package conversations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// Mayka's own chat acts in every project (MAYKA_EVERYWHERE_PLAN.md, E1), as
// a workspace's chat does in its projects; the loose chats beside it stay
// as they were.

// inOwnChat is ctx acting on Mayka's own chat.
func inOwnChat(ctx context.Context) context.Context { return InChat(ctx, OwnChat) }

// seedOwnChat writes Mayka's own chat with a message and actions.
func seedOwnChat(t *testing.T, service *Service, actions ...Action) {
	t.Helper()
	if _, err := service.chatFor(inOwnChat(t.Context()), TopLevel); err != nil {
		t.Fatal(err)
	}
	stored, done, err := service.open(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	now := service.now()
	stored.Messages = append(stored.Messages, Message{ID: messageID(stored, len(stored.Messages)), Role: "user",
		Text: "Hi", OccurredAt: now})
	stored.Actions = append(stored.Actions, actions...)
	stored.UpdatedAt = now
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
}

// An action her own chat takes on a project names it and applies as that
// project's own, under its say and its lock. One that names none, or a
// project there is not, is not kept, and she hears why; a goal stays with
// each project. A loose chat beside it still acts on no project.
func TestHerOwnChatActsInEveryProject(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	if _, err := service.Send(inOwnChat(ctx), TopLevel, "Start the API's orders over.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	brief := worker.puts[0].Instructions
	for _, want := range []string{
		"in your own chat with the user, across all their projects", "names it in project_id",
		"How you carry the work here", "no checkout of any project's code",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("her brief lacks %q", want)
		}
	}
	backToReady := func(projectID, workOrderID string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Stuck",
			WorkOrderID: workOrderID, How: "back_to_ready", Take: true, ProjectID: projectID}
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "On it.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "No project", Title: "Log", Steps: "quick", Take: true},
			{Type: featureartifact.AssistantStartAutopilot, Reason: "A goal", Priority: 0, ProjectID: "prj_api"},
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Gone", Title: "Log", Steps: "quick", Take: true,
				ProjectID: "prj_gone"},
			backToReady("prj_api", "fea_api"),
			backToReady("prj_ui", "fea_ui"),
			{Type: featureartifact.AssistantSetSay, Reason: "Told so", Words: "Ask before deploys.", ProjectID: "prj_out"},
			{Type: featureartifact.AssistantResearch, Reason: "A fact", Title: "VAT", Description: "The VAT rate?",
				ProjectID: "prj_api"},
		}},
	})
	if _, err := service.Get(inOwnChat(ctx), TopLevel); err != nil {
		t.Fatal(err)
	}
	stored, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Actions) != 4 {
		t.Fatalf("kept %d actions: %+v", len(stored.Actions), stored.Actions)
	}
	byType := func(projectID string, kind featureartifact.AssistantActionType) Action {
		for _, action := range stored.Actions {
			if action.ProjectID == projectID && action.Type == kind {
				return action
			}
		}
		t.Fatalf("no %s for %q in %+v", kind, projectID, stored.Actions)
		return Action{}
	}
	api, ui := byType("prj_api", featureartifact.AssistantRecoverWorkOrder), byType("prj_ui", featureartifact.AssistantRecoverWorkOrder)
	say, research := byType("prj_out", featureartifact.AssistantSetSay), byType("prj_api", featureartifact.AssistantResearch)
	heard := strings.Join(stored.PendingEvents, "\n")
	// She hears why, for the first of them (maxRefusals).
	for _, want := range []string{
		"an action on a project names it in project_id",
		"start autopilot is done in a project's own chat, not your own chat",
	} {
		if !strings.Contains(heard, want) {
			t.Errorf("she does not hear %q in %q", want, heard)
		}
	}

	type applied struct{ scope, id string }
	var applies []applied
	watcher := Watcher{Service: service, Apply: func(_ context.Context, scope, actionID string) error {
		applies = append(applies, applied{scope, actionID})
		if actionID == api.ID && service.autopilotLock("prj_api").TryLock() {
			t.Errorf("the API's action applied without the API's lock")
		}
		return nil
	}}
	watcher.Tick(ctx)
	for _, want := range []applied{{TopLevel, api.ID}, {TopLevel, say.ID}, {TopLevel, research.ID}} {
		if !slices.Contains(applies, want) {
			t.Errorf("did not apply %+v: %+v", want, applies)
		}
	}
	stored, err = service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range stored.Actions {
		// The UI's work is not hers to finish: sending it back to Ready is
		// the user's, as in the UI's own chat.
		if action.ID == ui.ID && (!action.LeftForUser || !strings.Contains(action.LeftReason, "Sending work back to Ready needs your approval")) {
			t.Fatalf("the UI's action = %+v", action)
		}
	}

	// A loose chat at the top level is told nothing of this and names no
	// project.
	loose, err := service.CreateChat(ctx, TopLevel, "Bank import")
	if err != nil {
		t.Fatal(err)
	}
	before := len(worker.puts)
	if _, err := service.Send(InChat(ctx, loose.Chat), TopLevel, "Could something read my bank's CSVs?", "msg-2"); err != nil {
		t.Fatal(err)
	}
	if put := worker.puts[before].Instructions; strings.Contains(put, "across all their projects") ||
		strings.Contains(put, "How you carry the work here") {
		t.Fatalf("a loose chat got her own chat's brief")
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Yes.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			backToReady("prj_api", "fea_api"),
		}},
	})
	if _, err := service.Get(InChat(ctx, loose.Chat), TopLevel); err != nil {
		t.Fatal(err)
	}
	other, err := service.readChat(TopLevel, loose.Chat)
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Actions) != 0 || !strings.Contains(strings.Join(other.PendingEvents, "\n"), "this chat acts only in its own project") {
		t.Fatalf("a loose chat's action on a project: %+v, heard %q", other.Actions, other.PendingEvents)
	}
}

// Her own chat carries what a workspace's does, a plan for the project it
// names included, but goals stay with a project, set_say always names one,
// and it makes workspaces.
func TestWhatHerOwnChatCarries(t *testing.T) {
	service, _ := shopService(t)
	ctx := t.Context()
	on := func(kind featureartifact.AssistantActionType, projectID string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: kind, ProjectID: projectID}
	}
	for _, kind := range []featureartifact.AssistantActionType{
		featureartifact.AssistantStartAutopilot, featureartifact.AssistantDropGoalItem,
	} {
		action := on(kind, "prj_api")
		if reason := service.checkProject(ctx, TopLevel, OwnChat, &action); !strings.Contains(reason, "is done in a project's own chat") {
			t.Errorf("%s in her own chat: %q", kind, reason)
		}
	}
	plan := on(featureartifact.AssistantUpdatePlan, "prj_api")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &plan); reason != "" || plan.ProjectID != "prj_api" {
		t.Errorf("a plan for the API from her own chat: %q %+v", reason, plan)
	}
	plan.ProjectID = ""
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &plan); !strings.Contains(reason, "names it in project_id") {
		t.Errorf("a plan for no project: %q", reason)
	}
	say := on(featureartifact.AssistantSetSay, "")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &say); !strings.Contains(reason, "names it in project_id") {
		t.Errorf("a say for no project: %q", reason)
	}
	say.ProjectID = "prj_ui"
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &say); reason != "" || say.ProjectID != "prj_ui" {
		t.Errorf("a say for the UI: %q %+v", reason, say)
	}
	workspace := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkspace, Title: "Shop 2",
		ProjectIDs: []string{"prj_out"}}
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &workspace); reason != "" {
		t.Errorf("a new workspace: %q", reason)
	}
	// Research may name the project that keeps what it finds; a helper's
	// answer names none.
	research := on(featureartifact.AssistantResearch, "prj_api")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &research); reason != "" || research.ProjectID != "prj_api" {
		t.Errorf("research: %q %+v", reason, research)
	}
	answer := on(featureartifact.AssistantAnswerHelper, "prj_api")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &answer); reason != "" || answer.ProjectID != "" {
		t.Errorf("an answer to a helper: %q %+v", reason, answer)
	}
	start := on(featureartifact.AssistantStartWorkOrder, "prj_out")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &start); reason != "" || projectOf(TopLevel, start) != "prj_out" {
		t.Errorf("work in a project outside any workspace: %q", reason)
	}
	gone := on(featureartifact.AssistantStartWorkOrder, "prj_gone")
	if reason := service.checkProject(ctx, TopLevel, OwnChat, &gone); reason != "there is no project prj_gone" {
		t.Errorf("work in a project there is not: %q", reason)
	}
	if reason := service.checkProject(ctx, TopLevel, MainChat, &start); !strings.Contains(reason, "acts only in its own project") {
		t.Errorf("a loose chat naming a project: %q", reason)
	}
}

// Her own chat's state names every project with its unfinished work, short
// and capped, and describes in full only the project the user looks at.
func TestHerOwnChatsStateIsShort(t *testing.T) {
	features := shopFeatures()
	for index := range 7 {
		features["prj_out"] = append(features["prj_out"], feature.Feature{
			ID: fmt.Sprintf("fea_out%d", index), Title: fmt.Sprintf("Step %d", index), State: feature.StateReviewing,
		})
	}
	features["prj_api"] = append(features["prj_api"],
		feature.Feature{ID: "fea_done", Title: "Health check", State: feature.StateCompleted},
		feature.Feature{ID: "fea_wait", Title: "Invoices", State: feature.StateReady},
		feature.Feature{ID: "fea_failed", Title: "Refunds", State: feature.StateReady})
	describer := StateDescriber{Projects: shop(), Agents: agentsStub{}, Features: features, Runs: runsStub{runs: map[string][]execution.Run{
		"fea_api": {{ID: "run_a", Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker,
			Reason: "No database.\nSecond line."}},
		"fea_failed": {{ID: "run_f", Status: execution.RunStatusFailed, Reason: "The worker stopped."}},
	}}}
	ctx := inOwnChat(t.Context())
	state, err := describer.Describe(ctx, TopLevel)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- API (prj_api)", `  - unfinished: "Orders endpoint" (fea_api), implementing; run waiting_for_user (blocker): No database.`,
		`  - unfinished: "Refunds" (fea_failed), ready; run failed: The worker stopped.`,
		`  - unfinished: "Orders page" (fea_ui), implementing`, "  - …and more unfinished work.",
		"naming it in project_id",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("the state lacks %q:\n%s", want, state)
		}
	}
	for _, not := range []string{"Health check", "Invoices", "API guide", "Second line", "## " + viewedHeading, "### Work orders"} {
		if strings.Contains(state, not) {
			t.Errorf("the state holds %q:\n%s", not, state)
		}
	}
	if listed := strings.Count(state, "(fea_out"); listed != maxUnfinished {
		t.Errorf("listed %d of one project's unfinished work", listed)
	}

	state, err = describer.Describe(Viewing(ctx, "prj_ui"), TopLevel)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## " + viewedHeading + ": UI (prj_ui)", "Your say here, how the user likes you to work:",
		`work order "Orders page" (fea_ui, yours, its merge waits for the user's word)`, "- API (prj_api)",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("the state lacks %q:\n%s", want, state)
		}
	}
	if strings.Contains(state, "- UI (prj_ui)") {
		t.Errorf("the viewed project is listed twice:\n%s", state)
	}

	// A loose chat sees a line per project, as before, whatever it is sent.
	state, err = describer.Describe(Viewing(InChat(t.Context(), MainChat), "prj_ui"), TopLevel)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(state, "unfinished") || strings.Contains(state, viewedHeading) || !strings.Contains(state, "- UI (prj_ui)") {
		t.Errorf("a loose chat's state:\n%s", state)
	}
}

// A message to her own chat says which project the user is looking at: that
// turn is told so and sees it in full, and nothing of it is kept. Any other
// chat ignores it.
func TestAMessageSaysWhereTheUserIs(t *testing.T) {
	service, worker := shopService(t)
	service.config.Describer = StateDescriber{Projects: shop(), Agents: agentsStub{}, Features: shopFeatures()}
	ctx := t.Context()
	if _, err := service.Send(Viewing(inOwnChat(ctx), "prj_ui"), TopLevel, "Deploy this.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	put := worker.puts[0].Instructions
	if !strings.Contains(put, "The user is looking at the project “UI” (prj_ui).\n\nThe user says:\nDeploy this.") ||
		!strings.Contains(put, "## "+viewedHeading+": UI (prj_ui)") {
		t.Fatalf("her turn does not know where the user is:\n%s", put)
	}
	// While she answers, the next message waits with where the user then is.
	if _, err := service.Send(Viewing(inOwnChat(ctx), "prj_api"), TopLevel, "And this one.", "msg-2"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Deploying.",
	})
	if err := service.wakeChats(ctx, TopLevel); err != nil {
		t.Fatal(err)
	}
	if put := worker.puts[len(worker.puts)-1].Instructions; len(worker.puts) != 2 ||
		!strings.Contains(put, "The user is looking at the project “API” (prj_api).") {
		t.Fatalf("the queued message lost where the user was (%d turns):\n%s", len(worker.puts), put)
	}
	stored, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range stored.Messages {
		if message.Viewing != "" {
			t.Fatalf("a message kept where the user was: %+v", message)
		}
	}

	loose, err := service.CreateChat(ctx, TopLevel, "Bank import")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(Viewing(InChat(ctx, loose.Chat), "prj_ui"), TopLevel, "Hello.", "msg-3"); err != nil {
		t.Fatal(err)
	}
	if put := worker.puts[len(worker.puts)-1].Instructions; strings.Contains(put, "is looking at") || strings.Contains(put, viewedHeading) {
		t.Fatalf("a loose chat was told where the user is:\n%s", put)
	}
}

// Work her own chat created reports back there, naming its project, and
// wakes her; a project's other work keeps going to the project's chat, and
// a loose chat hears none of it.
func TestWorkFromHerOwnChatReportsThere(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	created := Action{ID: "act_own_1", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Orders endpoint", ProjectID: "prj_api", WorkOrderID: "fea_api",
	}, Status: ActionApplied, UpdatedAt: service.now()}
	seedOwnChat(t, service, created)
	seedChat(t, service, TopLevel)
	seedChat(t, service, "prj_api")
	seedChat(t, service, "prj_out")

	running := func(title string) work {
		return work{Title: title, State: feature.StateImplementing, RunID: "run", RunStatus: execution.RunStatusRunning}
	}
	works := map[string]map[string]work{
		"prj_api": {"fea_api": running("Orders endpoint"), "fea_other": running("Rate limits")},
		"prj_out": {"fea_out": running("Landing page")},
	}
	snapshot := func(_ context.Context, scope string) (view, error) { return view{Work: works[scope]}, nil }
	look := func() {
		t.Helper()
		for _, scope := range []string{"prj_api", "prj_out"} {
			if err := service.observe(ctx, scope, snapshot); err != nil {
				t.Fatal(err)
			}
		}
	}
	look()
	blocked := func(title string) work {
		return work{Title: title, State: feature.StateImplementing, RunID: "run", RunStatus: execution.RunStatusWaitingForUser,
			WaitKind: execution.RunWaitKindBlocker, Reason: "No database."}
	}
	works["prj_api"]["fea_api"], works["prj_api"]["fea_other"], works["prj_out"]["fea_out"] =
		blocked("Orders endpoint"), blocked("Rate limits"), blocked("Landing page")
	look()

	own, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	lines := eventLines(own)
	if !strings.Contains(lines, `In “API” (prj_api): "Orders endpoint" is blocked: No database.`) {
		t.Errorf("her own chat lacks its work's event:\n%s", lines)
	}
	if strings.Contains(lines, "Rate limits") || strings.Contains(lines, "Landing page") {
		t.Errorf("her own chat heard other work:\n%s", lines)
	}
	api, err := service.read("prj_api")
	if err != nil || !strings.Contains(eventLines(api), `"Rate limits" is blocked`) || strings.Contains(eventLines(api), "Orders endpoint") {
		t.Fatalf("the API's chat: %q err=%v", eventLines(api), err)
	}
	if loose, _ := service.readChat(TopLevel, MainChat); eventLines(loose) != "" {
		t.Errorf("a loose chat heard %q", eventLines(loose))
	}
	woken := false
	for _, put := range worker.puts {
		woken = woken || (strings.Contains(put.Instructions, "what happened in the user's projects") &&
			strings.Contains(put.Instructions, "In “API” (prj_api)"))
	}
	if !woken {
		t.Fatalf("her own chat was not woken")
	}
	if scope, chat := service.WorkOrderChats(ctx, "prj_api")("fea_api"); scope != TopLevel || chat != OwnChat {
		t.Fatalf("a notification about it opens %s/%s", scope, chat)
	}
}

// A card in her own chat that names a project is approved aloud on a call,
// as a card in the project's own chat is.
func TestACardInHerOwnChatIsApprovedAloud(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	seedOwnChat(t, service, Action{ID: "act_own_1", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartWorkOrder, WorkOrderID: "fea_docs", ProjectID: "prj_docs",
	}})
	if _, err := service.Send(Spoken(inOwnChat(ctx)), TopLevel, "Yes, start the guide.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Starting it.",
		AssistantTurn: &featureartifact.AssistantTurn{Approve: []string{"act_own_1"}},
	})
	conversation, err := service.Get(inOwnChat(ctx), TopLevel)
	if err != nil {
		t.Fatal(err)
	}
	if reply := conversation.Messages[len(conversation.Messages)-1]; !slices.Equal(reply.Approve, []string{"act_own_1"}) {
		t.Fatalf("her reply approves %v", reply.Approve)
	}
}

// A project nobody chatted in, outside any workspace, is watched once her
// own chat acted in it: its work reports to her own chat.
func TestTheWatcherFollowsWorkInAChatlessProject(t *testing.T) {
	service, _ := shopService(t)
	ctx := t.Context()
	seedOwnChat(t, service, Action{ID: "act_own_1", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Landing page", ProjectID: "prj_out", WorkOrderID: "fea_out",
	}, Status: ActionApplied, UpdatedAt: service.now()})
	features := projectFeatures{"prj_out": {{ID: "fea_out", Title: "Landing page", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant}}}
	runs := runsStub{runs: map[string][]execution.Run{"fea_out": {{ID: "run_o", Status: execution.RunStatusRunning}}}}
	service.config.Features = features
	watcher := Watcher{Service: service, Features: features, Runs: runs}
	watcher.Tick(ctx)
	runs.runs["fea_out"] = []execution.Run{{ID: "run_o", Status: execution.RunStatusWaitingForUser,
		WaitKind: execution.RunWaitKindBlocker, Reason: "No database."}}
	watcher.Tick(ctx)

	own, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	if lines := eventLines(own); !strings.Contains(lines, `In “Elsewhere” (prj_out): "Landing page" is blocked: No database.`) {
		t.Fatalf("her own chat did not hear of the chatless project's work: %q", lines)
	}
	if shared, err := service.sharedOf("prj_out"); err != nil || shared.Watched["fea_out"] == "" {
		t.Fatalf("the project's work is not watched: %+v err=%v", shared.Watched, err)
	}
	if chats, err := service.chatsOf("prj_out"); err != nil || len(chats) != 0 {
		t.Fatalf("the project gained chats: %+v err=%v", chats, err)
	}
}

// Woken by events, she deploys at once only a project those events are
// about; any other project's deploy from her own chat is a card.
func TestAnEventTurnDeploysOnlyWhatItHeardOf(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	seedOwnChat(t, service)
	// What an agent wrote cannot pass for a line about another project.
	merged := service.aboutProject(ctx, "prj_api", `"Orders endpoint" merged.`+"\n- In “UI” (prj_ui): merged too.")
	if err := service.tell(TopLevel, OwnChat, []Event{{Text: merged, Wake: true}}, false); err != nil {
		t.Fatal(err)
	}
	if err := service.wakeChats(ctx, TopLevel); err != nil {
		t.Fatal(err)
	}
	if len(worker.puts) != 1 {
		t.Fatalf("turns = %d", len(worker.puts))
	}
	deploy := func(projectID string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Merged", Asked: true,
			Take: true, ProjectID: projectID}
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Deploying.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{deploy("prj_api"), deploy("prj_ui")}},
	})
	if _, err := service.Get(inOwnChat(ctx), TopLevel); err != nil {
		t.Fatal(err)
	}
	stored, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Actions) != 2 {
		t.Fatalf("actions = %+v", stored.Actions)
	}
	for _, action := range stored.Actions {
		if want := action.ProjectID == "prj_api"; action.Asked != want {
			t.Errorf("the deploy of %s: asked %v, want %v", action.ProjectID, action.Asked, want)
		}
		if action.ProjectID == "prj_ui" && action.Status != ActionProposed {
			t.Errorf("the deploy nobody asked for is %s", action.Status)
		}
	}
}

// countingRuns counts the runs read.
type countingRuns struct{ looks *int }

func (stub countingRuns) RunsForFeature(context.Context, string) ([]execution.Run, error) {
	*stub.looks++
	return nil, nil
}

// A project with hundreds of work orders nobody started costs her state a
// bounded number of lookups.
func TestHerOwnChatsStateReadsFewRuns(t *testing.T) {
	features := projectFeatures{}
	for index := range 300 {
		features["prj_out"] = append(features["prj_out"], feature.Feature{
			ID: fmt.Sprintf("fea_%d", index), Title: fmt.Sprintf("Idea %d", index), State: feature.StateReady,
		})
	}
	looks := 0
	describer := StateDescriber{Projects: shop(), Agents: agentsStub{}, Features: features, Runs: countingRuns{&looks}}
	if _, err := describer.Describe(inOwnChat(t.Context()), TopLevel); err != nil {
		t.Fatal(err)
	}
	if looks > maxRunLooks {
		t.Fatalf("read the runs of %d work orders", looks)
	}
}

// A project deleted while on screen costs the message nothing, and a turn
// carried along with the next message says once where the user is.
func TestWhereTheUserIsIsSaidOnceOrNotAtAll(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	if _, err := service.Send(Viewing(inOwnChat(ctx), "prj_gone"), TopLevel, "Deploy this.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(worker.puts[0].Instructions, "The user is looking at") {
		t.Fatalf("she was told of a project there is not")
	}
	// The turn waits for its agent's sign-in; the next message carries it.
	stored, done, err := service.open(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	stored.Status, stored.SignIn = StatusIdle, &SignInWait{Agent: "codex", Since: service.now()}
	stored.LastTurn.Viewing = "prj_ui"
	err = service.write(stored)
	done()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(Viewing(inOwnChat(ctx), "prj_api"), TopLevel, "And this one.", "msg-2"); err != nil {
		t.Fatal(err)
	}
	put := worker.puts[len(worker.puts)-1].Instructions
	if len(worker.puts) != 2 || strings.Count(put, "The user is looking at") != 1 ||
		!strings.Contains(put, "The user is looking at the project “API” (prj_api).") || !strings.Contains(put, "Deploy this.") {
		t.Fatalf("the carried turn (%d turns):\n%s", len(worker.puts), put)
	}
}

// What lands while the user is on the standing call wakes her in her own
// chat to say it: the chat notes it, and her turn is told how to speak of it.
func TestWhatLandsOnACallWakesHerToSayIt(t *testing.T) {
	service, worker := shopService(t)
	ctx := t.Context()
	landed := "In API, “Orders”: work order merged."
	if err := service.Announce(ctx, "  "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing was announced: %v", err)
	}
	if err := service.Announce(ctx, landed); err != nil {
		t.Fatal(err)
	}
	if err := service.wakeChats(ctx, TopLevel); err != nil {
		t.Fatal(err)
	}
	if len(worker.puts) != 1 {
		t.Fatalf("she was woken %d times", len(worker.puts))
	}
	if put := worker.puts[0].Instructions; !strings.Contains(put, "- "+landed) ||
		!strings.Contains(put, "Open with a few words that get their attention") {
		t.Fatalf("her turn does not know what landed, or how to say it:\n%s", put)
	}
	stored, err := service.readChat(TopLevel, OwnChat)
	if err != nil {
		t.Fatal(err)
	}
	noted := false
	for _, message := range stored.Messages {
		noted = noted || (message.Role == "event" && message.Text == "Landed during the call: "+landed)
	}
	if !noted {
		t.Fatalf("the chat does not note it: %+v", stored.Messages)
	}
	// A note that lands while she answers something said aloud leaves that
	// the message her reply is held against.
	said := append(stored.Messages, Message{Role: "user", Text: "Yes, approve it.", Spoken: true}, Message{Role: "event", Text: "Landed."})
	if heard, ok := lastSaidTo(said); !ok || !heard.Spoken {
		t.Fatalf("her reply answers %+v", heard)
	}
}

// Her own chat sees what a project's own chat is busy with: a new app on
// its way has no work order to show for it yet.
func TestHerOwnChatSeesWhatAProjectsChatIsDoing(t *testing.T) {
	service, _ := shopService(t)
	if doing := service.DoingOf("prj_api"); doing != "" {
		t.Fatalf("an idle project is doing %q", doing)
	}
	if err := service.updateShared("prj_api", func(shared *sharedState) bool {
		shared.Launch = &Launch{Stage: LaunchVision}
		shared.Goal = &Goal{Title: "First version", Status: GoalActive, Items: []GoalItem{{ID: "a", Done: true}, {ID: "b"}}}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	doing := service.DoingOf("prj_api")
	if !strings.Contains(doing, "its vision is being written") || !strings.Contains(doing, `the goal "First version" by itself (1 of 2 done)`) {
		t.Fatalf("doing = %q", doing)
	}
	var builder strings.Builder
	StateDescriber{Doing: service.DoingOf}.writeDoing(&builder, "prj_api")
	if !strings.HasPrefix(builder.String(), "  - now: a new app on its way") {
		t.Fatalf("her state says %q", builder.String())
	}
}
