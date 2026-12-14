package httpapi

import (
	"context"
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

// movingChats is a conversation stub that also moves chats, and records
// where they went.
type movingChats struct {
	*conversationStub
	movedTo string
}

func (chats *movingChats) MoveChat(_ context.Context, _, _, to string) (conversations.Conversation, error) {
	chats.movedTo = to
	return conversations.Conversation{Scope: to, Chat: "main"}, nil
}

// workspaceCard approves one of Mayka's workspace cards in scope, over a
// store of an API, a UI and a project already in the workspace grp_home.
func workspaceCard(t *testing.T, scope string, action featureartifact.AssistantAction) (*httptest.ResponseRecorder, *memoryGroups, *movingChats) {
	t.Helper()
	store := &memoryGroups{groups: map[string]group.Group{"grp_home": {ID: "grp_home", Name: "Home"}}, order: []string{"grp_home"},
		projects: map[string]*project.Project{
			"prj_api": {ID: "prj_api", Name: "API"}, "prj_ui": {ID: "prj_ui", Name: "UI"},
			"prj_lamp": {ID: "prj_lamp", Name: "Lamp", GroupID: "grp_home"},
		}}
	action.Reason = "The user asked"
	chats := &movingChats{conversationStub: &conversationStub{action: conversations.Action{
		ID: "act_1", Chat: "main", Status: conversations.ActionProposed, AssistantAction: action,
	}}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, group.NewService(store).WithChats(&removedChats{}), chats)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/assistant/conversations/"+scope+"/actions/act_1/approve", strings.NewReader(`{}`)))
	return recorder, store, chats
}

// From the top level a workspace is created with its projects, and the chat
// that made it carries on in it.
func TestMaykaCreatesAWorkspaceFromTheTopLevel(t *testing.T) {
	recorder, store, chats := workspaceCard(t, conversations.TopLevel, featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkspace, Title: "Shop", ProjectIDs: []string{"prj_api", "prj_ui"},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", recorder.Code, recorder.Body.String())
	}
	created := ""
	for id, stored := range store.groups {
		if stored.Name == "Shop" {
			created = id
		}
	}
	if created == "" || store.projects["prj_api"].GroupID != created || store.projects["prj_ui"].GroupID != created {
		t.Fatalf("groups %+v, API in %q, UI in %q", store.groups, store.projects["prj_api"].GroupID, store.projects["prj_ui"].GroupID)
	}
	if chats.resolvedResult != "Created the workspace “Shop” with “API” and “UI”." || chats.movedTo != created {
		t.Fatalf("result %q, chat moved to %q", chats.resolvedResult, chats.movedTo)
	}
}

// From a project's chat the project joins the new workspace, and the chat
// stays with it.
func TestMaykaTurnsAProjectIntoAWorkspace(t *testing.T) {
	recorder, store, chats := workspaceCard(t, "prj_api", featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkspace, Title: "Shop",
	})
	if recorder.Code != http.StatusOK || store.projects["prj_api"].GroupID == "" || chats.movedTo != "" {
		t.Fatalf("approve = %d %s, API in %q, moved to %q", recorder.Code, recorder.Body.String(), store.projects["prj_api"].GroupID, chats.movedTo)
	}
}

func TestMaykaMovesProjectsInAndOut(t *testing.T) {
	recorder, store, chats := workspaceCard(t, conversations.TopLevel, featureartifact.AssistantAction{
		Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_api"}, WorkspaceID: "grp_home",
	})
	if recorder.Code != http.StatusOK || store.projects["prj_api"].GroupID != "grp_home" || chats.resolvedResult != "Moved “API” into “Home”." {
		t.Fatalf("move in = %d %s, result %q", recorder.Code, recorder.Body.String(), chats.resolvedResult)
	}
	recorder, store, chats = workspaceCard(t, "grp_home", featureartifact.AssistantAction{
		Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_lamp"},
	})
	if recorder.Code != http.StatusOK || store.projects["prj_lamp"].GroupID != "" || chats.resolvedResult != "Moved “Lamp” out of its workspace." {
		t.Fatalf("move out = %d %s, result %q", recorder.Code, recorder.Body.String(), chats.resolvedResult)
	}

	// A project's chat moves only itself; a workspace's chat only into itself.
	for name, test := range map[string]struct {
		scope  string
		action featureartifact.AssistantAction
	}{
		"another project": {"prj_api", featureartifact.AssistantAction{Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_ui"}}},
		"out of a project it does not hold": {"grp_home", featureartifact.AssistantAction{
			Type: featureartifact.AssistantMoveProject, ProjectIDs: []string{"prj_ui"}}},
		"a nested workspace": {"grp_home", featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkspace, Title: "Inner"}},
		"deleting from a project": {"prj_lamp", featureartifact.AssistantAction{
			Type: featureartifact.AssistantDeleteWorkspace, WorkspaceID: "grp_home"}},
	} {
		recorder, _, _ := workspaceCard(t, test.scope, test.action)
		if recorder.Code != http.StatusConflict {
			t.Errorf("%s = %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
}

// Deleting a workspace from its own chat takes the chat with it: the answer
// names the deleted workspace for the app to leave, and its projects stay.
func TestMaykaDeletesAWorkspace(t *testing.T) {
	recorder, store, chats := workspaceCard(t, "grp_home", featureartifact.AssistantAction{Type: featureartifact.AssistantDeleteWorkspace})
	var answer deletedWorkspace
	if recorder.Code != http.StatusOK || json.NewDecoder(recorder.Body).Decode(&answer) != nil || answer.DeletedWorkspace != "grp_home" {
		t.Fatalf("delete = %d %s", recorder.Code, recorder.Body.String())
	}
	if _, ok := store.groups["grp_home"]; ok || store.projects["prj_lamp"].GroupID != "" || chats.resolvedStatus != "" {
		t.Fatalf("groups %+v, lamp in %q, resolved %q", store.groups, store.projects["prj_lamp"].GroupID, chats.resolvedStatus)
	}

	// From the top level the card records the deletion.
	recorder, store, chats = workspaceCard(t, conversations.TopLevel, featureartifact.AssistantAction{
		Type: featureartifact.AssistantDeleteWorkspace, WorkspaceID: "grp_home",
	})
	if recorder.Code != http.StatusOK || len(store.groups) != 0 || !strings.HasPrefix(chats.resolvedResult, "Deleted the workspace “Home”.") {
		t.Fatalf("delete from the top level = %d %s, result %q", recorder.Code, recorder.Body.String(), chats.resolvedResult)
	}
}
