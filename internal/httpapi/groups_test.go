package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// memoryGroups is a group store whose projects are the ones in projects.
type memoryGroups struct {
	groups   map[string]group.Group
	order    []string
	projects map[string]*project.Project
}

func (store *memoryGroups) Create(_ context.Context, created group.Group) error {
	store.groups[created.ID] = created
	store.order = append(store.order, created.ID)
	return nil
}

func (store *memoryGroups) GetByID(_ context.Context, id string) (group.Group, error) {
	stored, ok := store.groups[id]
	if !ok {
		return group.Group{}, group.ErrNotFound
	}
	return stored, nil
}

func (store *memoryGroups) List(context.Context) ([]group.Group, error) {
	listed := []group.Group{}
	for _, id := range store.order {
		if stored, ok := store.groups[id]; ok {
			listed = append(listed, stored)
		}
	}
	return listed, nil
}

func (store *memoryGroups) Rename(_ context.Context, id, name string, at time.Time) (group.Group, error) {
	stored, ok := store.groups[id]
	if !ok {
		return group.Group{}, group.ErrNotFound
	}
	stored.Name, stored.UpdatedAt = name, at
	store.groups[id] = stored
	return stored, nil
}

func (store *memoryGroups) SetAssistantMode(_ context.Context, id string, mode project.AssistantMode, at time.Time) (group.Group, error) {
	stored, ok := store.groups[id]
	if !ok {
		return group.Group{}, group.ErrNotFound
	}
	stored.AssistantMode, stored.UpdatedAt = mode, at
	store.groups[id] = stored
	return stored, nil
}

func (store *memoryGroups) Delete(_ context.Context, id string) error {
	if _, ok := store.groups[id]; !ok {
		return group.ErrNotFound
	}
	delete(store.groups, id)
	for _, member := range store.projects {
		if member.GroupID == id {
			member.GroupID = ""
		}
	}
	return nil
}

func (store *memoryGroups) SetProjectGroup(_ context.Context, projectID, groupID string) error {
	if _, ok := store.groups[groupID]; groupID != "" && !ok {
		return group.ErrNotFound
	}
	member, ok := store.projects[projectID]
	if !ok {
		return project.ErrNotFound
	}
	member.GroupID = groupID
	return nil
}

// groupProjects answers the store's projects.
type groupProjects struct {
	recordingProjectService
	store *memoryGroups
}

func (projects *groupProjects) GetByID(_ context.Context, id string) (project.Project, error) {
	member, ok := projects.store.projects[id]
	if !ok {
		return project.Project{}, project.ErrNotFound
	}
	// Its workspace's level is read with it, as the database does.
	read := *member
	read.GroupAssistantMode = projects.store.groups[read.GroupID].AssistantMode
	return read, nil
}

type removedChats struct{ scopes []string }

func (chats *removedChats) DeleteProject(_ context.Context, scope string) error {
	chats.scopes = append(chats.scopes, scope)
	return nil
}

func TestWorkspaceRoutes(t *testing.T) {
	store := &memoryGroups{groups: map[string]group.Group{}, projects: map[string]*project.Project{
		"prj_api": {ID: "prj_api", Name: "API"}, "prj_ui": {ID: "prj_ui", Name: "UI"},
	}}
	chats := &removedChats{}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, group.NewService(store).WithChats(chats))
	serve := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}
	errorCode := func(recorder *httptest.ResponseRecorder) string {
		t.Helper()
		var response testErrorResponse
		if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
			t.Fatalf("decode error %d: %v", recorder.Code, err)
		}
		return response.Error.Code
	}

	if listed := serve(http.MethodGet, "/api/v1/groups", ""); listed.Code != http.StatusOK || strings.TrimSpace(listed.Body.String()) != "[]" {
		t.Fatalf("empty list = %d %s", listed.Code, listed.Body.String())
	}
	if blank := serve(http.MethodPost, "/api/v1/groups", `{"name":"  "}`); blank.Code != http.StatusBadRequest || errorCode(blank) != "invalid_name" {
		t.Fatalf("a blank name = %d", blank.Code)
	}
	if malformed := serve(http.MethodPost, "/api/v1/groups", `{"name":`); malformed.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON = %d", malformed.Code)
	}
	createdRecorder := serve(http.MethodPost, "/api/v1/groups", `{"name":" Shop "}`)
	var created groupResponse
	if err := json.NewDecoder(createdRecorder.Body).Decode(&created); err != nil || createdRecorder.Code != http.StatusCreated ||
		!strings.HasPrefix(created.ID, "grp_") || created.Name != "Shop" || created.AssistantMode != project.AssistantModeAssists {
		t.Fatalf("create = %d %+v err=%v", createdRecorder.Code, created, err)
	}
	other := serve(http.MethodPost, "/api/v1/groups", `{"name":"Home"}`)
	var home groupResponse
	_ = json.NewDecoder(other.Body).Decode(&home)

	if got := serve(http.MethodGet, "/api/v1/groups/"+created.ID, ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"Shop"`) {
		t.Fatalf("get = %d %s", got.Code, got.Body.String())
	}
	if missing := serve(http.MethodGet, "/api/v1/groups/grp_missing", ""); missing.Code != http.StatusNotFound || errorCode(missing) != "group_not_found" {
		t.Fatalf("get missing = %d", missing.Code)
	}
	if renamed := serve(http.MethodPut, "/api/v1/groups/"+created.ID+"/name", `{"name":"Store"}`); renamed.Code != http.StatusOK ||
		!strings.Contains(renamed.Body.String(), `"Store"`) {
		t.Fatalf("rename = %d %s", renamed.Code, renamed.Body.String())
	}
	if renamed := serve(http.MethodPut, "/api/v1/groups/grp_missing/name", `{"name":"Store"}`); renamed.Code != http.StatusNotFound {
		t.Fatalf("rename missing = %d", renamed.Code)
	}
	if renamed := serve(http.MethodPut, "/api/v1/groups/"+created.ID+"/name", `{"name":""}`); renamed.Code != http.StatusBadRequest {
		t.Fatalf("rename blank = %d", renamed.Code)
	}
	var listed []groupResponse
	if err := json.NewDecoder(serve(http.MethodGet, "/api/v1/groups", "").Body).Decode(&listed); err != nil || len(listed) != 2 ||
		listed[0].Name != "Store" || listed[1].Name != "Home" {
		t.Fatalf("list = %+v err=%v", listed, err)
	}

	// Moving a project in answers it with its workspace; moving it into
	// another replaces the first; moving it out clears it.
	move := func(projectID, groupID string) projectResponse {
		t.Helper()
		recorder := serve(http.MethodPut, "/api/v1/projects/"+projectID+"/group", `{"group_id":"`+groupID+`"}`)
		var moved projectResponse
		if err := json.NewDecoder(recorder.Body).Decode(&moved); err != nil || recorder.Code != http.StatusOK || moved.GroupID != groupID {
			t.Fatalf("move %s into %s = %d %+v err=%v", projectID, groupID, recorder.Code, moved, err)
		}
		return moved
	}
	move("prj_api", created.ID)
	move("prj_ui", created.ID)
	move("prj_ui", home.ID)
	out := serve(http.MethodDelete, "/api/v1/projects/prj_ui/group", "")
	if out.Code != http.StatusOK || strings.Contains(out.Body.String(), "group_id") {
		t.Fatalf("move out = %d %s", out.Code, out.Body.String())
	}
	if missing := serve(http.MethodPut, "/api/v1/projects/prj_ui/group", `{"group_id":"grp_missing"}`); missing.Code != http.StatusNotFound ||
		errorCode(missing) != "group_not_found" {
		t.Fatalf("move into a missing workspace = %d", missing.Code)
	}
	if missing := serve(http.MethodPut, "/api/v1/projects/prj_missing/group", `{"group_id":"`+created.ID+`"}`); missing.Code != http.StatusNotFound ||
		errorCode(missing) != "project_not_found" {
		t.Fatalf("move a missing project = %d", missing.Code)
	}
	if empty := serve(http.MethodPut, "/api/v1/projects/prj_ui/group", `{}`); empty.Code != http.StatusBadRequest {
		t.Fatalf("move without a workspace = %d", empty.Code)
	}
	if got := serve(http.MethodGet, "/api/v1/projects/prj_api", ""); !strings.Contains(got.Body.String(), `"group_id":"`+created.ID+`"`) {
		t.Fatalf("a member project = %s", got.Body.String())
	}

	// Deleting a workspace moves its projects out and forgets its chats.
	if deleted := serve(http.MethodDelete, "/api/v1/groups/"+created.ID, ""); deleted.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", deleted.Code, deleted.Body.String())
	}
	if store.projects["prj_api"].GroupID != "" || len(chats.scopes) != 1 || chats.scopes[0] != created.ID {
		t.Fatalf("after the delete: project in %q, chats removed %v", store.projects["prj_api"].GroupID, chats.scopes)
	}
	if deleted := serve(http.MethodDelete, "/api/v1/groups/"+created.ID, ""); deleted.Code != http.StatusNotFound {
		t.Fatalf("delete again = %d", deleted.Code)
	}
}

// busyChats is a conversations service with a chat still answering in some
// scopes.
type busyChats struct {
	removedChats
	busy map[string]bool
}

func (chats *busyChats) ScopeBusy(_ context.Context, scope string) (bool, error) {
	return chats.busy[scope], nil
}

func TestDeletingAWorkspaceWaitsForItsChats(t *testing.T) {
	store := &memoryGroups{groups: map[string]group.Group{
		"grp_busy": {ID: "grp_busy", Name: "Busy"},
	}, projects: map[string]*project.Project{
		"prj_api": {ID: "prj_api", Name: "API", GroupID: "grp_busy"},
	}}
	chats := &busyChats{busy: map[string]bool{"grp_busy": true}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, group.NewService(store).WithChats(chats))
	remove := func(id string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/groups/"+id, nil))
		return recorder
	}

	busy := remove("grp_busy")
	var response testErrorResponse
	if err := json.NewDecoder(busy.Body).Decode(&response); err != nil || busy.Code != http.StatusConflict ||
		response.Error.Code != "assistant_busy" {
		t.Fatalf("delete while a chat answers = %d %+v err=%v", busy.Code, response, err)
	}
	if _, kept := store.groups["grp_busy"]; !kept || store.projects["prj_api"].GroupID != "grp_busy" || len(chats.scopes) != 0 {
		t.Fatalf("a busy workspace changed: kept=%v project in %q, chats removed %v",
			kept, store.projects["prj_api"].GroupID, chats.scopes)
	}
	if missing := remove("grp_missing"); missing.Code != http.StatusNotFound {
		t.Fatalf("delete a missing workspace = %d", missing.Code)
	}

	chats.busy["grp_busy"] = false
	if done := remove("grp_busy"); done.Code != http.StatusNoContent {
		t.Fatalf("delete once it has finished = %d %s", done.Code, done.Body.String())
	}
}
