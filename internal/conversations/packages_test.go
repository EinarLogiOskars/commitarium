package conversations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
)

type packagesStub struct{ requests []projectenvironment.Request }

func (stub *packagesStub) ListByProject(context.Context, string) ([]projectenvironment.Request, error) {
	return stub.requests, nil
}

// waitingForPackages is a work order whose lead asked for packages, and
// the request as it stands.
func waitingForPackages(status projectenvironment.Status, failure string) (*featuresStub, runsStub, *packagesStub) {
	packages := []string{"libcairo2", "libpango-1.0-0"}
	features := &featuresStub{features: []feature.Feature{{
		ID: "fea_pdf", ProjectID: "prj_test", Title: "Export to PDF", State: feature.StateImplementing,
		CreatedBy: feature.CreatedByAssistant,
	}}}
	runs := runsStub{runs: map[string][]execution.Run{"fea_pdf": {{
		ID: "run_1", Status: execution.RunStatusWaitingForUser, WaitKind: execution.RunWaitKindBlocker,
		Reason: execution.EnvironmentWaitReason(packages),
	}}}}
	requests := &packagesStub{requests: []projectenvironment.Request{
		{ID: "env_1", ProjectID: "prj_test", FeatureID: "fea_pdf", RunID: "run_1", SystemPackages: packages,
			Reason: "WeasyPrint links against Cairo and Pango.", Status: status, Error: failure},
		{ID: "env_0", ProjectID: "prj_test", FeatureID: "fea_pdf", RunID: "run_0", SystemPackages: []string{"jq"},
			Reason: "An earlier run.", Status: projectenvironment.StatusReady},
	}}
	return features, runs, requests
}

// A run that waits on a package request is shown to her as that: the
// packages, the lead's reason, how it stands, and that the answer is hers
// where the work is. It is not described as a failure to recover.
func TestAPackageRequestIsShownAsWhatItIs(t *testing.T) {
	for name, tc := range map[string]struct {
		status  projectenvironment.Status
		failure string
		want    []string
		not     []string
	}{
		"asked for": {projectenvironment.StatusRequested, "",
			[]string{"approve_packages (work_order_id, take true)", "decline_packages", "Where the work is not yours to finish, ask the user."},
			[]string{"being installed", "failed"}},
		"being installed": {projectenvironment.StatusProvisioning, "",
			[]string{"approved and being installed", "Nothing to do."}, []string{"approve_packages"}},
		"failed": {projectenvironment.StatusFailed, "E: Unable to locate package libpango-1.0-0",
			[]string{"Installing them failed: E: Unable to locate package libpango-1.0-0", "decline_packages has the lead go on without them"},
			[]string{"Nothing to do."}},
	} {
		features, runs, requests := waitingForPackages(tc.status, tc.failure)
		describer := StateDescriber{
			Projects: projectsStub{}, Agents: agentsStub{}, Blockers: blockersStub{}, Features: features, Runs: runs, Packages: requests,
		}
		state, err := describer.Describe(t.Context(), "prj_test")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range append(tc.want,
			"Package request: its lead asks for the system packages libcairo2, libpango-1.0-0 (Debian)",
			"The lead's reason: WeasyPrint links against Cairo and Pango.") {
			if !strings.Contains(state, want) {
				t.Errorf("%s: state lacks %q:\n%s", name, want, state)
			}
		}
		for _, not := range append(tc.not, "Blocker: kind", "Recoveries tried") {
			if strings.Contains(state, not) {
				t.Errorf("%s: state has %q:\n%s", name, not, state)
			}
		}
	}
	// Without the requests to read, it is described as any blocker was.
	features, runs, _ := waitingForPackages(projectenvironment.StatusRequested, "")
	state, err := StateDescriber{Projects: projectsStub{}, Agents: agentsStub{}, Blockers: blockersStub{}, Features: features, Runs: runs}.
		Describe(t.Context(), "prj_test")
	if err != nil || !strings.Contains(state, "Blocker: kind") || strings.Contains(state, "Package request") {
		t.Fatalf("state = %v\n%s", err, state)
	}
}

// She hears when installing the packages failed, whoever approved them, and
// is not woken while they are being installed or when they are asked for
// again after a failure.
func TestAFailedInstallWakesHer(t *testing.T) {
	look := func(status projectenvironment.Status, failure string) work {
		features, runs, requests := waitingForPackages(status, failure)
		seen, err := Watcher{Features: features, Runs: runs, Packages: requests}.snapshot(t.Context(), "prj_test")
		if err != nil {
			t.Fatal(err)
		}
		return seen.Work["fea_pdf"]
	}
	asked := look(projectenvironment.StatusRequested, "")
	installing := look(projectenvironment.StatusApproved, "")
	failed := look(projectenvironment.StatusFailed, "E: Unable to locate package libpango-1.0-0")

	// The request itself is heard as the run's wait, as before.
	if event, ok := asked.event(); !ok || !event.Wake || !strings.Contains(event.Text, "is blocked: The lead requested") ||
		strings.Contains(asked.signature(), "packages") {
		t.Fatalf("asked for: %+v (%s)", event, asked.signature())
	}
	if _, ok := installing.event(); ok || installing.signature() == asked.signature() {
		t.Fatalf("being installed is told, or looks like being asked for: %s", installing.signature())
	}
	event, ok := failed.event()
	if !ok || !event.Wake || !strings.Contains(event.Text,
		`"Export to PDF": installing the packages its lead asked for failed: E: Unable to locate package libpango-1.0-0`) {
		t.Fatalf("failed: %+v", event)
	}
	events := changes(map[string]string{"fea_pdf": installing.signature()}, map[string]work{"fea_pdf": failed})
	if len(events) != 1 || events[0].WorkOrderID != "fea_pdf" {
		t.Fatalf("events = %+v", events)
	}
	if again := changes(map[string]string{"fea_pdf": failed.signature()}, map[string]work{"fea_pdf": failed}); len(again) != 0 {
		t.Fatalf("told twice: %+v", again)
	}
}

// Approving packages is hers within work the user handed her to finish, or
// when they asked; declining never installs anything, so it is hers as a
// continue is. Both answer the blocker, as a continue does.
func TestAnsweringPackagesIsHersWhereTheWorkIs(t *testing.T) {
	approve := Action{AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantApprovePackages, WorkOrderID: "fea_pdf", Take: true}}
	if reason := HardLimit(approve, Limits{Handed: true}); reason != "" {
		t.Fatalf("handed work: %q", reason)
	}
	if reason := HardLimit(approve, Limits{}); !strings.Contains(reason, "not Mayka's to finish") {
		t.Fatalf("work that is not hers: %q", reason)
	}
	if reason := HardLimit(approve, Limits{Theirs: "Export to PDF"}); !strings.Contains(reason, "is your work order") {
		t.Fatalf("the user's own work order: %q", reason)
	}
	approve.Asked = true
	if reason := HardLimit(approve, Limits{}); reason != "" {
		t.Fatalf("asked for: %q", reason)
	}
	decline := Action{AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantDeclinePackages, WorkOrderID: "fea_pdf", Take: true}}
	if reason := HardLimit(decline, Limits{}); reason != "" {
		t.Fatalf("declining: %q", reason)
	}

	goal := &Goal{Status: GoalActive, Items: []GoalItem{{ID: "pdf", WorkOrderID: "fea_pdf"}}}
	for _, action := range []Action{approve, decline} {
		if !goal.drivesItem(action.AssistantAction) {
			t.Fatalf("%s on a goal's item is not the goal's", action.Type)
		}
		// Once the run no longer waits, the answer is not needed.
		if result := StaleResult(action.AssistantAction, feature.StateImplementing, false, true); result == "" {
			t.Fatalf("%s on a run that moved on does not settle", action.Type)
		}
		if result := StaleResult(action.AssistantAction, feature.StateImplementing, true, true); result != "" {
			t.Fatalf("%s on a waiting run settles: %q", action.Type, result)
		}
	}
}

// Her tries at a failed install are counted with the project, across its
// chats and whatever else they write: one more, then none.
func TestAFailedInstallIsRetriedOnce(t *testing.T) {
	service, _ := newTestService(t)
	seedIn(t, service, "prj_test", "", waitingCard("act_1", "Start it", time.Now()))
	if !service.RetryPackages(t.Context(), "prj_test", "env_1") {
		t.Fatal("her one more try was refused")
	}
	// A chat's own write keeps the count.
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.UpdatedAt = time.Now()
	err = service.write(stored)
	done()
	if err != nil {
		t.Fatal(err)
	}
	if service.RetryPackages(t.Context(), "prj_test", "env_1") {
		t.Fatal("a second try was allowed")
	}
	if !service.RetryPackages(t.Context(), "prj_test", "env_2") {
		t.Fatal("another request's try was refused")
	}
}
