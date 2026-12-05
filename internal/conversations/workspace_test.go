package conversations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// workspaceProjects are projects, some of them in workspaces.
type workspaceProjects struct{ projects map[string]*project.Project }

func (stub workspaceProjects) GetByID(_ context.Context, id string) (project.Project, error) {
	stored, ok := stub.projects[id]
	if !ok {
		return project.Project{}, project.ErrNotFound
	}
	return *stored, nil
}

func (stub workspaceProjects) List(context.Context) ([]project.Project, error) {
	ids := make([]string, 0, len(stub.projects))
	for id := range stub.projects {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	listed := make([]project.Project, 0, len(ids))
	for _, id := range ids {
		listed = append(listed, *stub.projects[id])
	}
	return listed, nil
}

func (workspaceProjects) GetRepositoryOverview(context.Context, string) (project.RepositoryOverview, error) {
	return project.RepositoryOverview{}, nil
}

// projectFeatures are each project's work orders.
type projectFeatures map[string][]feature.Feature

func (stub projectFeatures) List(_ context.Context, projectID string) ([]feature.Feature, error) {
	return stub[projectID], nil
}

// shop is a workspace (grp_shop) of an API that Mayka builds everything in,
// a UI where she asks first, and a docs site, beside a project outside it.
func shop() workspaceProjects {
	return workspaceProjects{projects: map[string]*project.Project{
		"prj_api":  {ID: "prj_api", Name: "API", GroupID: "grp_shop", AssistantMode: project.AssistantModeBuilds},
		"prj_ui":   {ID: "prj_ui", Name: "UI", GroupID: "grp_shop", AssistantMode: project.AssistantModeAssists},
		"prj_docs": {ID: "prj_docs", Name: "Docs", GroupID: "grp_shop", AssistantMode: project.AssistantModeBuilds},
		"prj_out":  {ID: "prj_out", Name: "Elsewhere"},
	}}
}

func shopFeatures() projectFeatures {
	mine := func(id, title string, state feature.State) feature.Feature {
		return feature.Feature{ID: id, Title: title, State: state, CreatedBy: feature.CreatedByAssistant}
	}
	return projectFeatures{
		"prj_api":  {mine("fea_api", "Orders endpoint", feature.StateImplementing)},
		"prj_ui":   {mine("fea_ui", "Orders page", feature.StateImplementing)},
		"prj_docs": {mine("fea_docs", "API guide", feature.StateDraft)},
	}
}

// A workspace's chat sees each of its projects in full, by name and ID, and
// the projects outside it only by name.
func TestAWorkspaceChatSeesItsProjectsInFull(t *testing.T) {
	describer := StateDescriber{Projects: shop(), Agents: agentsStub{}, Features: shopFeatures()}
	state, err := describer.Describe(t.Context(), "grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## This workspace's projects", "## Project: API (prj_api)", "## Project: UI (prj_ui)",
		"How much you do here (your say): Build everything", `work order "Orders page" (fea_ui, yours)`,
		"Projects outside this workspace", "- Elsewhere (prj_out)",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("the state lacks %q:\n%s", want, state)
		}
	}
	if strings.Contains(state, "This project:") || strings.Contains(state, "- API (prj_api)") {
		t.Fatalf("a member is described as another project:\n%s", state)
	}
}

// Every action a workspace's chat takes on a project names one of its
// projects, and applies as that project's: under its say and its lock. One
// that names none, or a project outside the workspace, is not kept, and she
// hears why; a goal stays with each project.
func TestAWorkspaceChatActsOnItsProjectsAsTheirOwn(t *testing.T) {
	service, worker := newTestService(t)
	projects := shop()
	service.config.Projects, service.config.Features = projects, shopFeatures()
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	ctx := t.Context()
	if _, err := service.Send(ctx, "grp_shop", "Start the API's orders over and get the guide going.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(worker.puts[0].Instructions, "names it in project_id") {
		t.Fatalf("her brief does not say actions name their project")
	}
	backToReady := func(projectID, workOrderID string) featureartifact.AssistantAction {
		return featureartifact.AssistantAction{Type: featureartifact.AssistantRecoverWorkOrder, Reason: "Stuck",
			WorkOrderID: workOrderID, How: "back_to_ready", Take: true, ProjectID: projectID}
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "On it.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "No project", Title: "Log", Steps: "quick", Take: true},
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Outside", Title: "Log", Steps: "quick", Take: true,
				ProjectID: "prj_out"},
			{Type: featureartifact.AssistantStartAutopilot, Reason: "A goal", Priority: 0, ProjectID: "prj_api"},
			backToReady("prj_api", "fea_api"),
			backToReady("prj_ui", "fea_ui"),
			{Type: featureartifact.AssistantStartWorkOrder, Reason: "Go", WorkOrderID: "fea_docs", Take: true, ProjectID: "prj_docs"},
			{Type: featureartifact.AssistantResearch, Reason: "A fact", Title: "VAT", Description: "The VAT rate?",
				ProjectID: "prj_api"},
		}},
	})
	if _, err := service.Get(ctx, "grp_shop"); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Actions) != 4 {
		t.Fatalf("kept %d actions: %+v", len(stored.Actions), stored.Actions)
	}
	byType := func(projectID string, kind featureartifact.AssistantActionType) Action {
		for _, action := range stored.Actions {
			if action.ProjectID == projectID && action.Type == kind {
				return action
			}
		}
		t.Fatalf("no %s for %q in %+v", kind, projectID, stored.Actions)
		return Action{}
	}
	api, ui := byType("prj_api", featureartifact.AssistantRecoverWorkOrder), byType("prj_ui", featureartifact.AssistantRecoverWorkOrder)
	docs, research := byType("prj_docs", featureartifact.AssistantStartWorkOrder), byType("", featureartifact.AssistantResearch)
	heard := strings.Join(stored.PendingEvents, "\n")
	if !strings.Contains(heard, "names it in project_id") || !strings.Contains(heard, "“Elsewhere” (prj_out) is not in this workspace") {
		t.Fatalf("she hears = %q", heard)
	}

	// The docs site leaves the workspace before the watcher looks.
	projects.projects["prj_docs"].GroupID = ""
	type applied struct{ scope, id string }
	var applies []applied
	watcher := Watcher{Service: service, Apply: func(_ context.Context, scope, actionID string) error {
		applies = append(applies, applied{scope, actionID})
		if actionID == api.ID && service.autopilotLock("prj_api").TryLock() {
			t.Errorf("the API's action applied without the API's lock")
		}
		return nil
	}}
	watcher.Tick(ctx)
	if !slices.Equal(applies, []applied{{"grp_shop", research.ID}, {"grp_shop", api.ID}}) {
		t.Fatalf("applied %+v", applies)
	}
	stored, err = service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range stored.Actions {
		switch action.ID {
		case ui.ID:
			// The UI's say is Ask first: sending work back to Ready is the
			// user's, as in the UI's own chat.
			if !action.LeftForUser || !strings.Contains(action.LeftReason, "Sending work back to Ready needs your approval") {
				t.Fatalf("the UI's action = %+v", action)
			}
		case docs.ID:
			if !action.LeftForUser || !strings.Contains(action.LeftReason, "is not in this workspace") {
				t.Fatalf("the moved-out project's action = %+v", action)
			}
		}
	}
}

// A helper a workspace's chat started for one of its projects works on that
// project's routes, and its result is a card naming the project, taken
// under that project's say.
func TestAWorkspaceHelperWorksForItsProject(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects, service.config.Features = shop(), shopFeatures()
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	ctx := t.Context()
	stored, done, err := service.open("grp_shop", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "act_1", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantWriteBrief, WorkOrderID: "fea_api", ProjectID: "prj_api"}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := service.Resolve(ctx, "grp_shop", "act_1", ActionApplied, "Writing the brief.", Created{Helper: &Helper{
		ID: "brief_1", Kind: HelperBrief, WorkOrderID: "fea_api", Title: "Orders endpoint", ProjectID: "prj_api"}}); err != nil {
		t.Fatal(err)
	}
	var readFor []string
	watcher := Watcher{Service: service, Helpers: func(_ context.Context, projectID string, _ Helper) (HelperState, error) {
		readFor = append(readFor, projectID)
		return HelperState{Status: HelperProposes, Turn: 1, Text: "The brief."}, nil
	}}
	watcher.followHelpers(ctx, "grp_shop")
	if !slices.Equal(readFor, []string{"prj_api"}) {
		t.Fatalf("the helper was read for %v", readFor)
	}
	conversation, err := service.Get(ctx, "grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	card := conversation.Actions[len(conversation.Actions)-1]
	if card.Type != featureartifact.AssistantAcceptBrief || card.ProjectID != "prj_api" || !card.Take {
		t.Fatalf("the brief's card = %+v", card)
	}
}

// Her tool from a workspace's chat applies an action on one of its projects
// under that project's lock, and refuses one that names no member, saying
// why. A project's own chat acts only on its project.
func TestHerToolInAWorkspaceAppliesAsTheProject(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects = shop()
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	runningTurn(t, service, "grp_shop", "att_1")
	var appliedFor []string
	service.SetApplyNow(func(_ context.Context, scope string) { appliedFor = append(appliedFor, scope) })
	create := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked", Title: "Orders",
		Steps: "quick", Take: true, ProjectID: "prj_api"}
	if _, err := service.Act(t.Context(), "att_1", create); err != nil || !slices.Equal(appliedFor, []string{"prj_api"}) {
		t.Fatalf("act = %v, applied for %v", err, appliedFor)
	}
	create.ProjectID, create.Title = "prj_out", "Elsewhere"
	if _, err := service.Act(t.Context(), "att_1", create); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "is not in this workspace") {
		t.Fatalf("an action outside the workspace: %v", err)
	}
	if _, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartAutopilot, Reason: "Goal", ProjectID: "prj_api"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a goal from a workspace: %v", err)
	}

	runningTurn(t, service, "prj_api", "att_2")
	appliedFor = nil
	create.ProjectID, create.Title = "prj_ui", "Another's"
	if _, err := service.Act(t.Context(), "att_2", create); !errors.Is(err, ErrInvalid) || len(appliedFor) != 0 {
		t.Fatalf("a project's chat acted on another project: %v", err)
	}
	create.ProjectID, create.Title = "prj_api", "Its own"
	if _, err := service.Act(t.Context(), "att_2", create); err != nil || !slices.Equal(appliedFor, []string{"prj_api"}) {
		t.Fatalf("a project's chat naming itself: %v, applied for %v", err, appliedFor)
	}
	stored, err := service.read("prj_api")
	if err != nil || len(stored.Actions) != 1 || stored.Actions[0].ProjectID != "" {
		t.Fatalf("the project's own action = %+v err=%v", stored.Actions, err)
	}
}
