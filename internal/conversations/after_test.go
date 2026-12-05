package conversations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// mergesStub is each work order's merge.
type mergesStub map[string]workspace.Workspace

func (stub mergesStub) GetByFeatureID(_ context.Context, id string) (workspace.Workspace, error) {
	merged, ok := stub[id]
	if !ok {
		return workspace.Workspace{}, workspace.ErrNotFound
	}
	return merged, nil
}

func merge(commit string, at time.Time) workspace.Workspace {
	return workspace.Workspace{MergeCommitID: commit, MergedAt: &at}
}

var (
	oldCommit   = strings.Repeat("a", 40)
	loginCommit = strings.Repeat("b", 40)
	laterCommit = strings.Repeat("c", 40)
)

// pageAfterLogin is a workspace (grp_shop) whose UI's own chat has taken
// the start of its login page after the API's “Login API”, which is being
// built; the API's older work merged an hour before.
func pageAfterLogin(t *testing.T, when string) (*Service, workspaceProjects, projectFeatures, mergesStub) {
	t.Helper()
	service, _ := newTestService(t)
	projects := workspaceProjects{projects: map[string]*project.Project{
		"prj_api": {ID: "prj_api", Name: "API", GroupID: "grp_shop", AssistantMode: project.AssistantModeBuilds},
		"prj_ui":  {ID: "prj_ui", Name: "UI", GroupID: "grp_shop", AssistantMode: project.AssistantModeBuilds},
	}}
	mine := func(id, title string, state feature.State) feature.Feature {
		return feature.Feature{ID: id, Title: title, State: state, CreatedBy: feature.CreatedByAssistant}
	}
	features := projectFeatures{
		"prj_api": {mine("fea_old", "Orders API", feature.StateCompleted), mine("fea_login", "Login API", feature.StateImplementing)},
		"prj_ui":  {mine("fea_page", "Login page", feature.StateDraft)},
	}
	merges := mergesStub{"fea_old": merge(oldCommit, service.now().Add(-time.Hour))}
	service.config.Projects, service.config.Features, service.config.Merges = projects, features, merges
	stored, err := service.read("prj_ui")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "act_page", Status: ActionProposed,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder, Reason: "Uses the login",
			WorkOrderID: "fea_page", After: "Login API", AfterProject: "prj_api", AfterWhen: when, Take: true}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	return service, projects, features, merges
}

func pageAction(t *testing.T, service *Service) Action {
	t.Helper()
	stored, err := service.read("prj_ui")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range stored.Actions {
		if action.ID == "act_page" {
			return action
		}
	}
	t.Fatal("the page's start is gone")
	return Action{}
}

func lines(t *testing.T, service *Service, scope, text string) int {
	t.Helper()
	conversation, err := service.Get(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, message := range conversation.Messages {
		if strings.Contains(message.Text, text) {
			count++
		}
	}
	return count
}

// Work in one project of a workspace waits for work in another to merge:
// queued, said once in the chat that took it, shown on the work order, and
// started through the usual apply once it merged.
func TestWorkWaitsForAnotherProjectsWorkToMerge(t *testing.T) {
	service, _, features, _ := pageAfterLogin(t, "")
	ctx := t.Context()
	for range 2 {
		if apply, err := service.autopilotActions(ctx, "prj_ui"); err != nil || len(apply) != 0 {
			t.Fatalf("the page started before the login merged: %+v err=%v", apply, err)
		}
	}
	waiting := pageAction(t, service)
	if !waiting.Queued || waiting.Waits == nil || waiting.Waits.Project != "API" || waiting.Waits.Deployed {
		t.Fatalf("the page's start = %+v", waiting)
	}
	if count := lines(t, service, "prj_ui", "it starts once “Login API” in API has merged"); count != 1 {
		t.Fatalf("the wait was told %d times", count)
	}
	queued, err := service.QueuedStarts(ctx, "prj_ui")
	if err != nil || queued["fea_page"] != (Wait{Title: "Login API", ProjectID: "prj_api", Project: "API"}) {
		t.Fatalf("queued = %+v err=%v", queued, err)
	}
	if text := actOutcome(waiting); !strings.Contains(text, "starts once “Login API” in API has merged") {
		t.Fatalf("her tool's answer = %q", text)
	}
	features["prj_api"][1].State = feature.StateCompleted
	apply, err := service.autopilotActions(ctx, "prj_ui")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_page" {
		t.Fatalf("after the login merged, applied %+v err=%v", apply, err)
	}
	if lines(t, service, "prj_ui", "“Login API” in API has merged: autopilot starts") != 1 {
		t.Fatalf("the chat did not hear the wait end")
	}
}

// Waiting for work to be deployed holds past its merge, until the project's
// host reports a deployment up with it: at its merge commit, or brought up
// after it at a later version, never a roll back to an older merge or one
// that failed. The wait and the report hold across a restart.
func TestWorkWaitsUntilAMergeIsDeployed(t *testing.T) {
	service, _, features, merges := pageAfterLogin(t, featureartifact.AfterDeployed)
	ctx := t.Context()
	now := service.now()
	service.now = func() time.Time { return now }
	features["prj_api"][1].State = feature.StateCompleted
	merges["fea_login"] = merge(loginCommit, now.Add(-time.Minute))
	held := func(why string) {
		t.Helper()
		if apply, err := service.autopilotActions(ctx, "prj_ui"); err != nil || len(apply) != 0 {
			t.Fatalf("%s: applied %+v err=%v", why, apply, err)
		}
	}
	held("never deployed")
	if waiting := pageAction(t, service); !waiting.Queued || !waiting.Waits.Deployed {
		t.Fatalf("the page's start = %+v", waiting)
	}
	if lines(t, service, "prj_ui", "it starts once “Login API” in API is deployed") != 1 {
		t.Fatalf("the chat was not told it waits for the deploy")
	}
	for _, report := range []struct {
		why    string
		commit string
		live   bool
	}{
		{"rolled back to an older merge", oldCommit, true},
		{"its deploy failed", loginCommit, false},
		{"stopped", "", false},
	} {
		if err := service.RecordDeployment("prj_api", report.commit, report.live); err != nil {
			t.Fatal(err)
		}
		held(report.why)
	}
	// A restart reads both the wait and the last report again.
	restarted, err := NewService(service.config)
	if err != nil {
		t.Fatal(err)
	}
	restarted.now = service.now
	if err := restarted.RecordDeployment("prj_api", laterCommit, true); err != nil {
		t.Fatal(err)
	}
	if deployed, ok := restarted.deploymentOf("prj_api"); !ok || deployed.CommitID != laterCommit {
		t.Fatalf("the report = %+v", deployed)
	}
	apply, err := restarted.autopilotActions(ctx, "prj_ui")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_page" {
		t.Fatalf("a later version is up: applied %+v err=%v", apply, err)
	}
	if lines(t, restarted, "prj_ui", "“Login API” in API is deployed: autopilot starts") != 1 {
		t.Fatalf("the chat did not hear the wait end")
	}
}

// Work in its own project can wait to be deployed too; planning early, it
// implements only once that merge is live.
func TestEarlyPlanningWaitsForTheDeploy(t *testing.T) {
	service, _ := newTestService(t)
	features := &featuresStub{features: []feature.Feature{
		{ID: "fea_login", Title: "Login API", State: feature.StateCompleted},
		{ID: "fea_page", Title: "Login page", State: feature.StatePlanning},
	}}
	merges := mergesStub{"fea_login": merge(loginCommit, service.now().Add(-time.Minute))}
	service.config.Features, service.config.Merges = features, merges
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "act_page", Status: ActionApplied, PlansEarly: true,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder, Reason: "Uses it",
			WorkOrderID: "fea_page", After: "Login API", AfterWhen: featureartifact.AfterDeployed}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	reason, held := service.ImplementationHold(t.Context(), "prj_test", "fea_page")
	if !held || reason != execution.ImplementationWaitReason("“Login API” is deployed") {
		t.Fatalf("hold = %q %v", reason, held)
	}
	if err := service.RecordDeployment("prj_test", loginCommit, true); err != nil {
		t.Fatal(err)
	}
	if reason, held := service.ImplementationHold(t.Context(), "prj_test", "fea_page"); held {
		t.Fatalf("still held once deployed: %q", reason)
	}
}

// Moving the other project out of the workspace keeps the wait: the chat is
// told once, and the work still starts once that work merged.
func TestMovingTheOtherProjectOutKeepsTheWait(t *testing.T) {
	service, projects, features, _ := pageAfterLogin(t, "")
	ctx := t.Context()
	projects.projects["prj_api"].GroupID = ""
	for range 2 {
		if apply, _ := service.autopilotActions(ctx, "prj_ui"); len(apply) != 0 {
			t.Fatalf("the page started: %+v", apply)
		}
	}
	if count := lines(t, service, "prj_ui", "API is no longer in this project's workspace"); count != 1 {
		t.Fatalf("the move was told %d times", count)
	}
	if waiting := pageAction(t, service); !waiting.Queued || !waiting.Waits.Apart || waiting.LeftForUser {
		t.Fatalf("the page's start = %+v", waiting)
	}
	features["prj_api"][1].State = feature.StateCompleted
	if apply, _ := service.autopilotActions(ctx, "prj_ui"); len(apply) != 1 {
		t.Fatalf("the page did not start once the login merged: %+v", apply)
	}
}

// Deleting the other project, or the work it follows there, leaves the
// waiting work for the user, with why, rather than holding it silently.
func TestDeletingWhatWorkWaitsForLeavesItForTheUser(t *testing.T) {
	for _, test := range []struct {
		name, why string
		remove    func(workspaceProjects, projectFeatures)
	}{
		{"project", "The project it waits for (prj_api) was deleted.",
			func(projects workspaceProjects, _ projectFeatures) { delete(projects.projects, "prj_api") }},
		{"work order", "API has no work “Login API” any more.",
			func(_ workspaceProjects, features projectFeatures) { features["prj_api"] = features["prj_api"][:1] }},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, projects, features, _ := pageAfterLogin(t, "")
			ctx := t.Context()
			if apply, _ := service.autopilotActions(ctx, "prj_ui"); len(apply) != 0 {
				t.Fatalf("the page started: %+v", apply)
			}
			test.remove(projects, features)
			if apply, _ := service.autopilotActions(ctx, "prj_ui"); len(apply) != 0 {
				t.Fatalf("the page started: %+v", apply)
			}
			left := pageAction(t, service)
			if left.Queued || !left.LeftForUser || left.LeftReason != test.why || left.Status != ActionProposed {
				t.Fatalf("the page's start = %+v", left)
			}
			if lines(t, service, "prj_ui", "Mayka left the start work order for fea_page for you") != 1 {
				t.Fatalf("the chat was not told")
			}
		})
	}
}

// Work waits only for work in its own workspace: another project's work is
// refused from a project outside a workspace or for a project outside its
// own, with a plain reason; its own project's is plain after.
func TestWorkWaitsOnlyForWorkInItsWorkspace(t *testing.T) {
	service, projects, _, _ := pageAfterLogin(t, "")
	projects.projects["prj_out"] = &project.Project{ID: "prj_out", Name: "Elsewhere"}
	ctx := t.Context()
	start := func(projectID, afterProject string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder, Reason: "Uses it",
			WorkOrderID: "fea_page", After: "Login API", AfterProject: afterProject, ProjectID: projectID,
			AfterWhen: featureartifact.AfterMerged}
	}
	for _, test := range []struct {
		name, scope string
		action      featureartifact.AssistantAction
		refused     string
	}{
		{"from a member's chat", "prj_ui", start("", "prj_api"), ""},
		{"from the workspace's chat", "grp_shop", start("prj_ui", "prj_api"), ""},
		{"outside the workspace", "prj_ui", start("", "prj_out"), "“Elsewhere” (prj_out) is not in this workspace"},
		{"from the workspace's chat to outside", "grp_shop", start("prj_ui", "prj_out"), "is not in this workspace"},
		{"from a project in no workspace", "prj_out", start("", "prj_api"), "only a project in a workspace"},
		{"a project that does not exist", "prj_ui", start("", "prj_gone"), "there is no project prj_gone"},
	} {
		t.Run(test.name, func(t *testing.T) {
			action := test.action
			reason := service.checkProject(ctx, test.scope, &action)
			if (test.refused == "") != (reason == "") || !strings.Contains(reason, test.refused) {
				t.Fatalf("reason = %q, want %q", reason, test.refused)
			}
			if action.AfterWhen != "" {
				t.Fatalf("after_when merged is kept as %q", action.AfterWhen)
			}
		})
	}
	own := start("", "prj_ui")
	if reason := service.checkProject(ctx, "prj_ui", &own); reason != "" || own.AfterProject != "" {
		t.Fatalf("its own project: %q %+v", reason, own)
	}
}

// Her state shows what each queued action waits for, and that its link
// stays when the other project left the workspace.
func TestHerStateShowsWaitingLinks(t *testing.T) {
	queued := Action{Status: ActionProposed, Queued: true, Waits: &Wait{Title: "Login API", Project: "API", Deployed: true, Apart: true},
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder, Title: "Login page"}}
	text := recentActionsBy([]Action{queued}, func(Action) *time.Time { return nil })
	if !strings.Contains(text, "queued until “Login API” in API is deployed (API has left the workspace; it still waits)") {
		t.Fatalf("her state = %q", text)
	}
}
