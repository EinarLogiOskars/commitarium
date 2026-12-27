package httpapi

import (
	"strings"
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

// A merge is the user's word unless the work is hers to finish: the
// watcher's approval of a merge she took on her own is refused for a work
// order whose merge waits for the user, and goes through for one that
// merges by itself or that the user handed her with a goal (ADR-044).
func TestMaykaMergesOnHerOwnOnlyWorkHandedToHer(t *testing.T) {
	for name, test := range map[string]struct {
		workOrder feature.Feature
		goal      *conversations.Goal
		merges    bool
		refusal   string
	}{
		"her own, its merge waits for the user": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyRequireUserApproval},
			refusal:   "merging it waits for your word",
		},
		"her own, no policy of its own": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByAssistant}, refusal: "merging it waits for your word",
		},
		"hers to finish": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyAutoAfterGates},
			merges:    true,
		},
		"the user's, handed with the goal": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByUser},
			goal:      &conversations.Goal{Status: conversations.GoalActive, Handed: []string{"fea_log"}},
			merges:    true,
		},
		"the user's, the goal stopped": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByUser},
			goal:      &conversations.Goal{Status: conversations.GoalStopped, Handed: []string{"fea_log"}},
			refusal:   "“Show the log” is your work order, so it waits for you",
		},
		"her own, in a goal that did not hand it": {
			workOrder: feature.Feature{CreatedBy: feature.CreatedByAssistant},
			goal:      &conversations.Goal{Status: conversations.GoalActive, Handed: []string{"fea_other"}},
			refusal:   "merging it waits for your word",
		},
	} {
		t.Run(name, func(t *testing.T) {
			stub := &conversationStub{goal: test.goal, action: conversations.Action{
				ID: "act_1", Status: conversations.ActionProposed,
				AssistantAction: featureartifact.AssistantAction{
					Type: featureartifact.AssistantMergeWorkOrder, WorkOrderID: "fea_log", Take: true,
				},
			}}
			test.workOrder.ID, test.workOrder.ProjectID, test.workOrder.Title = "fea_log", "prj_test", "Show the log"
			test.workOrder.State = feature.StateReadyToMerge
			features := &recordingFeatureService{getResult: test.workOrder}
			projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
			executions := &recordingExecutionService{runs: []execution.Run{
				{ID: "run_new", StartedAt: time.Now(), Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindMergeGate},
			}}
			workflow := &planningStarterStub{run: execution.Run{ID: "run_new", Status: execution.RunStatusSucceeded}}
			handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, features, nil, executions, nil, nil, nil, workflow, nil, nil, nil, nil, stub)
			err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1")
			if test.merges {
				if err != nil || workflow.receivedRunID != "run_new" || stub.resolvedStatus != conversations.ActionApplied {
					t.Fatalf("a merge of work handed to her: %v (merged %q, resolved %q)", err, workflow.receivedRunID, stub.resolvedStatus)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.refusal) || workflow.receivedRunID != "" || stub.resolvedStatus != "" {
				t.Fatalf("a merge on her own idea: %v (merged %q), want %q", err, workflow.receivedRunID, test.refusal)
			}
			// The user's word merges it.
			stub.action.Asked = true
			if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || workflow.receivedRunID != "run_new" {
				t.Fatalf("a merge the user asked for: %v (merged %q)", err, workflow.receivedRunID)
			}
		})
	}
}
