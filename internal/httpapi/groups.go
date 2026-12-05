package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Workspaces (ONE_MAYKA_PLAN.md, Decision 3) are groups in the code and the
// API (grp_…), since "workspace" already names an agent's checkout; the UI
// says Workspace. A workspace's chats are the conversation routes' scope
// grp_….

// GroupService creates, renames and deletes workspaces and moves projects
// in and out of them.
type GroupService interface {
	ListGroups(ctx context.Context) ([]group.Group, error)
	CreateGroup(ctx context.Context, name string) (group.Group, error)
	GetGroup(ctx context.Context, id string) (group.Group, error)
	RenameGroup(ctx context.Context, id, name string) (group.Group, error)
	DeleteGroup(ctx context.Context, id string) error
	MoveProject(ctx context.Context, projectID, groupID string) error
}

type groupResponse struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	AssistantMode project.AssistantMode `json:"assistant_mode"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
}

func newGroupResponse(stored group.Group) groupResponse {
	mode := stored.AssistantMode
	if !mode.IsValid() {
		mode = project.DefaultAssistantMode()
	}
	return groupResponse{
		ID: stored.ID, Name: stored.Name, AssistantMode: mode, CreatedAt: stored.CreatedAt, UpdatedAt: stored.UpdatedAt,
	}
}

type groupNameRequest struct {
	Name string `json:"name"`
}

type projectGroupRequest struct {
	GroupID string `json:"group_id"`
}

func (api *API) registerGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/groups", api.listGroupsHandler)
	mux.HandleFunc("POST /api/v1/groups", api.createGroupHandler)
	mux.HandleFunc("GET /api/v1/groups/{id}", api.getGroupHandler)
	mux.HandleFunc("PUT /api/v1/groups/{id}/name", api.renameGroupHandler)
	mux.HandleFunc("DELETE /api/v1/groups/{id}", api.deleteGroupHandler)
	// A project's workspace: PUT moves it in (out of any other), DELETE
	// moves it out. It answers the project.
	mux.HandleFunc("PUT /api/v1/projects/{id}/group", api.moveProjectIntoGroupHandler)
	mux.HandleFunc("DELETE /api/v1/projects/{id}/group", api.moveProjectOutOfGroupHandler)
}

// writeGroupError answers the errors every group route shares.
func writeGroupError(w http.ResponseWriter, err error, doing string) {
	switch {
	case errors.Is(err, group.ErrNotFound):
		writeError(w, http.StatusNotFound, "group_not_found", "workspace not found")
	case errors.Is(err, project.ErrNotFound):
		writeError(w, http.StatusNotFound, "project_not_found", "project not found")
	case errors.Is(err, group.ErrNameRequired):
		writeError(w, http.StatusBadRequest, "invalid_name", "a name is required (at most 120 characters)")
	default:
		log.Printf("%s: %v", doing, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func (api *API) listGroupsHandler(w http.ResponseWriter, r *http.Request) {
	groups, err := api.groups.ListGroups(r.Context())
	if err != nil {
		writeGroupError(w, err, "list workspaces")
		return
	}
	response := make([]groupResponse, 0, len(groups))
	for _, stored := range groups {
		response = append(response, newGroupResponse(stored))
	}
	writeJSON(w, http.StatusOK, response, "workspaces")
}

func (api *API) createGroupHandler(w http.ResponseWriter, r *http.Request) {
	request := groupNameRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	created, err := api.groups.CreateGroup(r.Context(), request.Name)
	if err != nil {
		writeGroupError(w, err, "create workspace")
		return
	}
	writeJSON(w, http.StatusCreated, newGroupResponse(created), "workspace")
}

func (api *API) getGroupHandler(w http.ResponseWriter, r *http.Request) {
	stored, err := api.groups.GetGroup(r.Context(), r.PathValue("id"))
	if err != nil {
		writeGroupError(w, err, "get workspace "+r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, newGroupResponse(stored), "workspace")
}

func (api *API) renameGroupHandler(w http.ResponseWriter, r *http.Request) {
	request := groupNameRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	renamed, err := api.groups.RenameGroup(r.Context(), r.PathValue("id"), request.Name)
	if err != nil {
		writeGroupError(w, err, "rename workspace "+r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, newGroupResponse(renamed), "workspace")
}

// deleteGroupHandler deletes a workspace: its projects stay, moved out, and
// only its own chats go.
func (api *API) deleteGroupHandler(w http.ResponseWriter, r *http.Request) {
	if err := api.groups.DeleteGroup(r.Context(), r.PathValue("id")); err != nil {
		writeGroupError(w, err, "delete workspace "+r.PathValue("id"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// moveProjectIntoGroupHandler moves a project into a workspace, out of any
// other it was in. Its chats stay its own.
func (api *API) moveProjectIntoGroupHandler(w http.ResponseWriter, r *http.Request) {
	request := projectGroupRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	if request.GroupID == "" {
		writeError(w, http.StatusBadRequest, "invalid_json", "group_id is required")
		return
	}
	api.moveProject(w, r, request.GroupID)
}

func (api *API) moveProjectOutOfGroupHandler(w http.ResponseWriter, r *http.Request) {
	api.moveProject(w, r, "")
}

func (api *API) moveProject(w http.ResponseWriter, r *http.Request, groupID string) {
	projectID := r.PathValue("id")
	if err := api.groups.MoveProject(r.Context(), projectID, groupID); err != nil {
		writeGroupError(w, err, "move project "+projectID)
		return
	}
	moved, err := api.projects.GetByID(r.Context(), projectID)
	if err != nil {
		writeGroupError(w, err, "read moved project "+projectID)
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(moved), "project")
}
