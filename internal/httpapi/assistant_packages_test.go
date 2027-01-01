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
	executions := &recordingExecutionService{runs: []execution.Run{{
		ID: "run_1", StartedAt: time.Now(), Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker,
		Reason: execution.EnvironmentWaitReason(packages),
	}}}
	controller := &resumingController{}
	workflow := &planningStarterStub{run: execution.Run{ID: "run_1"}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(
		projects, &recordingFeatureService{getResult: work}, nil, executions, controller, nil, nil, workflow, nil, nil, nil, nil,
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
