package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/orchestration"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
)

func TestMergeRunUsesIdempotentGuardedWorkflow(t *testing.T) {
	now := time.Date(2026, time.September, 11, 17, 0, 0, 0, time.UTC)
	run := execution.Run{
		ID: "run_merge", FeatureID: "fea_test", Status: execution.RunStatusSucceeded,
		AgentProviders: project.DefaultAgentProviders(),
		MergePolicy:    project.MergePolicyRequireUserApproval,
		StartedAt:      now, UpdatedAt: now, EndedAt: &now,
	}
	workflow := &planningStarterStub{run: run}
	handler := NewWithWorkspaceAndRealWorkflowService(
		nil, nil, nil, planningExecutionStub{}, nil, nil, nil, workflow,
	)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/runs/run_merge/merge", nil)
	request.Header.Set("Idempotency-Key", "merge-approved-revision")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || workflow.receivedRunID != run.ID ||
		workflow.receivedKey != "merge-approved-revision" {
		t.Fatalf("merge response status=%d run=%q key=%q body=%s", recorder.Code, workflow.receivedRunID, workflow.receivedKey, recorder.Body.String())
	}
	var response runResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil ||
		response.ID != run.ID || response.Status != execution.RunStatusSucceeded {
		t.Fatalf("decode merge response: response=%+v err=%v", response, err)
	}
}

// ensuringWorkflowStub records the validation job it was asked for.
type ensuringWorkflowStub struct {
	*planningStarterStub
	ensured []string
	status  validation.Status
}

func (stub *ensuringWorkflowStub) EnsureValidationJob(_ context.Context, runID string) (validation.Job, bool, error) {
	stub.ensured = append(stub.ensured, runID)
	return validation.Job{ID: "val_new", Status: stub.status}, stub.status == validation.StatusPending, nil
}

// A merge that waits for validation with no job gets one, and says it runs.
func TestAMergeWaitingForValidationStartsIt(t *testing.T) {
	for status, says := range map[validation.Status]string{
		validation.StatusPending: "It is running now.",
		validation.StatusFailed:  "Validation failed for this revision",
	} {
		workflow := &ensuringWorkflowStub{planningStarterStub: &planningStarterStub{err: validation.ErrRequired}, status: status}
		handler := NewWithWorkspaceAndRealWorkflowService(
			nil, nil, nil, planningExecutionStub{}, nil, nil, nil, workflow,
		)
		request := httptest.NewRequest(http.MethodPost, "/api/v1/runs/run_merge/merge", nil)
		request.Header.Set("Idempotency-Key", "needs-validation")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		body := recorder.Body.String()
		if recorder.Code != http.StatusConflict || len(workflow.ensured) != 1 || workflow.ensured[0] != "run_merge" ||
			!strings.Contains(body, `"code":"validation_not_passed"`) || !strings.Contains(body, says) ||
			(status == validation.StatusFailed && strings.Contains(body, "running now")) {
			t.Fatalf("%s: merge = %d %s, ensured %v", status, recorder.Code, body, workflow.ensured)
		}
	}
}

func TestMergeRunRequiresKeyAndReadyRevision(t *testing.T) {
	workflow := &planningStarterStub{err: orchestration.ErrImplementationNotAllowed}
	handler := NewWithWorkspaceAndRealWorkflowService(
		nil, nil, nil, planningExecutionStub{}, nil, nil, nil, workflow,
	)
	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(
		http.MethodPost, "/api/v1/runs/run_merge/merge", nil,
	))
	if missing.Code != http.StatusBadRequest || workflow.receivedRunID != "" {
		t.Fatalf("missing key status=%d workflow_run=%q", missing.Code, workflow.receivedRunID)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/runs/run_merge/merge", nil)
	request.Header.Set("Idempotency-Key", "not-ready")
	conflict := httptest.NewRecorder()
	handler.ServeHTTP(conflict, request)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("not-ready status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	var response testErrorResponse
	if err := json.NewDecoder(conflict.Body).Decode(&response); err != nil ||
		response.Error.Code != "merge_not_ready" {
		t.Fatalf("unexpected conflict response %+v err=%v", response, err)
	}
}
