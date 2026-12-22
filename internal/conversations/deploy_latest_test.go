package conversations

import (
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
)

// onServer is a test service whose host reported running on a server.
func onServer(t *testing.T) *Service {
	t.Helper()
	service, _ := newTestService(t)
	if err := service.SetServerFacts(ServerFacts{Place: PlaceServer, Text: "A server."}); err != nil {
		t.Fatal(err)
	}
	return service
}

func deployJobs(t *testing.T, service *Service) []serveractions.Job {
	t.Helper()
	jobs, err := service.serverActions.List()
	if err != nil {
		t.Fatal(err)
	}
	var deploys []serveractions.Job
	for _, job := range jobs {
		if job.Type == string(featureartifact.AssistantDeployApp) {
			deploys = append(deploys, job)
		}
	}
	return deploys
}

// Mayka is told to deploy new work on a server, unless the user turned it
// off; on their computer the real app follows the default branch anyway.
func TestMaykaDeploysNewWorkOnAServer(t *testing.T) {
	service := onServer(t)
	ctx := t.Context()
	if text := service.deployInstructions(ctx, "prj_test", MainChat); !strings.Contains(text, "deploy_app with asked true") {
		t.Fatalf("on a server = %q", text)
	}
	if text := service.deployInstructions(ctx, TopLevel, MainChat); strings.Contains(text, "deploy_app") ||
		!strings.Contains(text, "deployed from its own chat") {
		t.Fatalf("in All projects = %q", text)
	}
	settings, err := service.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.ManualDeploys = true
	if _, err := service.SaveSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if text := service.deployInstructions(ctx, "prj_test", MainChat); text != "" {
		t.Fatalf("turned off = %q", text)
	}
	computer, _ := newTestService(t)
	if err := computer.SetServerFacts(ServerFacts{Place: PlaceComputer, Text: "A computer."}); err != nil {
		t.Fatal(err)
	}
	if text := computer.deployInstructions(ctx, "prj_test", MainChat); text != "" {
		t.Fatalf("on a computer = %q", text)
	}
}

// Work being planned, built, reviewed or merged holds the deploy; work only
// waiting in Ready, or done, does not.
func TestWorkUnderWay(t *testing.T) {
	for name, test := range map[string]struct {
		item work
		want bool
	}{
		"implementing":      {work{State: feature.StateImplementing}, true},
		"ready to merge":    {work{State: feature.StateReadyToMerge}, true},
		"ready, not run":    {work{State: feature.StateReady}, false},
		"ready, running":    {work{State: feature.StateReady, RunID: "run_1", RunStatus: execution.RunStatusRunning}, true},
		"ready, stopped":    {work{State: feature.StateReady, RunID: "run_1", RunStatus: execution.RunStatusStopped}, false},
		"draft":             {work{State: feature.StateDraft}, false},
		"merged, cancelled": {work{State: feature.StateCompleted}, false},
	} {
		if got := underWay(map[string]work{"fea_x": test.item}); got != test.want {
			t.Errorf("%s: under way = %v", name, got)
		}
	}
}

// Once a deployed app's latest merge has waited a while with nothing else
// under way, and Mayka did not deploy it, Commitarium does, once, to the
// address the app has.
func TestCommitariumDeploysWhatMaykaLeft(t *testing.T) {
	service := onServer(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	service.config.Merges = mergesStub{"fea_log": merge(loginCommit, now)}
	merged := map[string]work{"fea_log": {Title: "Log", State: feature.StateCompleted}}
	if err := service.updateShared("prj_test", func(shared *sharedState) bool {
		return noteMerged(shared, []Event{{WorkOrderID: "fea_log"}}, merged, now)
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordDeployment("prj_test", oldCommit, true); err != nil {
		t.Fatal(err)
	}

	service.deployIfSettled(ctx, "prj_test", merged)
	if jobs := deployJobs(t, service); len(jobs) != 0 {
		t.Fatalf("deployed at once: %+v", jobs)
	}
	// Its host restarts meanwhile: the merge still waits.
	now = now.Add(deployQuiet)
	if err := service.RecordDeployment("prj_test", oldCommit, false); err != nil {
		t.Fatal(err)
	}
	service.deployIfSettled(ctx, "prj_test", merged)
	if jobs := deployJobs(t, service); len(jobs) != 0 {
		t.Fatalf("deployed while down: %+v", jobs)
	}
	if err := service.RecordDeployment("prj_test", oldCommit, true); err != nil {
		t.Fatal(err)
	}
	busy := map[string]work{"fea_log": merged["fea_log"], "fea_next": {Title: "Next", State: feature.StateImplementing}}
	service.deployIfSettled(ctx, "prj_test", busy)
	if jobs := deployJobs(t, service); len(jobs) != 0 {
		t.Fatalf("deployed mid-feature: %+v", jobs)
	}
	service.deployIfSettled(ctx, "prj_test", merged)
	jobs := deployJobs(t, service)
	if len(jobs) != 1 || jobs[0].ProjectID != "prj_test" || jobs[0].KeepAddress || jobs[0].Domain != "" || jobs[0].Scope != "" {
		t.Fatalf("deploys = %+v", jobs)
	}
	service.deployIfSettled(ctx, "prj_test", merged)
	if jobs := deployJobs(t, service); len(jobs) != 1 {
		t.Fatalf("deployed again: %+v", jobs)
	}
	if shared, err := service.sharedOf("prj_test"); err != nil || shared.Merged != "" {
		t.Fatalf("still waits to deploy %q err=%v", shared.Merged, err)
	}

	// It failed for good: the chat hears, and the app keeps its version.
	job := jobs[0]
	job.Attempts = maxCardlessAttempts - 1
	job.Result = &serveractions.Result{Outcome: "The build failed.", Failed: true, FromHost: true}
	if err := service.recordServerAction(ctx, job); err != nil {
		t.Fatal(err)
	}
	if lines(t, service, "prj_test", "Deploying the latest merged work failed, so the app keeps running its earlier version: The build failed.") != 1 {
		t.Fatal("the chat did not hear the deploy failed")
	}
}

// A merge Mayka deployed herself, and an app never deployed, are left
// alone.
func TestNothingToDeploy(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	merged := map[string]work{"fea_log": {Title: "Log", State: feature.StateCompleted}}
	for name, deployment := range map[string]*Deployment{
		"deployed with it": {CommitID: loginCommit, Live: true},
		"never deployed":   nil,
	} {
		service := onServer(t)
		service.now = func() time.Time { return now }
		service.config.Merges = mergesStub{"fea_log": merge(loginCommit, now)}
		if err := service.updateShared("prj_test", func(shared *sharedState) bool {
			return noteMerged(shared, []Event{{WorkOrderID: "fea_log"}}, merged, now.Add(-deployQuiet))
		}); err != nil {
			t.Fatal(err)
		}
		if deployment != nil {
			if err := service.RecordDeployment("prj_test", deployment.CommitID, deployment.Live); err != nil {
				t.Fatal(err)
			}
		}
		service.deployIfSettled(ctx, "prj_test", merged)
		if jobs := deployJobs(t, service); len(jobs) != 0 {
			t.Errorf("%s: deployed %+v", name, jobs)
		}
		if shared, err := service.sharedOf("prj_test"); err != nil || shared.Merged != "" {
			t.Errorf("%s: still waits to deploy %q err=%v", name, shared.Merged, err)
		}
	}
}
