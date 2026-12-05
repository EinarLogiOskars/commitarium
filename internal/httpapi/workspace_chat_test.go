package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// sayProjects are the group store's projects, whose say can change.
type sayProjects struct {
	*groupProjects
}

func (projects sayProjects) UpdateAssistantMode(_ context.Context, id string, mode project.AssistantMode) (project.Project, error) {
	member, ok := projects.store.projects[id]
	if !ok {
		return project.Project{}, project.ErrNotFound
	}
	member.AssistantMode = mode
	return projects.GetByID(context.Background(), id)
}

// shopStore is a workspace (grp_shop) of an API Mayka builds everything in
// and a UI where she asks first, beside a project outside it.
func shopStore() *memoryGroups {
	return &memoryGroups{
		groups: map[string]group.Group{"grp_shop": {ID: "grp_shop", Name: "Shop"}},
		order:  []string{"grp_shop"},
		projects: map[string]*project.Project{
			"prj_api": {ID: "prj_api", Name: "API", GroupID: "grp_shop", AssistantMode: project.AssistantModeBuilds},
			"prj_ui":  {ID: "prj_ui", Name: "UI", GroupID: "grp_shop", AssistantMode: project.AssistantModeAssists},
			"prj_out": {ID: "prj_out", Name: "Elsewhere"},
		},
	}
}

// A card in a workspace's chat is applied on the project it names, as that
// project's own chat's card would be, under that project's hard limits;
// one naming no member project, or a goal, is refused.
func TestAWorkspaceCardActsOnTheProjectItNames(t *testing.T) {
	store := shopStore()
	stub := &conversationStub{}
	features := &recordingFeatureService{createResult: feature.Feature{ID: "fea_orders", ProjectID: "prj_ui", Title: "Orders page", State: feature.StateDraft}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(sayProjects{&groupProjects{store: store}}, features,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	card := func(action featureartifact.AssistantAction) {
		stub.action = conversations.Action{ID: "act_1", Status: conversations.ActionProposed, AssistantAction: action}
	}
	approve := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/grp_shop/actions/act_1/approve", strings.NewReader(`{}`)))
		return recorder
	}
	create := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked",
		Title: "Orders page", Steps: "quick", LeadAgent: "codex", LeadModel: "gpt-5.5", ProjectID: "prj_ui"}

	for name, projectID := range map[string]string{"no project": "", "outside the workspace": "prj_out", "missing": "prj_gone"} {
		create.ProjectID = projectID
		card(create)
		if recorder := approve(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "not_in_workspace") {
			t.Errorf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
	card(featureartifact.AssistantAction{Type: featureartifact.AssistantStartAutopilot, Reason: "Goal", ProjectID: "prj_ui"})
	if recorder := approve(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "action_needs_project") {
		t.Fatalf("a goal from a workspace: %d %s", recorder.Code, recorder.Body.String())
	}
	if features.createCalls != 0 {
		t.Fatalf("a refused card created %d work orders", features.createCalls)
	}

	create.ProjectID = "prj_ui"
	card(create)
	if recorder := approve(); recorder.Code != http.StatusOK || features.receivedProjectID != "prj_ui" ||
		stub.resolvedStatus != conversations.ActionApplied {
		t.Fatalf("approve on the UI: %d %s (created in %q)", recorder.Code, recorder.Body.String(), features.receivedProjectID)
	}

	// Moved out of the workspace, it is no longer the workspace's to act on.
	store.projects["prj_ui"].GroupID = ""
	stub.resolvedStatus = ""
	if recorder := approve(); recorder.Code != http.StatusConflict || stub.resolvedStatus != "" {
		t.Fatalf("a moved-out project's card: %d %s", recorder.Code, recorder.Body.String())
	}
	store.projects["prj_ui"].GroupID = "grp_shop"

	// The watcher's approval stops at the named project's hard limits: a
	// raise to Build everything the user did not plainly ask for is a card
	// in the UI, where she asks first, and nothing to stop in the API.
	apply := AssistantActionApplier(handler)
	raise := featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Go", Level: featureartifact.SayBuildEverything,
		Take: true, ProjectID: "prj_ui"}
	card(raise)
	if err := apply(t.Context(), "grp_shop", "act_1"); err == nil || !strings.Contains(err.Error(), "building everything here waits for your yes") ||
		store.projects["prj_ui"].AssistantMode != project.AssistantModeAssists {
		t.Fatalf("a raise in the UI: %v (mode %s)", err, store.projects["prj_ui"].AssistantMode)
	}
	raise.ProjectID, raise.Level = "prj_api", featureartifact.SayAskFirst
	card(raise)
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || store.projects["prj_api"].AssistantMode != project.AssistantModeAssists {
		t.Fatalf("the API's say: %v (mode %s)", err, store.projects["prj_api"].AssistantMode)
	}
}

// plan_project in a workspace's chat makes the project inside the
// workspace, and the chat stays in the workspace.
func TestAWorkspaceChatCreatesProjectsInside(t *testing.T) {
	store := shopStore()
	store.projects["prj_bank"] = &project.Project{ID: "prj_bank", Name: "Bank import"}
	groups := group.NewService(store)
	projects := &recordingProjectService{result: project.Project{ID: "prj_bank", Name: "Bank import"},
		getByIDResult: project.Project{ID: "prj_bank", Name: "Bank import"}}
	agents := testAgents()
	service, err := conversations.NewService(conversations.Config{
		Root: t.TempDir(), WorkspaceRoot: t.TempDir(), Projects: projects, Groups: groups, Agents: agents,
		Describer: chatDescriber{},
		Workers: func(string) (workerhttp.Service, error) {
			return answeringWorker{actions: []featureartifact.AssistantAction{{
				Type: featureartifact.AssistantPlanProject, Reason: "A real project", Title: "Bank import",
				Description: "Reads the bank's CSV exports every night.", AppBrief: "Nightly.",
			}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveSettings(t.Context(), conversations.Settings{Agent: "codex", Model: "gpt-6-luna"}); err != nil {
		t.Fatal(err)
	}
	if err := service.SetDeveloperMode(t.Context(), "grp_shop", true); err != nil {
		t.Fatal(err)
	}
	recorder := &wakeRecorder{Service: service, woken: map[string]string{}}
	apps := appProjects{&assistantModeProjects{recordingProjectService: projects}}
	loose := looseChats{service: recorder, projects: projects, visions: &planningVisions{}}
	loose.handler = NewWithWorkspaceRealWorkflowDeletionAndModels(apps, &recordingFeatureService{}, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, recorder, agents, loose.visions, groups)

	const base = "/api/v1/assistant/conversations/grp_shop"
	code, created, body := loose.call(t, http.MethodPost, base+"/chats", "")
	if code != http.StatusCreated {
		t.Fatalf("create chat: %d %s", code, body)
	}
	if code, _, body := loose.call(t, http.MethodPost, base+"/chats/"+created.Chat+"/messages",
		`{"message":"Could something read my bank's CSVs every night?"}`); code != http.StatusOK && code != http.StatusAccepted {
		t.Fatalf("send: %d %s", code, body)
	}
	_, answered, _ := loose.call(t, http.MethodGet, base+"/chats/"+created.Chat, "")
	if len(answered.Actions) != 1 {
		t.Fatalf("actions = %+v", answered.Actions)
	}
	code, approved, body := loose.call(t, http.MethodPost, base+"/actions/"+answered.Actions[0].ID+"/approve", `{}`)
	if code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, body)
	}
	if approved.Scope != "grp_shop" || approved.Chat != created.Chat || approved.Actions[0].ProjectID != "prj_bank" ||
		approved.Actions[0].Status != conversations.ActionApplied {
		t.Fatalf("approved = %s", body)
	}
	if store.projects["prj_bank"].GroupID != "grp_shop" {
		t.Fatalf("the new project is in %q", store.projects["prj_bank"].GroupID)
	}
	if chats, _ := service.Chats(t.Context(), "grp_shop", true); len(chats) != 1 {
		t.Fatalf("the workspace's chats = %+v", chats)
	}
}

// filesRemoved records the scopes whose files a deletion removed.
type filesRemoved struct{ scopes []string }

func (files *filesRemoved) DeleteProject(_ context.Context, scope string) error {
	files.scopes = append(files.scopes, scope)
	return nil
}

// A workspace owns the files attached in its chats and what its helpers
// made; deleting it removes them.
func TestAWorkspaceOwnsItsChatsFiles(t *testing.T) {
	store := shopStore()
	documentStore, err := documents.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := &filesRemoved{}
	groups := group.NewService(store).WithFiles(documentStore, files)
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, groups, DocumentService(documentStore))
	serve := func(method, path, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}
	attach := `{"name":"spec.md","content_base64":"` + base64.StdEncoding.EncodeToString([]byte("# Spec")) + `"}`
	if added := serve(http.MethodPost, "/api/v1/attachments/grp_shop", attach); added.Code != http.StatusCreated {
		t.Fatalf("attach in a workspace: %d %s", added.Code, added.Body.String())
	}
	if read := serve(http.MethodGet, "/api/v1/attachments/grp_shop/spec.md", ""); read.Code != http.StatusOK || read.Body.String() != "# Spec" {
		t.Fatalf("read it back: %d %s", read.Code, read.Body.String())
	}
	if missing := serve(http.MethodPost, "/api/v1/attachments/grp_gone", attach); missing.Code != http.StatusNotFound {
		t.Fatalf("attach in a missing workspace: %d", missing.Code)
	}
	if deleted := serve(http.MethodDelete, "/api/v1/groups/grp_shop", ""); deleted.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", deleted.Code, deleted.Body.String())
	}
	if listed, err := documentStore.List(t.Context(), "grp_shop"); err != nil || len(listed) != 0 {
		t.Fatalf("documents after the delete = %+v err=%v", listed, err)
	}
	if len(files.scopes) != 1 || files.scopes[0] != "grp_shop" {
		t.Fatalf("outputs removed for %v", files.scopes)
	}
}
