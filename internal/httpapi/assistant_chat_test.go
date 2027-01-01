package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/orchestration"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

type conversationStub struct {
	// packageRetries counts RetryPackages, by project and request.
	packageRetries map[string]int
	// acted records the tool's calls by attempt; actResult and actErr
	// answer them.
	acted          map[string][]featureartifact.AssistantAction
	actResult      string
	actErr         error
	action         conversations.Action
	resolvedStatus conversations.ActionStatus
	resolvedResult string
	// resolvedCreated is what the resolved action created.
	resolvedCreated conversations.Created
	settled         bool
	goalLevel       int
	// handling names the work orders autopilot is on.
	handling map[string]bool
	// blockedAt is the blocker time attention last asked about.
	blockedAt time.Time
	// goalErr is what starting a goal answers.
	goalErr error
	// activeAt is when autopilot last moved each work order on.
	activeAt map[string]time.Time
	// settings are the assistant's; an empty agent means not set up.
	settings conversations.Settings
	// goal is the conversation's autopilot goal.
	goal *conversations.Goal
	// queued names the work each work order's queued start waits for.
	queued map[string]conversations.Wait
	// developer is whether the user's app shows Developer mode.
	developer bool
	// actions are the conversation's cards.
	actions []conversations.Action
	// retries counts RetryTurn calls; retryErr is what they answer.
	retries  int
	retryErr error
	// say is Mayka's words in the say of sayScope, as set_say kept them.
	say      string
	sayScope string
	// handedScope, handedTitle and handedItems are the plan Build it handed
	// her as a goal; handErr is what handing it answers.
	handedScope, handedTitle string
	handedItems              []string
	handErr                  error
	// dropped is the goal item drop_goal_item dropped, with its reason.
	dropped string
}

func (stub *conversationStub) SetSay(_ context.Context, scope, words string) error {
	stub.say, stub.sayScope = words, scope
	return nil
}

func (stub *conversationStub) HandItems(_ context.Context, scope, title string, itemIDs []string) (conversations.Conversation, error) {
	stub.handedScope, stub.handedTitle, stub.handedItems = scope, title, itemIDs
	return conversations.Conversation{Scope: scope}, stub.handErr
}

// Driving reports whether a goal is on, as the service does.
func (stub *conversationStub) Driving(context.Context, string) bool {
	return stub.goal != nil && stub.goal.Status == conversations.GoalActive
}

func (stub *conversationStub) RetryTurn(_ context.Context, scope string) (conversations.Conversation, error) {
	stub.retries++
	return conversations.Conversation{Scope: scope, Status: conversations.StatusRunning}, stub.retryErr
}

func (stub *conversationStub) QueuedStarts(context.Context, string) (map[string]conversations.Wait, error) {
	return stub.queued, nil
}

// testAgents are a Codex and a Claude agent, both connected.
func testAgents() *recordingAgentService {
	return &recordingAgentService{agents: map[string]agent.Agent{
		"codex":  {ID: "codex", Name: "Codex", Provider: project.AgentProviderCodex},
		"claude": {ID: "claude", Name: "Claude", Provider: project.AgentProviderClaude},
	}}
}

func (stub *conversationStub) AutopilotHandles(_ context.Context, _, workOrderID string, blockedAt time.Time) bool {
	stub.blockedAt = blockedAt
	return stub.handling[workOrderID]
}

func (stub *conversationStub) AutopilotActiveAt(_ context.Context, _, workOrderID string) time.Time {
	return stub.activeAt[workOrderID]
}

func (stub *conversationStub) Settings(context.Context) (conversations.Settings, error) {
	settings := stub.settings
	settings.AskBefore = conversations.DefaultAskBefore
	return settings, nil
}

func (stub *conversationStub) Act(_ context.Context, attemptID string, action featureartifact.AssistantAction) (string, error) {
	if stub.acted == nil {
		stub.acted = map[string][]featureartifact.AssistantAction{}
	}
	stub.acted[attemptID] = append(stub.acted[attemptID], action)
	return stub.actResult, stub.actErr
}

func (stub *conversationStub) RequiresApproval(ctx context.Context, model string) bool {
	settings, _ := stub.Settings(ctx)
	return settings.RequiresApproval(model)
}

func (stub *conversationStub) SaveSettings(_ context.Context, settings conversations.Settings) (conversations.Settings, error) {
	return settings, nil
}

func (stub *conversationStub) Get(context.Context, string) (conversations.Conversation, error) {
	return conversations.Conversation{Goal: stub.goal, Developer: stub.developer, Actions: stub.actions}, nil
}

func (stub *conversationStub) Send(context.Context, string, string, string) (conversations.Conversation, error) {
	return conversations.Conversation{}, nil
}

func (stub *conversationStub) SaveNotes(context.Context, string, string) (conversations.Conversation, error) {
	return conversations.Conversation{}, nil
}

func (stub *conversationStub) Action(context.Context, string, string) (conversations.Action, error) {
	return stub.action, nil
}

func (stub *conversationStub) StartGoal(_ context.Context, scope string, level int) (conversations.Conversation, error) {
	stub.goalLevel = level
	return conversations.Conversation{Scope: scope}, stub.goalErr
}

func (stub *conversationStub) DropGoalItem(_ context.Context, _, itemID, reason string) (string, error) {
	stub.dropped = itemID + ": " + reason
	return "Dropped it from the goal.", nil
}

func (stub *conversationStub) ActiveGoals(context.Context) (map[string]conversations.Goal, error) {
	return map[string]conversations.Goal{}, nil
}

func (stub *conversationStub) StartLaunch(_ context.Context, scope string) (conversations.Conversation, error) {
	return conversations.Conversation{Scope: scope}, nil
}

func (stub *conversationStub) ActiveLaunches(context.Context) (map[string]conversations.LaunchStage, error) {
	return map[string]conversations.LaunchStage{}, nil
}

func (stub *conversationStub) StopGoal(_ context.Context, scope string) (conversations.Conversation, error) {
	return conversations.Conversation{Scope: scope}, nil
}

func (stub *conversationStub) Resolve(_ context.Context, _ string, _ string, status conversations.ActionStatus, result string, created conversations.Created) (conversations.Conversation, error) {
	stub.resolvedStatus, stub.resolvedResult, stub.resolvedCreated = status, result, created
	return conversations.Conversation{}, nil
}

func (stub *conversationStub) BeginApproval(context.Context, string, string) (func(), error) {
	return func() {}, nil
}

// RetryPackages counts as the service does: one more try a request.
func (stub *conversationStub) RetryPackages(_ context.Context, projectID, requestID string) bool {
	if stub.packageRetries[projectID+"/"+requestID] >= 1 {
		return false
	}
	if stub.packageRetries == nil {
		stub.packageRetries = map[string]int{}
	}
	stub.packageRetries[projectID+"/"+requestID]++
	return true
}

func (stub *conversationStub) Settle(_ context.Context, _, _, result string) (conversations.Conversation, error) {
	stub.resolvedStatus, stub.resolvedResult, stub.settled = conversations.ActionApplied, result, true
	return conversations.Conversation{}, nil
}

func TestApprovingAnAssistantActionRunsItAndPremiumNeedsConfirmation(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed, Premium: []string{"claude-fable-5-1"},
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Reason: "Tricky", Title: "Sync meals", Steps: "quick",
			LeadAgent: "claude", LeadModel: "claude-fable-5-1",
		},
	}}
	features := &recordingFeatureService{createResult: feature.Feature{ID: "fea_sync", ProjectID: "prj_test", Title: "Sync meals", State: feature.StateDraft}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())
	approve := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(body)))
		return recorder
	}

	if recorder := approve(`{}`); recorder.Code != http.StatusConflict ||
		!strings.Contains(recorder.Body.String(), "premium_approval_required") || features.createCalls != 0 {
		t.Fatalf("a premium action ran without confirmation: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder := approve(`{"confirm_premium":true}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if features.receivedOverrides.CreatedBy != feature.CreatedByAssistant {
		t.Fatalf("the assistant's work order is created by %q", features.receivedOverrides.CreatedBy)
	}
	if features.receivedTitle != "Sync meals" || features.receivedOverrides.Steps == nil ||
		!features.receivedOverrides.Steps.SkipPlan || !features.receivedOverrides.Steps.SkipReviewer {
		t.Fatalf("work order = %q %+v", features.receivedTitle, features.receivedOverrides)
	}
	// The assistant's choice, with the lead named for the skipped reviewer.
	if chosen := features.receivedOverrides.AgentProviders; chosen == nil || chosen.LeadAgent != "claude" ||
		chosen.ReviewerAgent != "claude" || features.receivedOverrides.AgentModels.Reviewer != "claude-fable-5-1" {
		t.Fatalf("agents = %+v models = %+v", chosen, features.receivedOverrides.AgentModels)
	}
	if stub.resolvedStatus != conversations.ActionApplied || !strings.Contains(stub.resolvedResult, "Sync meals") {
		t.Fatalf("resolved = %s %q", stub.resolvedStatus, stub.resolvedResult)
	}
}

func TestAutopilotAppliesActionsThroughTheSameApproval(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed, Premium: []string{"claude-fable-5-1"},
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Reason: "Tricky", Title: "Sync meals", Steps: "quick",
			LeadAgent: "claude", LeadModel: "claude-fable-5-1",
		},
	}}
	features := &recordingFeatureService{createResult: feature.Feature{ID: "fea_sync", ProjectID: "prj_test", Title: "Sync meals", State: feature.StateDraft}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())
	apply := AssistantActionApplier(handler)

	if err := apply(t.Context(), "prj_test", "act_1"); err == nil ||
		!strings.Contains(err.Error(), "it uses claude-fable-5-1, which needs your approval") || features.createCalls != 0 {
		t.Fatalf("autopilot got past the premium approval: %v", err)
	}

	stub.action = conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartAutopilot, Reason: "Finish the core", Priority: 1,
		},
	}
	// A goal is only the user's to hand Mayka (ADR-044): the watcher starts
	// none she thought of herself; the user's approval of the card does.
	if err := apply(t.Context(), "prj_test", "act_1"); err == nil ||
		!strings.Contains(err.Error(), "handing Mayka that work waits for your word") || stub.goalLevel != 0 ||
		stub.resolvedStatus != "" {
		t.Fatalf("autopilot started a goal: %v (level %d)", err, stub.goalLevel)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
	if recorder.Code != http.StatusOK || stub.goalLevel != 1 || stub.resolvedStatus != conversations.ActionApplied ||
		!strings.Contains(stub.resolvedResult, "P1") {
		t.Fatalf("goal level %d, resolved %s %q: %d %s", stub.goalLevel, stub.resolvedStatus, stub.resolvedResult,
			recorder.Code, recorder.Body.String())
	}

	// When the user's own message said to build it, she takes the goal: the
	// watcher's approval starts it, the whole vision included.
	stub.goalLevel, stub.resolvedStatus, stub.resolvedResult = 0, "", ""
	stub.action.Status, stub.action.Asked, stub.action.Take = conversations.ActionProposed, true, true
	stub.action.Priority = conversations.AllPriorities
	if err := apply(t.Context(), "prj_test", "act_1"); err != nil || stub.goalLevel != conversations.AllPriorities ||
		stub.resolvedStatus != conversations.ActionApplied || !strings.Contains(stub.resolvedResult, "the vision") {
		t.Fatalf("a goal the user asked for: %v (level %d, resolved %s %q)", err, stub.goalLevel, stub.resolvedStatus,
			stub.resolvedResult)
	}
}

// drop_goal_item, which Mayka always takes, applies through the watcher's
// approval: the goal no longer counts the item.
func TestDroppingAGoalItemApplies(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantDropGoalItem, Reason: "The user skips it", VisionItemID: "bc",
		},
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if stub.dropped != "bc: The user skips it" || stub.resolvedStatus != conversations.ActionApplied {
		t.Fatalf("dropped %q, resolved %s", stub.dropped, stub.resolvedStatus)
	}
}

// Starting autopilot on a priority whose items are all done settles the
// card as already done, rather than leave it for the user with an error.
func TestAutopilotOnFinishedWorkIsAlreadyDone(t *testing.T) {
	stub := &conversationStub{
		action: conversations.Action{
			ID: "act_1", Status: conversations.ActionProposed,
			AssistantAction: featureartifact.AssistantAction{
				Type: featureartifact.AssistantStartAutopilot, Reason: "Build the first version", Priority: 0,
			},
		},
		goalErr: fmt.Errorf("%w in P0", conversations.ErrNothingLeft),
	}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", recorder.Code, recorder.Body.String())
	}
	if !stub.settled || stub.resolvedResult != "Already done." {
		t.Fatalf("settled %v, result %q", stub.settled, stub.resolvedResult)
	}
}

// A work order queued behind other work is created without starting, and
// the work order list says what it waits for.
func TestAHeldCreateIsNotStartedAndListsWhatItWaitsFor(t *testing.T) {
	stub := &conversationStub{
		action: conversations.Action{
			ID: "act_1", Status: conversations.ActionProposed, HoldStart: true,
			AssistantAction: featureartifact.AssistantAction{
				Type: featureartifact.AssistantCreateWorkOrder, Reason: "Same form", Title: "Show notes", Steps: "quick",
				LeadAgent: "codex", LeadModel: "gpt-5.5", After: "Add mood",
			},
		},
		queued: map[string]conversations.Wait{"fea_notes": {Title: "Add mood"}},
	}
	features := &recordingFeatureService{
		createResult: feature.Feature{ID: "fea_notes", ProjectID: "prj_test", Title: "Show notes", State: feature.StateDraft},
		listResult:   []feature.Feature{{ID: "fea_notes", ProjectID: "prj_test", Title: "Show notes", State: feature.StateDraft}},
	}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())

	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if features.createCalls != 1 || stub.resolvedStatus != conversations.ActionApplied ||
		strings.Contains(stub.resolvedResult, "started") {
		t.Fatalf("created %d, resolved %s %q", features.createCalls, stub.resolvedStatus, stub.resolvedResult)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/projects/prj_test/features", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"queued_after":"Add mood"`) {
		t.Fatalf("list %d: %s", recorder.Code, recorder.Body.String())
	}
}

// Mayka never acts on a work order the user created by hand on her own,
// whatever her say, unless the user handed it over with a goal or asked for
// that action in the chat; the user's own approval of the same card may
// (ADR-041).
func TestAutopilotLeavesTheUsersWorkOrdersToTheUser(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantContinueWorkOrder, Reason: "The draft has been waiting", WorkOrderID: "fea_users",
		},
	}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_users", ProjectID: "prj_test", Title: "Prevent logging future nights", CreatedBy: feature.CreatedByUser,
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test", App: true}}
	executions := &recordingExecutionService{runs: []execution.Run{{ID: "run_1", StartedAt: time.Now(), Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker}}}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_1"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, stub)
	apply := AssistantActionApplier(handler)

	err := apply(t.Context(), "prj_test", "act_1")
	if err == nil || !strings.Contains(err.Error(), "“Prevent logging future nights” is your work order, so it waits for you") ||
		workflow.receivedRunID != "" || stub.resolvedStatus != "" {
		t.Fatalf("autopilot acted on the user's work order: %v (run %q)", err, workflow.receivedRunID)
	}

	// The user approves the same card: it runs.
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
	if recorder.Code != http.StatusOK || workflow.receivedRunID != "run_1" || stub.resolvedStatus != conversations.ActionApplied {
		t.Fatalf("the user's approval: %d %s", recorder.Code, recorder.Body.String())
	}

	// Handed over with a goal, it is autopilot's too.
	stub.resolvedStatus, workflow.receivedRunID = "", ""
	stub.goal = &conversations.Goal{Status: conversations.GoalActive, Handed: []string{"fea_users"}}
	if err := apply(t.Context(), "prj_test", "act_1"); err != nil || workflow.receivedRunID != "run_1" {
		t.Fatalf("a handed work order: %v (run %q)", err, workflow.receivedRunID)
	}

	// Asked for by the user in the chat, she may take it.
	stub.resolvedStatus, workflow.receivedRunID, stub.goal = "", "", nil
	stub.action.Asked = true
	if err := apply(t.Context(), "prj_test", "act_1"); err != nil || workflow.receivedRunID != "run_1" {
		t.Fatalf("an asked continue: %v (run %q)", err, workflow.receivedRunID)
	}
	// Asking her hands the work order over: it is hers to drive from now on.
	if !slices.Equal(features.handedOver, []string{"fea_users"}) {
		t.Fatalf("handed over = %v, want the asked work order", features.handedOver)
	}
}

func TestContinuingAWorkOrderRecoversItsNewestRunWithGuidance(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantContinueWorkOrder, Reason: "The audit comment is missing",
			WorkOrderID: "fea_log", Guidance: "Post the audit comment, then finish.",
		},
	}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_log", ProjectID: "prj_test", Title: "Show the log", CreatedBy: feature.CreatedByAssistant,
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	now := time.Now()
	executions := &recordingExecutionService{runs: []execution.Run{
		{ID: "run_old", StartedAt: now.Add(-time.Hour)}, {ID: "run_new", StartedAt: now, Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker},
	}}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_new"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, stub)

	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if workflow.receivedRunID != "run_new" || workflow.receivedRecovery.Action != orchestration.RecoveryActionContinue ||
		workflow.receivedRecovery.Message != "Post the audit comment, then finish." {
		t.Fatalf("recovered %q with %+v", workflow.receivedRunID, workflow.receivedRecovery)
	}
	if stub.resolvedStatus != conversations.ActionApplied || !strings.Contains(stub.resolvedResult, "with guidance") {
		t.Fatalf("resolved = %s %q", stub.resolvedStatus, stub.resolvedResult)
	}

	workflow.err = orchestration.ErrRecoveryNotAllowed
	stub.action.Status = conversations.ActionProposed
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err == nil ||
		!strings.Contains(err.Error(), "not waiting on a blocker") {
		t.Fatalf("continuing a run that is not blocked = %v", err)
	}
}

func TestStartingAWorkOrderJudgesPremiumOnTheModelsThatWillRun(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, Reason: "Next", WorkOrderID: "fea_edit",
		},
	}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_edit", ProjectID: "prj_test", Title: "Correct entries", State: feature.StateDraft,
		AgentModels: project.AgentModels{Lead: "gpt-5.6-sol", Reviewer: "claude-fable-5-1"},
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub)
	approve := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(body)))
		return recorder
	}

	if recorder := approve(`{"start":true}`); recorder.Code != http.StatusConflict ||
		!strings.Contains(recorder.Body.String(), "claude-fable-5-1") {
		t.Fatalf("a start on the work order's premium reviewer was not held: %d %s", recorder.Code, recorder.Body.String())
	}
	// Choosing another reviewer needs no premium approval; the start itself
	// then fails in this stub, past the premium check.
	if recorder := approve(`{"start":true,"reviewer_model":"claude-opus-5-5"}`); strings.Contains(recorder.Body.String(), "premium_approval_required") {
		t.Fatalf("the user's non-premium choice was still held: %d %s", recorder.Code, recorder.Body.String())
	}
}

// A Start pressed on a work order that already started settles the card
// rather than fail; autopilot's own try does the same, so nothing is left
// waiting for the user's approval.
func TestStartingAWorkOrderThatAlreadyStartedSettlesTheCard(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, Reason: "Next", Title: "Start the beginner glossary",
			WorkOrderID: "fea_glossary",
		},
	}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_glossary", ProjectID: "prj_test", Title: "Add a beginner glossary", State: feature.StatePlanning,
		CreatedBy: feature.CreatedByAssistant,
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	executions := &recordingExecutionService{runs: []execution.Run{{ID: "run_1", StartedAt: time.Now()}}}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_1"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, stub)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{"start":true}`)))
	if recorder.Code != http.StatusOK || !stub.settled || stub.resolvedResult != "Already started." {
		t.Fatalf("pressed Start late: %d %s (settled %v, %q)", recorder.Code, recorder.Body.String(), stub.settled, stub.resolvedResult)
	}

	// A continue on a run no longer blocked settles too, for autopilot.
	stub.settled, stub.resolvedResult = false, ""
	stub.action.Type, stub.action.Status = featureartifact.AssistantContinueWorkOrder, conversations.ActionProposed
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || !stub.settled ||
		workflow.receivedRunID != "" {
		t.Fatalf("autopilot's late continue: %v (settled %v, recovered %q)", err, stub.settled, workflow.receivedRunID)
	}
}

// The assistant may not choose an effort above the user's highest (ADR-031).
func TestAnAssistantStartAboveTheEffortCeilingIsRefused(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantStartWorkOrder, Reason: "Next", WorkOrderID: "fea_edit",
			LeadEffort: "xhigh",
		},
	}, settings: conversations.Settings{MaxEffort: "high"}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_edit", ProjectID: "prj_test", Title: "Correct entries", State: feature.StateReady,
		AgentModels: project.AgentModels{Lead: "gpt-6.1-sol", Reviewer: "claude-sonnet-5-5"},
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{"start":true}`)))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "effort_above_ceiling") {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestTheTopLevelCreatesAppsAndProjectsDoTheRest(t *testing.T) {
	for name, test := range map[string]struct {
		scope  string
		action featureartifact.AssistantActionType
		code   string
	}{
		"a work order at the top level": {"commitarium", featureartifact.AssistantCreateWorkOrder, "action_needs_project"},
		// Only a project in a workspace adds a sibling app.
		"an app inside a project": {"prj_test", featureartifact.AssistantCreateApp, "action_not_here"},
	} {
		stub := &conversationStub{action: conversations.Action{
			ID: "act_1", Status: conversations.ActionProposed,
			AssistantAction: featureartifact.AssistantAction{
				Type: test.action, Reason: "Asked", Title: "Tips", Description: "A tip calculator.", Steps: "quick",
			},
		}}
		projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
		handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/"+test.scope+"/actions/act_1/approve", strings.NewReader(`{}`)))
		if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), test.code) {
			t.Errorf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
}

// Retry runs the assistant's failed turn again; with none failed it says so.
func TestRetryingTheAssistantsFailedTurn(t *testing.T) {
	stub := &conversationStub{}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&recordingProjectService{}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents())
	retry := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/prj_test/retry", nil))
		return recorder
	}
	if recorder := retry(); recorder.Code != http.StatusAccepted || stub.retries != 1 ||
		!strings.Contains(recorder.Body.String(), `"status":"running"`) {
		t.Fatalf("retry = %d %s", recorder.Code, recorder.Body.String())
	}
	stub.retryErr = conversations.ErrNothingToRetry
	if recorder := retry(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "nothing_to_retry") {
		t.Fatalf("retry with nothing failed = %d %s", recorder.Code, recorder.Body.String())
	}
}
