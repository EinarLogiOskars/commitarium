package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// raisingProjects record which projects were handed to Mayka: raising her
// say runs a project's work to completion.
type raisingProjects struct {
	sayProjects
	raised *[]string
}

func (projects raisingProjects) UpdateAutonomyPolicy(_ context.Context, id string, _ project.AutonomyPolicy) (project.Project, error) {
	*projects.raised = append(*projects.raised, id)
	return projects.GetByID(context.Background(), id)
}

func (projects raisingProjects) List(context.Context) ([]project.Project, error) {
	listed := make([]project.Project, 0)
	for _, id := range []string{"prj_api", "prj_ui", "prj_out", "prj_new"} {
		if read, err := projects.GetByID(context.Background(), id); err == nil {
			listed = append(listed, read)
		}
	}
	return listed, nil
}

// A project follows its workspace's say until it sets its own (W3): the
// project's route clears its level with null or "inherit", the workspace's
// route sets the workspace's level and words, and every rise of the level
// that holds in a project, however it came, hands that project to Mayka.
func TestAProjectFollowsItsWorkspacesSay(t *testing.T) {
	store := shopStore()
	store.projects["prj_new"] = &project.Project{ID: "prj_new", Name: "New"}
	var raised []string
	stub := &conversationStub{}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(
		raisingProjects{sayProjects{&groupProjects{store: store}}, &raised}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	serve := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}
	read := func(recorder *httptest.ResponseRecorder) (response projectResponse) {
		t.Helper()
		if recorder.Code != http.StatusOK {
			t.Fatalf("%d %s", recorder.Code, recorder.Body.String())
		}
		if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
			t.Fatal(err)
		}
		return response
	}

	// The UI sets its own level; cleared, it follows the workspace's.
	ui := read(serve(http.MethodPut, "/api/v1/projects/prj_ui/assistant-mode", `{"assistant_mode":"assists"}`))
	if ui.OwnAssistantMode == nil || *ui.OwnAssistantMode != project.AssistantModeAssists {
		t.Fatalf("its own level: %+v", ui)
	}
	for _, body := range []string{`{}`, `{"assistant_mode":"sometimes"}`, `{"assistant_mode":3}`} {
		if bad := serve(http.MethodPut, "/api/v1/projects/prj_ui/assistant-mode", body); bad.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, bad.Code)
		}
	}
	ui = read(serve(http.MethodPut, "/api/v1/projects/prj_ui/assistant-mode", `{"assistant_mode":null}`))
	if ui.OwnAssistantMode != nil || ui.AssistantMode != project.AssistantModeAssists || len(raised) != 0 {
		t.Fatalf("cleared: %+v (raised %v)", ui, raised)
	}
	if body := serve(http.MethodGet, "/api/v1/projects/prj_ui", "").Body.String(); !strings.Contains(body, `"own_assistant_mode":null`) {
		t.Fatalf("the project's JSON: %s", body)
	}

	// Raising the workspace hands over the UI, which follows it, and not
	// the API, which builds already, nor a project outside it.
	if bad := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", `{}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("an empty say: %d", bad.Code)
	}
	if bad := serve(http.MethodPut, "/api/v1/groups/grp_missing/say", `{"assistant_mode":"builds"}`); bad.Code != http.StatusNotFound {
		t.Fatalf("a missing workspace: %d", bad.Code)
	}
	recorder := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", `{"assistant_mode":"builds","words":"Deploy after each change."}`)
	var shop groupResponse
	if err := json.NewDecoder(recorder.Body).Decode(&shop); err != nil || recorder.Code != http.StatusOK ||
		shop.AssistantMode != project.AssistantModeBuilds || stub.say != "Deploy after each change." {
		t.Fatalf("the workspace's say: %d %+v (words %q) err=%v", recorder.Code, shop, stub.say, err)
	}
	if !slices.Equal(raised, []string{"prj_ui"}) {
		t.Fatalf("raised %v, want the UI alone", raised)
	}
	ui = read(serve(http.MethodGet, "/api/v1/projects/prj_ui", ""))
	if ui.AssistantMode != project.AssistantModeBuilds || ui.OwnAssistantMode != nil {
		t.Fatalf("the UI follows: %+v", ui)
	}

	// A project moved in that set no level follows, and is handed over; one
	// that set its own keeps it.
	raised = nil
	moved := read(serve(http.MethodPut, "/api/v1/projects/prj_new/group", `{"group_id":"grp_shop"}`))
	if moved.AssistantMode != project.AssistantModeBuilds || !slices.Equal(raised, []string{"prj_new"}) {
		t.Fatalf("moved in: %+v (raised %v)", moved, raised)
	}
	store.projects["prj_out"].AssistantMode = project.AssistantModeAssists
	raised = nil
	kept := read(serve(http.MethodPut, "/api/v1/projects/prj_out/group", `{"group_id":"grp_shop"}`))
	if kept.AssistantMode != project.AssistantModeAssists || len(raised) != 0 {
		t.Fatalf("its own level: %+v (raised %v)", kept, raised)
	}
	// Joining a workspace as part of being created is no raise: a project
	// planned in a workspace that builds follows its level, but nothing is
	// handed over until the user builds it.
	store.projects["prj_planned"] = &project.Project{ID: "prj_planned", Name: "Planned"}
	raised = nil
	joining := httptest.NewRecorder()
	handler.ServeHTTP(joining, httptest.NewRequestWithContext(context.WithValue(t.Context(), ownSetup{}, true),
		http.MethodPut, "/api/v1/projects/prj_planned/group", strings.NewReader(`{"group_id":"grp_shop"}`)))
	if planned := read(joining); planned.AssistantMode != project.AssistantModeBuilds || len(raised) != 0 {
		t.Fatalf("a project created inside: %+v (raised %v)", planned, raised)
	}
	out := read(serve(http.MethodDelete, "/api/v1/projects/prj_new/group", ""))
	if out.AssistantMode != project.AssistantModeAssists {
		t.Fatalf("outside a workspace, unset is Ask first: %+v", out)
	}
}

// set_say in a workspace's chat that names no project sets the workspace's
// say, under the same hard limit as a project's: a raise she was not
// plainly asked for waits for the user, unless the workspace builds already.
func TestSetSayInAWorkspaceChatSetsTheWorkspaces(t *testing.T) {
	store := shopStore()
	stub := &conversationStub{}
	var raised []string
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(
		raisingProjects{sayProjects{&groupProjects{store: store}}, &raised}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	apply := AssistantActionApplier(handler)
	card := func(action featureartifact.AssistantAction) {
		stub.action = conversations.Action{ID: "act_1", Status: conversations.ActionProposed, AssistantAction: action}
	}

	raise := featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Go",
		Level: featureartifact.SayBuildEverything, Take: true}
	card(raise)
	if err := apply(t.Context(), "grp_shop", "act_1"); err == nil || !strings.Contains(err.Error(), "building everything here waits for your yes") ||
		store.groups["grp_shop"].AssistantMode == project.AssistantModeBuilds {
		t.Fatalf("an unasked raise: %v", err)
	}
	raise.Asked, raise.Words = true, "Ship the API first."
	card(raise)
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || store.groups["grp_shop"].AssistantMode != project.AssistantModeBuilds ||
		stub.say != "Ship the API first." || !strings.Contains(stub.resolvedResult, "builds everything in this workspace") {
		t.Fatalf("an asked raise: %v (%+v, words %q, result %q)", err, store.groups["grp_shop"], stub.say, stub.resolvedResult)
	}
	// Building everything already, she may take a raise again, and lower it.
	raise.Asked = false
	card(raise)
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil {
		t.Fatalf("a raise where it builds: %v", err)
	}
	card(featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Slow", Level: featureartifact.SayAskFirst, Take: true})
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || store.groups["grp_shop"].AssistantMode != project.AssistantModeAssists {
		t.Fatalf("lowered: %v (%+v)", err, store.groups["grp_shop"])
	}
	// Naming a project still sets that project's own.
	card(featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Slow", Level: featureartifact.SayAskFirst,
		Take: true, ProjectID: "prj_api"})
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || store.projects["prj_api"].AssistantMode != project.AssistantModeAssists ||
		store.groups["grp_shop"].AssistantMode != project.AssistantModeAssists {
		t.Fatalf("the API's own: %v", err)
	}
}
