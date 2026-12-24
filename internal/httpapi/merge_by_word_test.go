package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
)

// Mayka merges the work order the user told her to: its newest run, as the
// user's Merge would; and says plainly when it is not waiting to be merged,
// or cannot merge yet.
func TestMaykaMergesAWorkOrderAtItsMergeGate(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantMergeWorkOrder, WorkOrderID: "fea_log", Asked: true, Take: true,
		},
	}}
	features := &recordingFeatureService{getResult: feature.Feature{
		ID: "fea_log", ProjectID: "prj_test", Title: "Show the log", CreatedBy: feature.CreatedByAssistant,
		State: feature.StateReadyToMerge,
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	now := time.Now()
	executions := &recordingExecutionService{runs: []execution.Run{
		{ID: "run_old", StartedAt: now.Add(-time.Hour)},
		{ID: "run_new", StartedAt: now, Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindMergeGate},
	}}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_new", Status: execution.RunStatusSucceeded}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, stub)
	apply := func() error {
		stub.action.Status = conversations.ActionProposed
		return AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1")
	}

	if err := apply(); err != nil {
		t.Fatal(err)
	}
	if workflow.receivedRunID != "run_new" || workflow.receivedKey != "assistant-act_1" {
		t.Fatalf("merged %q with key %q", workflow.receivedRunID, workflow.receivedKey)
	}
	if stub.resolvedStatus != conversations.ActionApplied || stub.resolvedResult != "Merged “Show the log”." {
		t.Fatalf("resolved = %s %q", stub.resolvedStatus, stub.resolvedResult)
	}

	// Main moved past it: it is brought up to date first, which is not a merge.
	workflow.run.Status = execution.RunStatusRunning
	if err := apply(); err != nil || !strings.Contains(stub.resolvedResult, "brought up to date with main first") {
		t.Fatalf("behind main: %v %q", err, stub.resolvedResult)
	}

	workflow.err = validation.ErrRequired
	if err := apply(); err == nil || !strings.Contains(err.Error(), "could not be merged right now") {
		t.Fatalf("with a check not passed = %v", err)
	}

	workflow.err, workflow.receivedRunID = nil, ""
	executions.runs[1].WaitKind = execution.RunWaitKindBlocker
	if err := apply(); err == nil || !strings.Contains(err.Error(), "is not waiting to be merged") ||
		workflow.receivedRunID != "" {
		t.Fatalf("a run not at its merge gate = %v, merged %q", err, workflow.receivedRunID)
	}
}

// openWorkExecutions records the merge policy given to a project's open
// work, and answers the runs that wait at their merge gate.
type openWorkExecutions struct {
	*recordingExecutionService
	policies []project.MergePolicy
	waiting  []string
}

func (stub *openWorkExecutions) SetOpenMergePolicy(
	_ context.Context, _ string, policy project.MergePolicy,
) ([]string, error) {
	stub.policies = append(stub.policies, policy)
	return stub.waiting, nil
}

// mergingWorkflow records the runs merged, which happens in the background.
type mergingWorkflow struct {
	*planningStarterStub
	mu     sync.Mutex
	merged []string
	done   chan struct{}
}

func (stub *mergingWorkflow) Merge(_ context.Context, runID, _ string) (execution.Run, bool, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.merged = append(stub.merged, runID)
	if len(stub.merged) == 2 {
		close(stub.done)
	}
	return execution.Run{ID: runID}, true, nil
}

// A change of the say's level holds for the work already under way: raised
// to Build everything, what waited for its merge to be approved merges;
// lowered to Ask first, merges wait for the user again and nothing merges.
func TestChangingTheLevelReachesWorkUnderWay(t *testing.T) {
	for name, test := range map[string]struct {
		before, after project.AssistantMode
		policy        project.MergePolicy
		merges        bool
	}{
		"raised":  {project.AssistantModeAssists, project.AssistantModeBuilds, project.MergePolicyAutoAfterGates, true},
		"lowered": {project.AssistantModeBuilds, project.AssistantModeAssists, project.MergePolicyRequireUserApproval, false},
	} {
		t.Run(name, func(t *testing.T) {
			projects := &assistantModeProjects{recordingProjectService: &recordingProjectService{
				getByIDResult: project.Project{ID: "prj_app", AssistantMode: test.before},
			}}
			executions := &openWorkExecutions{
				recordingExecutionService: &recordingExecutionService{}, waiting: []string{"run_a", "run_b"},
			}
			workflow := &mergingWorkflow{planningStarterStub: &planningStarterStub{}, done: make(chan struct{})}
			waker := &wakingConversations{conversationStub: &conversationStub{}}
			handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, nil, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, waker)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/v1/projects/prj_app/assistant-mode",
				strings.NewReader(`{"assistant_mode":"`+string(test.after)+`"}`)))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			if projects.receivedMergePolicy != test.policy || len(executions.policies) != 1 || executions.policies[0] != test.policy {
				t.Fatalf("project policy %q, open work %v, want %q", projects.receivedMergePolicy, executions.policies, test.policy)
			}
			if test.merges {
				select {
				case <-workflow.done:
				case <-time.After(5 * time.Second):
					t.Fatal("the waiting runs were not merged")
				}
			} else {
				time.Sleep(50 * time.Millisecond)
			}
			workflow.mu.Lock()
			defer workflow.mu.Unlock()
			if merged := strings.Join(workflow.merged, ","); (merged == "run_a,run_b") != test.merges {
				t.Fatalf("merged = %q, want merges %t", merged, test.merges)
			}
		})
	}
}
