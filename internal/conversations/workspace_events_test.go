package conversations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// shopWithChat is shopService with the workspace's chat started.
func shopWithChat(t *testing.T) (*Service, *workerStub) {
	t.Helper()
	service, worker := shopService(t)
	seedChat(t, service, "grp_shop")
	return service, worker
}

// seedChat writes a chat in scope with a message from the user and actions.
func seedChat(t *testing.T, service *Service, scope string, actions ...Action) {
	t.Helper()
	stored, done, err := service.open(scope, "")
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

func eventLines(stored record) string {
	lines := make([]string, 0)
	for _, message := range stored.Messages {
		if message.Role == "event" {
			lines = append(lines, message.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// Work a workspace's chat started reports back there, naming its project;
// a project with no chat of its own reports to the workspace's chat; one
// with a chat of its own hears its own work there (W3).
func TestEventsRouteAcrossProjectAndWorkspaceChats(t *testing.T) {
	service, worker := shopWithChat(t)
	ctx := t.Context()
	created := Action{ID: "act_grp_1", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Orders endpoint", ProjectID: "prj_api", WorkOrderID: "fea_api",
	}, Status: ActionApplied, UpdatedAt: service.now()}
	seedChat(t, service, "grp_shop", created)
	seedChat(t, service, "prj_docs")
	// The API has a chat of its own, yet its work the workspace started
	// reports to the workspace.
	seedChat(t, service, "prj_api")

	works := map[string]map[string]work{
		"prj_api":  {"fea_api": {Title: "Orders endpoint", State: feature.StateImplementing, RunID: "run_a", RunStatus: execution.RunStatusRunning}},
		"prj_ui":   {"fea_ui": {Title: "Orders page", State: feature.StateImplementing, RunID: "run_u", RunStatus: execution.RunStatusRunning}},
		"prj_docs": {"fea_docs": {Title: "API guide", State: feature.StateImplementing, RunID: "run_d", RunStatus: execution.RunStatusRunning}},
	}
	snapshot := func(_ context.Context, scope string) (view, error) { return view{Work: works[scope]}, nil }
	look := func() {
		t.Helper()
		for _, scope := range []string{"prj_api", "prj_ui", "prj_docs"} {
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
	works["prj_api"]["fea_api"], works["prj_ui"]["fea_ui"], works["prj_docs"]["fea_docs"] =
		blocked("Orders endpoint"), blocked("Orders page"), blocked("API guide")
	look()

	group, err := service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	lines := eventLines(group)
	for _, want := range []string{
		`In “API” (prj_api): "Orders endpoint" is blocked: No database.`,
		`In “UI” (prj_ui): "Orders page" is blocked: No database.`,
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("the workspace's chat lacks %q:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "API guide") {
		t.Errorf("the docs' own chat's work reached the workspace's:\n%s", lines)
	}
	if api, _ := service.read("prj_api"); strings.Contains(eventLines(api), "Orders endpoint") {
		t.Errorf("the API's own chat heard the workspace's work: %q", eventLines(api))
	}
	docs, err := service.read("prj_docs")
	if err != nil || !strings.Contains(eventLines(docs), `"API guide" is blocked`) {
		t.Fatalf("the docs' chat: %q err=%v", eventLines(docs), err)
	}
	if chats, err := service.chatsOf("prj_ui"); err != nil || len(chats) != 0 {
		t.Fatalf("the UI gained chats: %+v err=%v", chats, err)
	}
	// She wakes in the workspace's chat to what happened in its projects.
	woken := false
	for _, put := range worker.puts {
		woken = woken || (strings.Contains(put.Instructions, "what happened in the workspace's projects") &&
			strings.Contains(put.Instructions, "In “API” (prj_api)"))
	}
	if !woken {
		t.Fatalf("the workspace's chat was not woken")
	}
}

// A report for a project with no chat of its own goes to its workspace's
// chat, naming it, while what it changes stays the project's.
func TestReportsForAChatlessProjectGoToItsWorkspace(t *testing.T) {
	service, _ := shopWithChat(t)
	ctx := t.Context()
	if err := service.Report(ctx, "prj_ui", PreviewFailure+": port 3000 is taken."); err != nil {
		t.Fatal(err)
	}
	group, err := service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	lines := eventLines(group)
	if !strings.Contains(lines, "In “UI” (prj_ui): "+PreviewFailure) || len(group.PendingEvents) != 1 {
		t.Fatalf("the workspace's chat: %q, pending %q", lines, group.PendingEvents)
	}
	shared, err := service.sharedOf("prj_ui")
	if err != nil || shared.PreviewFailedAt == nil {
		t.Fatalf("the UI's own state: %+v err=%v", shared, err)
	}
	if chats, _ := service.chatsOf("prj_ui"); len(chats) != 0 {
		t.Fatalf("the UI gained chats: %+v", chats)
	}
	// A project in no workspace and with no chat has nobody to tell.
	if err := service.Report(ctx, "prj_out", "Something."); err != nil {
		t.Fatal(err)
	}
	if chats, _ := service.chatsOf("prj_out"); len(chats) != 0 {
		t.Fatalf("a report started a chat: %+v", chats)
	}

	// The idle look tells the workspace's chat once per fingerprint.
	for range 2 {
		if err := service.tellIdle(ctx, route{"grp_shop", ""}, "prj_ui", "fp", "Open: P0.1"); err != nil {
			t.Fatal(err)
		}
		// Each turn the wake starts would only end busy; free the chat.
		stored, done, _ := service.open("grp_shop", "")
		stored.PendingEvents, stored.Status = nil, StatusIdle
		_ = service.write(stored)
		done()
	}
	group, _ = service.read("grp_shop")
	if count := strings.Count(eventLines(group), "In “UI” (prj_ui): Nothing is running"); count != 1 {
		t.Fatalf("told the idle look %d times:\n%s", count, eventLines(group))
	}
	if shared, _ := service.sharedOf("prj_ui"); shared.IdleLook != "fp" {
		t.Fatalf("the UI's fingerprint = %q", shared.IdleLook)
	}
}

// What a workspace's chat does for a project counts as the project's own:
// a blocker it is about to recover does not go to the user, its actions
// keep the work order active, and its brief writer and stack designer stop
// the project's chat from starting others (W3).
func TestWorkStartedFromTheWorkspaceCountsForTheProject(t *testing.T) {
	service, _ := shopWithChat(t)
	ctx := t.Context()
	at := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	if err := service.updateShared("prj_ui", func(shared *sharedState) bool {
		shared.Watched = map[string]string{"fea_ui": "implementing"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if service.AutopilotHandles(ctx, "prj_ui", "fea_ui", at) {
		t.Fatalf("nothing handles the UI's blocker yet")
	}
	seedChat(t, service, "grp_shop", Action{ID: "act_grp_2", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantRecoverWorkOrder, WorkOrderID: "fea_ui", How: "retry", Take: true, ProjectID: "prj_ui",
	}, Status: ActionProposed, UpdatedAt: at})
	if !service.AutopilotHandles(ctx, "prj_ui", "fea_ui", at) {
		t.Fatalf("the workspace's recover is not counted")
	}
	if active := service.AutopilotActiveAt(ctx, "prj_ui", "fea_ui"); !active.Equal(at) {
		t.Fatalf("active at %v, want %v", active, at)
	}

	stored, err := service.readProject(ctx, "prj_ui")
	if err != nil || stored.designing() || stored.writing("fea_ui") {
		t.Fatalf("helpers before any: err=%v", err)
	}
	if err := service.updateShared("grp_shop", func(shared *sharedState) bool {
		shared.Helpers = append(shared.Helpers,
			Helper{ID: "hlp_stack", Kind: HelperStack, ProjectID: "prj_ui"},
			Helper{ID: "hlp_brief", Kind: HelperBrief, WorkOrderID: "fea_ui", ProjectID: "prj_ui"},
			Helper{ID: "hlp_other", Kind: HelperStack, ProjectID: "prj_api"})
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if stored, err = service.readProject(ctx, "prj_ui"); err != nil || !stored.designing() || !stored.writing("fea_ui") {
		t.Fatalf("the workspace's helpers for the UI are not counted: err=%v", err)
	}
	if docs, _ := service.readProject(ctx, "prj_docs"); docs.designing() {
		t.Fatalf("another project's stack designer counted for the docs")
	}
	// Read for the project, they are never written into its state.
	if shared, _ := service.sharedOf("prj_ui"); len(shared.Helpers) != 0 {
		t.Fatalf("the UI's own helpers: %+v", shared.Helpers)
	}
}

// A project in a workspace reads both say's words, its own and its
// workspace's, and the workspace's notes; the workspace's chat sees its own
// say. Neither has a level (ADR-044).
func TestAProjectChatReadsItsWorkspacesSayAndNotes(t *testing.T) {
	projects := shop()
	words := map[string]string{"grp_shop": "Deploy after each change.", "prj_ui": "Keep the old checkout."}
	describer := StateDescriber{Projects: projects, Agents: agentsStub{}, Features: shopFeatures(),
		Groups: groupsStub{live: map[string]bool{"grp_shop": true}},
		Say:    func(scope string) Say { return Say{Words: words[scope]} },
		Notes: func(scope string) string {
			if scope == "grp_shop" {
				return "The API serves /v1/orders as JSON."
			}
			return ""
		},
	}
	state, err := describer.Describe(t.Context(), "prj_ui")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Your say here, how the user likes you to work: Keep the old checkout.",
		"The workspace's words, which hold here where this project's say is silent: Deploy after each change.",
		"## Its workspace: Shop (grp_shop)", "The API serves /v1/orders as JSON.",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("the UI's state lacks %q:\n%s", want, state)
		}
	}
	// A project she has noted nothing for says so, and still reads its
	// workspace's words.
	if api, _ := describer.Describe(t.Context(), "prj_api"); !strings.Contains(api,
		"Your say here, how the user likes you to work: nothing noted yet.") ||
		!strings.Contains(api, "Deploy after each change.") {
		t.Errorf("a project without words of its own:\n%s", api)
	}
	for _, gone := range []string{"Build everything", "Ask first", "its workspace's, since it sets no level"} {
		if strings.Contains(state, gone) {
			t.Errorf("the UI's state still names a level (%q):\n%s", gone, state)
		}
	}
	state, err = describer.Describe(t.Context(), "grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state, "## This workspace's say\nHow the user likes you to work in this workspace, in your words, "+
		"which its projects read too: Deploy after each change.") || strings.Contains(state, "Build everything") {
		t.Fatalf("the workspace's state:\n%s", state)
	}
	describer.Say = nil
	if state, _ = describer.Describe(t.Context(), "grp_shop"); !strings.Contains(state,
		"You have noted nothing yet on how the user likes you to work in this workspace.") {
		t.Fatalf("a workspace without a say:\n%s", state)
	}
	describer.Say = func(scope string) Say { return Say{Words: words[scope]} }

	// Long notes are cut.
	describer.Notes = func(string) string { return strings.Repeat("n", 3*maxGroupNotes) }
	state, _ = describer.Describe(t.Context(), "prj_ui")
	if !strings.Contains(state, "…(cut)") || strings.Count(state, "n") > 3*maxGroupNotes {
		t.Fatalf("the notes were not bounded")
	}
}

// set_say in a workspace's chat names a project only to set that project's;
// with none it is the workspace's. A workspace holds no goal, so she never
// drives one.
func TestSetSayInAWorkspaceNeedsNoProject(t *testing.T) {
	say := featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Words: "Deploy after each change."}
	if may, needs := InGroup(say); !may || needs {
		t.Fatalf("the workspace's own say: may %v needs %v", may, needs)
	}
	say.ProjectID = "prj_ui"
	if may, needs := InGroup(say); !may || !needs {
		t.Fatalf("a project's say: may %v needs %v", may, needs)
	}
	service, _ := shopWithChat(t)
	holdGoal(t, service, "grp_shop", "orders")
	if service.Driving(t.Context(), "grp_shop") {
		t.Fatalf("she is said to drive a workspace")
	}
}

// A workspace's continues of a project's work order count in the project's
// state, so the cap holds across its own chats and its workspace's.
func TestContinuesFromAWorkspaceCountForTheProject(t *testing.T) {
	service, _ := shopWithChat(t)
	if err := service.updateShared("prj_ui", func(shared *sharedState) bool {
		shared.AutoContinues = map[string]int{"fea_ui": maxAutoContinues - 1}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	group, err := service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	if service.continuedEnough("grp_shop", "prj_ui", &group, "fea_ui") {
		t.Fatalf("the last continue was refused")
	}
	if !service.continuedEnough("grp_shop", "prj_ui", &group, "fea_ui") {
		t.Fatalf("a continue past the cap was allowed")
	}
	shared, _ := service.sharedOf("prj_ui")
	if shared.AutoContinues["fea_ui"] != maxAutoContinues || len(group.AutoContinues) != 0 {
		t.Fatalf("counted %v in the project, %v in the workspace", shared.AutoContinues, group.AutoContinues)
	}
}

// In a workspace's chat, a card dismissed before a project's goal was handed
// to her no longer stands for that project's actions only, and only while
// that goal is on; the workspace has no goal of its own to hand back its
// own cards.
func TestAWorkspaceTurnHearsEachProjectsHandOver(t *testing.T) {
	service, _ := shopWithChat(t)
	ctx := t.Context()
	handed := service.now()
	if err := service.updateShared("prj_api", func(shared *sharedState) bool {
		shared.Goal = &Goal{Title: "Finish P0", Status: GoalActive, Items: []GoalItem{{ID: "orders"}}, StartedAt: handed}
		shared.BuildEverythingSince = &handed
		return true
	}); err != nil {
		t.Fatal(err)
	}
	before := handed.Add(-time.Hour)
	dismissed := func(id, projectID string) Action {
		return Action{ID: id, AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder,
			WorkOrderID: "fea_" + id, ProjectID: projectID}, Status: ActionDismissed, UpdatedAt: before}
	}
	actions := []Action{dismissed("api", "prj_api"), dismissed("ui", "prj_ui"), dismissed("own", "")}
	text := recentActionsBy(actions, service.handedOver(ctx, "grp_shop"))
	if strings.Count(text, "no longer stands") != 1 || !strings.Contains(text, "fea_api at") ||
		strings.Contains(strings.Split(text, "fea_ui")[1], "no longer stands") {
		t.Fatalf("while the API's goal is on:\n%s", text)
	}
	if !strings.Contains(text, "dismissed before the user handed you the goal; it no longer stands") {
		t.Fatalf("the hand-over is not worded for a goal:\n%s", text)
	}
	// Once the goal is stopped, the user's dismissals stand again.
	if _, err := service.StopGoal(ctx, "prj_api"); err != nil {
		t.Fatal(err)
	}
	if text = recentActionsBy(actions, service.handedOver(ctx, "grp_shop")); strings.Contains(text, "no longer stands") {
		t.Fatalf("after the API's goal stopped:\n%s", text)
	}
}
