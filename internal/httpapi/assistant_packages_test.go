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
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
)

// answeredEnvironments records the answers a package request got, as the
// store would keep them.
type answeredEnvironments struct {
	attentionEnvironmentService
	approved []string
	rejected map[string]string
}

func (service *answeredEnvironments) Approve(_ context.Context, id string) (projectenvironment.Request, bool, error) {
	service.approved = append(service.approved, id)
	return projectenvironment.Request{ID: id, Status: projectenvironment.StatusApproved}, true, nil
}

func (service *answeredEnvironments) Reject(_ context.Context, id, reason string) (projectenvironment.Request, bool, error) {
	if service.rejected == nil {
		service.rejected = map[string]string{}
	}
	service.rejected[id] = reason
	return projectenvironment.Request{
		ID: id, RunID: "run_1", SessionID: "run_1:lead", Status: projectenvironment.StatusRejected, Error: reason,
	}, true, nil
}

// packagesAPI is a project whose work order fea_pdf waits on a package
// request, with Mayka's answer to it as the action act_1.
func packagesAPI(kind featureartifact.AssistantActionType, work feature.Feature, status projectenvironment.Status) (
	http.Handler, *conversationStub, *answeredEnvironments, *resumingController, *planningStarterStub,
) {
	packages := []string{"libcairo2", "libpango-1.0-0"}
	return packagesAPIWith(kind, work, status, execution.Run{
		ID: "run_1", StartedAt: time.Now(), Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker,
		Reason: execution.EnvironmentWaitReason(packages),
	})
}

// packagesAPIWith is packagesAPI with the work order's run as given.
func packagesAPIWith(kind featureartifact.AssistantActionType, work feature.Feature, status projectenvironment.Status, run execution.Run) (
	http.Handler, *conversationStub, *answeredEnvironments, *resumingController, *planningStarterStub,
) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: kind, Reason: "The PDF export needs it", WorkOrderID: "fea_pdf", Take: true,
		},
	}}
	work.ID, work.ProjectID, work.Title = "fea_pdf", "prj_test", "Export to PDF"
	packages := []string{"libcairo2", "libpango-1.0-0"}
	environments := &answeredEnvironments{attentionEnvironmentService: attentionEnvironmentService{
		requests: []projectenvironment.Request{
			{ID: "env_other", ProjectID: "prj_test", FeatureID: "fea_other", RunID: "run_9", SystemPackages: []string{"git-lfs"},
				Status: projectenvironment.StatusRequested},
			{ID: "env_new", ProjectID: "prj_test", FeatureID: "fea_pdf", RunID: "run_1", SystemPackages: packages,
				Reason: "WeasyPrint links against them.", Status: status},
			{ID: "env_old", ProjectID: "prj_test", FeatureID: "fea_pdf", RunID: "run_0", SystemPackages: []string{"jq"},
				Status: projectenvironment.StatusReady},
		},
	}}
	executions := &recordingExecutionService{runs: []execution.Run{run}}
	controller := &resumingController{}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_1"}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}, listResult: []project.Project{{ID: "prj_test"}}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(
		projects, &recordingFeatureService{getResult: work}, nil, executions, controller, nil, nil, workflow, &resettingDeletionStub{}, nil, nil, nil,
		stub, environments,
	)
	return handler, stub, environments, controller, workflow
}

// Work the user handed Mayka to finish: she approves the packages its lead
// asked for through the user's own approval, at once and without a card.
func TestMaykaApprovesPackagesForWorkThatIsHers(t *testing.T) {
	handed := feature.Feature{CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyAutoAfterGates}
	handler, stub, environments, _, _ := packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusRequested)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if len(environments.approved) != 1 || environments.approved[0] != "env_new" || len(environments.rejected) != 0 {
		t.Fatalf("approved %v, rejected %v", environments.approved, environments.rejected)
	}
	// What the chat notes: which packages, for which work.
	if stub.resolvedStatus != conversations.ActionApplied ||
		!strings.Contains(stub.resolvedResult, "Approved the system packages libcairo2, libpango-1.0-0 for “Export to PDF”") {
		t.Fatalf("resolved %s %q", stub.resolvedStatus, stub.resolvedResult)
	}

	// One whose install failed is approved again the same way; one being
	// installed is not approved twice.
	handler, _, environments, _, _ = packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusFailed)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || len(environments.approved) != 1 {
		t.Fatalf("approving again after a failure: %v (approved %v)", err, environments.approved)
	}
	handler, stub, environments, _, _ = packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusProvisioning)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || len(environments.approved) != 0 ||
		!strings.Contains(stub.resolvedResult, "already being installed") {
		t.Fatalf("approving while installing: %v (approved %v, %q)", err, environments.approved, stub.resolvedResult)
	}
	// Nothing waits for an answer: she hears so.
	handler, _, environments, _, _ = packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusReady)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err == nil ||
		!strings.Contains(err.Error(), "no package request waiting") || len(environments.approved) != 0 {
		t.Fatalf("approving an answered request: %v", err)
	}
}

// Work that is not hers to finish: the approval stays a card, and the
// user's own approval of that card installs the packages.
func TestPackagesForWorkThatIsNotHersWaitForTheUser(t *testing.T) {
	for name, work := range map[string]feature.Feature{
		"the user's own work order":             {CreatedBy: feature.CreatedByUser},
		"her work order the user follows along": {CreatedBy: feature.CreatedByAssistant},
	} {
		handler, stub, environments, _, _ := packagesAPI(featureartifact.AssistantApprovePackages, work, projectenvironment.StatusRequested)
		err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1")
		if err == nil || !strings.Contains(err.Error(), "waits for the user's approval") || len(environments.approved) != 0 ||
			stub.resolvedStatus != "" {
			t.Fatalf("%s: %v (approved %v)", name, err, environments.approved)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
		if recorder.Code != http.StatusOK || len(environments.approved) != 1 {
			t.Fatalf("%s: the user's approval: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
	// Asked for by the user in the chat, it is hers to take.
	handler, stub, environments, _, _ := packagesAPI(featureartifact.AssistantApprovePackages,
		feature.Feature{CreatedBy: feature.CreatedByAssistant}, projectenvironment.StatusRequested)
	stub.action.Asked = true
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || len(environments.approved) != 1 {
		t.Fatalf("asked for: %v (approved %v)", err, environments.approved)
	}
}

// Declining runs the user's own rejection: the request is declined with
// her reason, and the lead goes on without, told who declined and why.
func TestMaykaDeclinesPackagesAndTheLeadGoesOn(t *testing.T) {
	handler, stub, environments, controller, _ := packagesAPI(featureartifact.AssistantDeclinePackages,
		feature.Feature{CreatedBy: feature.CreatedByAssistant}, projectenvironment.StatusRequested)
	stub.action.Reason = "The export can use the pure-Python renderer."
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if environments.rejected["env_new"] != stub.action.Reason || len(environments.approved) != 0 {
		t.Fatalf("rejected %v, approved %v", environments.rejected, environments.approved)
	}
	if controller.request.ID != "env_new" || !strings.Contains(controller.message, "Mayka, the assistant who runs this work") ||
		!strings.Contains(controller.message, "declined the requested system packages") ||
		!strings.Contains(controller.message, "Her reason: The export can use the pure-Python renderer.") {
		t.Fatalf("the lead was told %q", controller.message)
	}
	if !strings.Contains(stub.resolvedResult, "Declined the system packages libcairo2, libpango-1.0-0 for “Export to PDF”") {
		t.Fatalf("result %q", stub.resolvedResult)
	}
}

// Continuing past a request nobody answered declines it, so it does not
// stay open where neither Mayka nor the user sees it.
func TestContinuingPastAPackageRequestSettlesIt(t *testing.T) {
	handler, stub, environments, controller, workflow := packagesAPI(featureartifact.AssistantContinueWorkOrder,
		feature.Feature{CreatedBy: feature.CreatedByAssistant}, projectenvironment.StatusRequested)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if workflow.receivedRunID != "run_1" || stub.resolvedStatus != conversations.ActionApplied {
		t.Fatalf("not continued: run %q, %s", workflow.receivedRunID, stub.resolvedStatus)
	}
	if reason := environments.rejected["env_new"]; !strings.Contains(reason, "went on without") || len(environments.rejected) != 1 {
		t.Fatalf("rejected %v", environments.rejected)
	}
	// The continue itself got the lead going: it is not resumed twice.
	if controller.request.ID != "" {
		t.Fatalf("the lead was resumed again for %q", controller.request.ID)
	}
}

// A failed install is hers to try once more; after that the next try
// waits for the user, whose own approval still runs.
func TestMaykaRetriesAFailedInstallOnlyOnce(t *testing.T) {
	handed := feature.Feature{CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyAutoAfterGates}
	handler, stub, environments, _, _ := packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusFailed)
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil || len(environments.approved) != 1 {
		t.Fatalf("her one more try: %v (approved %v)", err, environments.approved)
	}
	// It failed again (the stub's request stays failed).
	stub.resolvedStatus = ""
	err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1")
	if err == nil || !strings.Contains(err.Error(), "failed again after one more try, so the next try is yours to approve") ||
		len(environments.approved) != 1 || stub.resolvedStatus != "" {
		t.Fatalf("her second try: %v (approved %v, resolved %q)", err, environments.approved, stub.resolvedStatus)
	}
	if stub.packageRetries["prj_test/env_new"] != 1 {
		t.Fatalf("counted %v", stub.packageRetries)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/prj_test/actions/act_1/approve", strings.NewReader(`{}`)))
	if recorder.Code != http.StatusOK || len(environments.approved) != 2 {
		t.Fatalf("the user's approval: %d %s", recorder.Code, recorder.Body.String())
	}
	// A first approval is not a retry and is not counted.
	handler, stub, _, _, _ = packagesAPI(featureartifact.AssistantApprovePackages, handed, projectenvironment.StatusRequested)
	for range 2 {
		if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(stub.packageRetries) != 0 {
		t.Fatalf("first approvals counted: %v", stub.packageRetries)
	}
}

// Only the request the work order's run waits on is hers to answer: not
// one left behind by a run that waits on something else. (For a run that
// works again the card settles as no longer needed before it gets here.)
func TestOnlyTheRequestTheRunWaitsOnIsAnswered(t *testing.T) {
	handed := feature.Feature{CreatedBy: feature.CreatedByAssistant, MergePolicy: project.MergePolicyAutoAfterGates}
	for name, run := range map[string]execution.Run{
		"the run waits on another blocker": {ID: "run_1", StartedAt: time.Now(), Status: execution.RunStatusWaitingForUser,
			WaitKind: execution.RunWaitKindBlocker, Reason: "The tests fail."},
		"a newer run waits on packages it has not asked for here": {ID: "run_2", StartedAt: time.Now(),
			Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker,
			Reason: execution.EnvironmentWaitReason([]string{"jq"})},
	} {
		for _, kind := range []featureartifact.AssistantActionType{
			featureartifact.AssistantApprovePackages, featureartifact.AssistantDeclinePackages,
		} {
			for _, status := range []projectenvironment.Status{projectenvironment.StatusRequested, projectenvironment.StatusFailed} {
				handler, _, environments, _, _ := packagesAPIWith(kind, handed, status, run)
				err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1")
				if err == nil || !strings.Contains(err.Error(), "no package request waiting") ||
					len(environments.approved) != 0 || len(environments.rejected) != 0 {
					t.Errorf("%s, %s a %s request: %v (approved %v, rejected %v)", name, kind, status, err,
						environments.approved, environments.rejected)
				}
			}
		}
	}
}

// The user's own Continue, back to Ready and Close past a request nobody
// answered close it too.
func TestTheUsersOwnRecoveriesSettleAPassedRequest(t *testing.T) {
	started := feature.Feature{CreatedBy: feature.CreatedByUser, State: feature.StateImplementing}
	for name, test := range map[string]struct{ path, body string }{
		"continue":      {"/api/v1/runs/run_1/recover", `{"action":"continue"}`},
		"back to Ready": {"/api/v1/projects/prj_test/features/fea_pdf/return-to-ready", ``},
		"close":         {"/api/v1/projects/prj_test/features/fea_pdf/close", ``},
	} {
		handler, _, environments, _, _ := packagesAPI(featureartifact.AssistantContinueWorkOrder, started, projectenvironment.StatusRequested)
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		request.Header.Set("Idempotency-Key", "key-1")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if reason := environments.rejected["env_new"]; !strings.Contains(reason, "went on without") || len(environments.rejected) != 1 {
			t.Errorf("%s (%d %s): rejected %v", name, recorder.Code, recorder.Body.String(), environments.rejected)
		}
	}
	// A recheck leaves the run waiting, and the request with it.
	handler, _, environments, _, _ := packagesAPI(featureartifact.AssistantContinueWorkOrder, started, projectenvironment.StatusRequested)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/runs/run_1/recover", strings.NewReader(`{"action":"recheck"}`))
	request.Header.Set("Idempotency-Key", "key-1")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if len(environments.rejected) != 0 {
		t.Fatalf("a recheck rejected %v", environments.rejected)
	}
}
