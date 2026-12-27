package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// A workspace's say is her words alone (ADR-044): its route keeps them and
// takes no level, and moving a project in or out hands nothing over and
// changes none of its policies.
func TestAWorkspacesSayIsHerWords(t *testing.T) {
	store := shopStore()
	store.projects["prj_new"] = &project.Project{ID: "prj_new", Name: "New"}
	stub := &conversationStub{}
	projects := &groupProjects{store: store}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	serve := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}

	for _, body := range []string{`{}`, `{"words":3}`} {
		if bad := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", body); bad.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, bad.Code, bad.Body.String())
		}
	}
	// A level is no longer a say: on its own it sets nothing.
	if bad := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", `{"assistant_mode":"builds"}`); bad.Code != http.StatusBadRequest ||
		stub.say != "" {
		t.Fatalf("a level alone: %d %s (words %q)", bad.Code, bad.Body.String(), stub.say)
	}
	if bad := serve(http.MethodPut, "/api/v1/groups/grp_missing/say", `{"words":"Deploy after each change."}`); bad.Code != http.StatusNotFound ||
		stub.say != "" {
		t.Fatalf("a missing workspace: %d (words %q)", bad.Code, stub.say)
	}
	recorder := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", `{"words":"Deploy after each change."}`)
	var shop groupResponse
	body := recorder.Body.String()
	if err := json.Unmarshal([]byte(body), &shop); err != nil || recorder.Code != http.StatusOK || shop.ID != "grp_shop" ||
		stub.say != "Deploy after each change." || stub.sayScope != "grp_shop" || strings.Contains(body, "assistant_mode") {
		t.Fatalf("the workspace's say: %d %s (words %q in %q) err=%v", recorder.Code, body, stub.say, stub.sayScope, err)
	}
	// Empty words clear it.
	if cleared := serve(http.MethodPut, "/api/v1/groups/grp_shop/say", `{"words":""}`); cleared.Code != http.StatusOK || stub.say != "" {
		t.Fatalf("cleared: %d (words %q)", cleared.Code, stub.say)
	}

	// Moving a project in or out is only a move.
	for _, move := range []struct{ method, path, body, group string }{
		{http.MethodPut, "/api/v1/projects/prj_new/group", `{"group_id":"grp_shop"}`, "grp_shop"},
		{http.MethodDelete, "/api/v1/projects/prj_new/group", "", ""},
	} {
		moved := serve(move.method, move.path, move.body)
		if moved.Code != http.StatusOK || strings.Contains(moved.Body.String(), "assistant_mode") ||
			store.projects["prj_new"].GroupID != move.group {
			t.Fatalf("%s %s: %d %s (in %q)", move.method, move.path, moved.Code, moved.Body.String(), store.projects["prj_new"].GroupID)
		}
	}
	if projects.receivedMergePolicy != "" || projects.receivedAutonomyPolicy != "" || stub.handedScope != "" {
		t.Fatalf("a move changed policies (merge %q, autonomy %q) or handed her work (%q)", projects.receivedMergePolicy,
			projects.receivedAutonomyPolicy, stub.handedScope)
	}
	// The route that set a project's own level is gone.
	if gone := serve(http.MethodPut, "/api/v1/projects/prj_ui/assistant-mode", `{"assistant_mode":"builds"}`); gone.Code != http.StatusNotFound &&
		gone.Code != http.StatusMethodNotAllowed {
		t.Fatalf("the assistant-mode route answers %d: %s", gone.Code, gone.Body.String())
	}
}

// set_say in a workspace's chat that names no project keeps her words for
// the workspace; naming a project keeps them for that project alone. No
// hard limit stops it: there is no level to raise.
func TestSetSayInAWorkspaceChatSetsTheWorkspaces(t *testing.T) {
	store := shopStore()
	stub := &conversationStub{}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	apply := AssistantActionApplier(handler)
	card := func(action featureartifact.AssistantAction) {
		stub.action = conversations.Action{ID: "act_1", Status: conversations.ActionProposed, AssistantAction: action}
		stub.resolvedStatus, stub.resolvedResult = "", ""
	}

	say := featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Told so", Words: "Ship the API first.",
		Take: true}
	card(say)
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || stub.say != "Ship the API first." || stub.sayScope != "grp_shop" ||
		stub.resolvedResult != "Noted: Ship the API first." {
		t.Fatalf("the workspace's say: %v (%q in %q, result %q)", err, stub.say, stub.sayScope, stub.resolvedResult)
	}
	// Naming a project sets that project's own.
	say.ProjectID, say.Words = "prj_api", "Ask before every merge."
	card(say)
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || stub.say != "Ask before every merge." || stub.sayScope != "prj_api" {
		t.Fatalf("the API's own: %v (%q in %q)", err, stub.say, stub.sayScope)
	}
	// A card kept from when the say had a level sets none, here either.
	card(featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Go", Level: featureartifact.SayBuildEverything,
		Take: true})
	if err := apply(t.Context(), "grp_shop", "act_1"); err != nil || stub.say != "Ask before every merge." ||
		stub.resolvedStatus != conversations.ActionApplied || !strings.HasPrefix(stub.resolvedResult, "Noted.") {
		t.Fatalf("a level-only card: %v (%q, result %q)", err, stub.say, stub.resolvedResult)
	}
}
