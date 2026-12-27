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

// shop is a workspace (grp_shop) of an API, a UI, and a docs site, beside a
// project outside it.
func shop() workspaceProjects {
	return workspaceProjects{projects: map[string]*project.Project{
		"prj_api":  {ID: "prj_api", Name: "API", GroupID: "grp_shop"},
		"prj_ui":   {ID: "prj_ui", Name: "UI", GroupID: "grp_shop"},
		"prj_docs": {ID: "prj_docs", Name: "Docs", GroupID: "grp_shop"},
		"prj_out":  {ID: "prj_out", Name: "Elsewhere"},
	}}
}

func shopFeatures() projectFeatures {
	mine := func(id, title string, state feature.State) feature.Feature {
		return feature.Feature{ID: id, Title: title, State: state, CreatedBy: feature.CreatedByAssistant}
	}
	// The API's work is hers to finish: it merges by itself. The UI's merge
	// waits for the user's word.
	handed := mine("fea_api", "Orders endpoint", feature.StateImplementing)
	handed.MergePolicy = project.MergePolicyAutoAfterGates
	return projectFeatures{
		"prj_api":  {handed},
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
		"Your say here, how the user likes you to work:",
		`work order "Orders endpoint" (fea_api, yours to finish)`,
		`work order "Orders page" (fea_ui, yours, its merge waits for the user's word)`,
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
	if !strings.Contains(worker.puts[0].Instructions, "after_project that project's ID") ||
		!strings.Contains(worker.puts[0].Instructions, "after_when deployed") {
		t.Fatalf("her brief does not say work can wait for another project's work")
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
	docs, research := byType("prj_docs", featureartifact.AssistantStartWorkOrder), byType("prj_api", featureartifact.AssistantResearch)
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
	// The API is watched with the projects (W3), before the workspace's
	// own look.
	if !slices.Equal(applies, []applied{{"grp_shop", api.ID}, {"grp_shop", research.ID}}) {
		t.Fatalf("applied %+v", applies)
	}
	stored, err = service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range stored.Actions {
		switch action.ID {
		case ui.ID:
			// The UI's work is not hers to finish: sending it back to Ready
			// is the user's, as in the UI's own chat.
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
// because she holds a goal in that project.
func TestAWorkspaceHelperWorksForItsProject(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects, service.config.Features = shop(), shopFeatures()
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	ctx := t.Context()
	holdGoal(t, service, "prj_api", "orders")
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

// seed puts actions in the scope's most recently used chat.
func seed(t *testing.T, service *Service, scope string, actions ...Action) {
	t.Helper()
	stored, done, err := service.open(scope, "")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for index := range actions {
		actions[index].Status = cmpOr(actions[index].Status, ActionProposed)
	}
	stored.Actions = append(stored.Actions, actions...)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
}

func cmpOr(status, fallback ActionStatus) ActionStatus {
	if status == "" {
		return fallback
	}
	return status
}

func shopService(t *testing.T) (*Service, *workerStub) {
	t.Helper()
	service, worker := newTestService(t)
	service.config.Projects, service.config.Features = shop(), shopFeatures()
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	return service, worker
}

func createFor(projectID, title, item string, take bool) featureartifact.AssistantAction {
	return featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Next", Title: title,
		Steps: "quick", VisionItemID: item, Take: take, ProjectID: projectID}
}

// A project's look counts the work orders created for its vision items in
// its own chats and those its workspace's chats name it in, never another
// project's item of the same name.
func TestAWorkspaceProjectsItemsAreItsOwn(t *testing.T) {
	// Another project's work order for an item of the same ID claims nothing.
	service, _ := shopService(t)
	seed(t, service, "grp_shop",
		Action{ID: "act_ui", Status: ActionApplied, AssistantAction: createFor("prj_ui", "Sign-in page", "auth", false)},
		Action{ID: "act_api", AssistantAction: createFor("prj_api", "Sign-in API", "auth", true)})
	apply, err := service.autopilotActions(t.Context(), "prj_api")
	if err != nil || len(apply) != 1 || apply[0].ID != "act_api" {
		t.Fatalf("the API's create = %+v err=%v", apply, err)
	}

	// Its own work order for the item, created from the workspace's chat,
	// claims it for the project's own chat too.
	service, _ = shopService(t)
	applied := Action{ID: "act_ws", Status: ActionApplied, AssistantAction: createFor("prj_api", "Sign-in API", "auth", false)}
	applied.WorkOrderID = "fea_api"
	seed(t, service, "grp_shop", applied)
	own := createFor("", "Sign-in API again", "auth", true)
	seed(t, service, "prj_api", Action{ID: "act_own", AssistantAction: own})
	if apply, err := service.autopilotActions(t.Context(), "prj_api"); err != nil || len(apply) != 0 {
		t.Fatalf("a second work order for the item = %+v err=%v", apply, err)
	}
}

// Work that follows a title follows the same project's work, not another
// project's card of that name.
func TestAWorkspaceProjectFollowsOnlyItsOwnWork(t *testing.T) {
	service, _ := shopService(t)
	follows := createFor("prj_api", "Orders API", "", true)
	follows.After = "Login"
	seed(t, service, "grp_shop",
		Action{ID: "act_ui", AssistantAction: createFor("prj_ui", "Login", "", false)},
		Action{ID: "act_api", AssistantAction: follows})
	apply, err := service.autopilotActions(t.Context(), "prj_api")
	if err != nil || len(apply) != 1 || apply[0].HoldStart || apply[0].Queued {
		t.Fatalf("the API's create = %+v err=%v", apply, err)
	}
}

// An action that needs no project is the same action with or without one:
// listed after her tool took it, it is not taken again.
func TestHerToolsActionsDedupeWhateverProjectTheyName(t *testing.T) {
	service, worker := shopService(t)
	if _, err := service.Send(t.Context(), "grp_shop", "What is the VAT rate?", "msg-1"); err != nil {
		t.Fatal(err)
	}
	stored, err := service.read("grp_shop")
	if err != nil {
		t.Fatal(err)
	}
	research := featureartifact.AssistantAction{Type: featureartifact.AssistantDelegate, Reason: "A fact", Title: "VAT",
		Description: "Write up the VAT rates."}
	named := research
	named.ProjectID = "prj_api"
	if _, err := service.Act(t.Context(), stored.AttemptID, named); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Act(t.Context(), stored.AttemptID, research); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Looking it up.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{research, named}},
	})
	conversation, err := service.Get(t.Context(), "grp_shop")
	if err != nil || len(conversation.Actions) != 1 {
		t.Fatalf("actions = %+v err=%v", conversation.Actions, err)
	}
}

// flakyProjects cannot be read for a while.
type flakyProjects struct{ workspaceProjects }

func (flakyProjects) GetByID(context.Context, string) (project.Project, error) {
	return project.Project{}, errors.New("database unavailable")
}

// A taken action is left for the user only when its project is known not to
// be in the workspace; when that cannot be told, it waits for a later look.
func TestAWorkspaceActionWaitsWhenItsProjectCannotBeRead(t *testing.T) {
	service, _ := shopService(t)
	seed(t, service, "grp_shop", Action{ID: "act_api", AssistantAction: createFor("prj_api", "Orders", "", true)})
	service.config.Projects = flakyProjects{shop()}
	if targets := service.groupTargets(t.Context(), "grp_shop"); len(targets) != 0 {
		t.Fatalf("targets = %v", targets)
	}
	stored, err := service.read("grp_shop")
	if err != nil || stored.Actions[0].AutoTried || stored.Actions[0].LeftForUser {
		t.Fatalf("the action = %+v err=%v", stored.Actions, err)
	}
	service.config.Projects = shop()
	if targets := service.groupTargets(t.Context(), "grp_shop"); !slices.Equal(targets, []string{"prj_api"}) {
		t.Fatalf("targets once readable = %v", targets)
	}
}

// Workspace cards fit the chat they are proposed in: a project's chat
// moves only itself and fills it in, a workspace's chat moves in or out of
// itself and deletes only itself, and workspaces do not nest. A project's
// chat adds a sibling app only once it is in a workspace.
func TestWorkspaceCardsFitTheirChat(t *testing.T) {
	ctx := context.Background()
	check := func(scope string, action featureartifact.AssistantAction) (featureartifact.AssistantAction, string) {
		t.Helper()
		why, err := WorkspaceScope(ctx, shop(), scope, &action)
		if err != nil {
			t.Fatal(err)
		}
		return action, why
	}
	if filled, why := check("prj_out", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkspace, Title: "Shop"}); why != "" ||
		!slices.Equal(filled.ProjectIDs, []string{"prj_out"}) {
		t.Fatalf("create from a project = %q %v", why, filled.ProjectIDs)
	}
	if filled, why := check("prj_out", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, WorkspaceID: "grp_shop"}); why != "" ||
		!slices.Equal(filled.ProjectIDs, []string{"prj_out"}) {
		t.Fatalf("move from a project = %q %v", why, filled.ProjectIDs)
	}
	if filled, why := check("grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantDeleteWorkspace}); why != "" || filled.WorkspaceID != "grp_shop" {
		t.Fatalf("delete from its chat = %q %q", why, filled.WorkspaceID)
	}
	for name, test := range map[string]struct {
		scope  string
		action featureartifact.AssistantAction
	}{
		"nested":              {"grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkspace, Title: "Inner"}},
		"another project":     {"prj_out", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_api"}}},
		"out of a stranger":   {"grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_out"}}},
		"in twice":            {"grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_api"}, WorkspaceID: "grp_shop"}},
		"elsewhere":           {"grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_out"}, WorkspaceID: "grp_home"}},
		"nothing to move":     {TopLevel, featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, WorkspaceID: "grp_shop"}},
		"no such project":     {TopLevel, featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_gone"}}},
		"another workspace":   {"grp_shop", featureartifact.AssistantAction{Type: featureartifact.AssistantDeleteWorkspace, WorkspaceID: "grp_home"}},
		"delete from project": {"prj_api", featureartifact.AssistantAction{Type: featureartifact.AssistantDeleteWorkspace, WorkspaceID: "grp_shop"}},
		"unnamed at the top":  {TopLevel, featureartifact.AssistantAction{Type: featureartifact.AssistantDeleteWorkspace}},
		"an app alone":        {"prj_out", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateApp, Title: "Admin"}},
	} {
		if _, why := check(test.scope, test.action); why == "" {
			t.Errorf("%s: allowed", name)
		}
	}
	if _, why := check("prj_api", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateApp, Title: "Admin"}); why != "" {
		t.Fatalf("a sibling app from a workspace project: %q", why)
	}
	for _, kind := range []featureartifact.AssistantActionType{featureartifact.AssistantCreateWorkspace,
		featureartifact.AssistantMoveProject, featureartifact.AssistantDeleteWorkspace} {
		if HardLimit(Action{AssistantAction: featureartifact.AssistantAction{Type: kind, Asked: true}}, Limits{Handed: true}) == "" {
			t.Errorf("%s does not wait for the user", kind)
		}
	}
}
