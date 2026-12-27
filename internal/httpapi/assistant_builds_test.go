package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// wakingConversations records what woke the assistant.
type wakingConversations struct {
	*conversationStub
	woken []string
}

func (stub *wakingConversations) Wake(_ context.Context, scope, _, text string) error {
	stub.woken = append(stub.woken, scope+": "+text)
	return nil
}

// While she holds a goal, a work order the user creates by hand is news to
// the assistant, told as a fact that it stays theirs; with no goal on, or
// for a session, it wakes no one (ADR-044).
func TestAWorkOrderTheUserAddsWakesTheAssistantThatHoldsAGoal(t *testing.T) {
	active := &conversations.Goal{Title: "Finish P0", Status: conversations.GoalActive}
	for name, test := range map[string]struct {
		goal  *conversations.Goal
		kind  feature.Kind
		wakes bool
	}{
		"a goal, a work order": {active, feature.KindWorkOrder, true},
		"no goal":              {nil, feature.KindWorkOrder, false},
		"a stopped goal":       {&conversations.Goal{Title: "Finish P0", Status: conversations.GoalStopped}, feature.KindWorkOrder, false},
		"a goal, a session":    {active, feature.KindSession, false},
	} {
		t.Run(name, func(t *testing.T) {
			features := &recordingFeatureService{createResult: feature.Feature{
				ID: "fea_sort", ProjectID: "prj_app", Title: "Sort the shelf", State: feature.StateDraft, Kind: test.kind,
			}}
			projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_app"}}
			waker := &wakingConversations{conversationStub: &conversationStub{goal: test.goal}}
			handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, waker)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_app/features",
				strings.NewReader(`{"title":"Sort the shelf","kind":"`+string(test.kind)+`"}`)))
			if recorder.Code != http.StatusCreated {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			woke := len(waker.woken) == 1 && strings.Contains(waker.woken[0], "“Sort the shelf” (fea_sort)") &&
				strings.Contains(waker.woken[0], "It is theirs")
			if woke != test.wakes {
				t.Fatalf("woken = %v, want woken %t", waker.woken, test.wakes)
			}
		})
	}
}

// The user may change a card's agents as well as its models; the
// coordinator refuses a choice that cannot run as it does any other
// (ADR-027).
func TestApprovingACardWithOtherAgentsIsCheckedLikeAnyChoice(t *testing.T) {
	later := time.Now().Add(time.Hour)
	card := conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked", Title: "Sort the shelf", Steps: "full",
			LeadAgent: "codex", LeadModel: "gpt-6-luna", ReviewerAgent: "claude", ReviewerModel: "claude-sonnet-5-5",
		},
	}
	for name, test := range map[string]struct {
		body   string
		limits []execution.LimitWait
		code   string
		lead   string
	}{
		"swapped agents and models": {
			body: `{"lead_agent":"claude","lead_model":"claude-sonnet-5-5","reviewer_agent":"codex","reviewer_model":"gpt-6-luna"}`,
			lead: "claude",
		},
		"an agent without its model": {body: `{"lead_agent":"claude"}`, code: "model_unavailable"},
		"an agent that is gone":      {body: `{"lead_agent":"codex-old"}`, code: "agent_not_found"},
		"an agent at its limit, started": {
			body:   `{"start":true,"lead_agent":"claude","lead_model":"claude-sonnet-5-5"}`,
			limits: []execution.LimitWait{{AgentID: "claude", ResetsAt: &later}}, code: "agent_at_limit",
		},
	} {
		t.Run(name, func(t *testing.T) {
			stub := &conversationStub{action: card}
			features := &recordingFeatureService{createResult: feature.Feature{
				ID: "fea_sort", ProjectID: "prj_test", Title: "Sort the shelf", State: feature.StateDraft,
			}}
			projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
			executions := &waitingExecutions{recordingExecutionService: &recordingExecutionService{}, limitWaits: test.limits}
			handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, nil, nil,
				offeredModels, nil, nil, stub, testAgents())
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
				"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(test.body)))
			if test.code != "" {
				if !strings.Contains(recorder.Body.String(), test.code) || features.createCalls != 0 {
					t.Fatalf("status %d: %s (created %d), want %s", recorder.Code, recorder.Body.String(), features.createCalls, test.code)
				}
				return
			}
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			chosen := features.receivedOverrides.AgentProviders
			if chosen == nil || chosen.LeadAgent != test.lead || chosen.Lead != project.AgentProviderClaude ||
				chosen.ReviewerAgent != "codex" || features.receivedOverrides.AgentModels.Lead != "claude-sonnet-5-5" {
				t.Fatalf("agents = %+v models = %+v", chosen, features.receivedOverrides.AgentModels)
			}
			if !strings.Contains(stub.resolvedResult, "The user chose lead agent claude") {
				t.Fatalf("result = %q", stub.resolvedResult)
			}
		})
	}
}

func TestBriefEarlyNoteNamesTheWorkAndSaysNotToWait(t *testing.T) {
	note := briefEarlyNote(conversations.Wait{Title: "Build the app foundation"})
	for _, want := range []string{"“Build the app foundation”", "has not merged", "Do not ask whether to wait"} {
		if !strings.Contains(note, want) {
			t.Fatalf("note %q lacks %q", note, want)
		}
	}
}

// A new work order of hers runs through and merges by itself only when it
// was handed to her to finish: the user's message asked for it and left it
// to her (finish, with asked), or it is for an item of the goal she holds.
// Anything else keeps the project's own policies, so its merge waits for
// the user's word (ADR-044).
func TestOnlyHandedWorkOrdersAreCreatedToFinishThemselves(t *testing.T) {
	holding := &conversations.Goal{Title: "Finish P0", Status: conversations.GoalActive,
		Items: []conversations.GoalItem{{ID: "sort", Title: "Sort the shelf"}}}
	stopped := &conversations.Goal{Title: "Finish P0", Status: conversations.GoalStopped,
		Items: []conversations.GoalItem{{ID: "sort", Title: "Sort the shelf"}}}
	for name, test := range map[string]struct {
		finish, asked bool
		item          string
		goal          *conversations.Goal
		finishes      bool
	}{
		"asked for and left to her":         {finish: true, asked: true, finishes: true},
		"asked for, worked on together":     {asked: true},
		"finish without the user's word":    {finish: true},
		"her own idea":                      {},
		"for an item of her goal":           {item: "sort", goal: holding, finishes: true},
		"for an item outside her goal":      {item: "count", goal: holding},
		"no item, while she holds a goal":   {goal: holding},
		"for an item of a stopped goal":     {item: "sort", goal: stopped},
		"for a vision item, without a goal": {item: "sort"},
	} {
		t.Run(name, func(t *testing.T) {
			stub := &conversationStub{goal: test.goal, action: conversations.Action{
				ID: "act_1", Status: conversations.ActionProposed,
				AssistantAction: featureartifact.AssistantAction{
					Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked", Title: "Sort the shelf", Steps: "quick",
					LeadAgent: "codex", LeadModel: "gpt-6-luna", VisionItemID: test.item,
					Take: true, Finish: test.finish, Asked: test.asked,
				},
			}}
			features := &recordingFeatureService{createResult: feature.Feature{
				ID: "fea_sort", ProjectID: "prj_test", Title: "Sort the shelf", State: feature.StateDraft,
			}}
			projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
			handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, nil, nil, nil, nil, nil, nil,
				offeredModels, nil, nil, stub, testAgents())
			// Approved without starting it: how it is created is the same
			// when the watcher applies it for her.
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
				"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			if features.createCalls != 1 || features.receivedOverrides.CreatedBy != feature.CreatedByAssistant {
				t.Fatalf("created %d, by %q", features.createCalls, features.receivedOverrides.CreatedBy)
			}
			merge, autonomy := features.receivedOverrides.MergePolicy, features.receivedOverrides.AutonomyPolicy
			if !test.finishes {
				if merge != nil || autonomy != nil {
					t.Fatalf("merge %v, autonomy %v, want the project's own policies", merge, autonomy)
				}
				return
			}
			if merge == nil || *merge != project.MergePolicyAutoAfterGates ||
				autonomy == nil || *autonomy != project.AutonomyPolicyRunToCompletion {
				t.Fatalf("merge %v, autonomy %v, want it to run through and merge by itself", merge, autonomy)
			}
		})
	}
}
