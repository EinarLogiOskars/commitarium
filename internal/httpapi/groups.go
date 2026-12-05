package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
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
	SetAssistantMode(ctx context.Context, id string, mode project.AssistantMode) (group.Group, error)
}

type groupResponse struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	AssistantMode project.AssistantMode `json:"assistant_mode"`
	// SayWords are Mayka's own words in the workspace's say, which its
	// projects read beside their own.
	SayWords  string    `json:"say_words,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// sayReader reads Mayka's words in a scope's say.
type sayReader interface {
	SayOf(scope string) conversations.Say
}

// groupResponse is a workspace with its say's words, where they can be read.
func (api *API) groupResponse(stored group.Group) groupResponse {
	response := newGroupResponse(stored)
	if reader, ok := api.conversations.(sayReader); ok {
		response.SayWords = reader.SayOf(stored.ID).Words
	}
	return response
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
	mux.HandleFunc("PUT /api/v1/groups/{id}/say", api.setGroupSayHandler)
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
	case errors.Is(err, group.ErrBusy):
		writeError(w, http.StatusConflict, "assistant_busy", "Mayka is still answering in one of the workspace's chats")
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
		response = append(response, api.groupResponse(stored))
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
	writeJSON(w, http.StatusOK, api.groupResponse(stored), "workspace")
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
	writeJSON(w, http.StatusOK, api.groupResponse(renamed), "workspace")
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

// moveProject moves a project in or out. A project that set its own level
// keeps it; one that set none follows its new workspace's, and is handed to
// Mayka when that is Build everything (raised), unless the move is part of
// Commitarium creating it (ownSetup).
func (api *API) moveProject(w http.ResponseWriter, r *http.Request, groupID string) {
	projectID := r.PathValue("id")
	before, err := api.projects.GetByID(r.Context(), projectID)
	if err != nil {
		writeGroupError(w, err, "read project "+projectID)
		return
	}
	if err := api.groups.MoveProject(r.Context(), projectID, groupID); err != nil {
		writeGroupError(w, err, "move project "+projectID)
		return
	}
	moved, err := api.projects.GetByID(r.Context(), projectID)
	if err != nil {
		writeGroupError(w, err, "read moved project "+projectID)
		return
	}
	if !inOwnSetup(r.Context()) {
		moved = api.raised(r.Context(), before, moved)
	}
	writeJSON(w, http.StatusOK, newProjectResponse(moved), "project")
}

// handOverMarker records when a workspace's say became Build everything.
type handOverMarker interface {
	MarkHandedOver(ctx context.Context, scope string) error
}

// groupSayRequest sets a workspace's say: its level, her words, or both.
type groupSayRequest struct {
	AssistantMode project.AssistantMode `json:"assistant_mode"`
	Words         *string               `json:"words"`
}

// setGroupSayHandler sets the workspace's say from its settings: the level
// its projects without their own follow, and her words, which they read
// beside their own (W3). Raising the level hands every project that follows
// it to Mayka, as raising a project's own does.
func (api *API) setGroupSayHandler(w http.ResponseWriter, r *http.Request) {
	request := groupSayRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	if request.AssistantMode == "" && request.Words == nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "assistant_mode or words is required")
		return
	}
	if request.AssistantMode != "" && !request.AssistantMode.IsValid() {
		writeError(w, http.StatusBadRequest, "invalid_assistant_mode", "assistant_mode must be builds or assists")
		return
	}
	stored, err := api.setGroupSay(r.Context(), r.PathValue("id"), request.AssistantMode, request.Words)
	if err != nil {
		if errors.Is(err, errAssistantModeUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the workspace's say cannot be kept")
			return
		}
		if errors.Is(err, conversations.ErrInvalid) {
			writeConversationError(w, err)
			return
		}
		writeGroupError(w, err, "set the say of workspace "+r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, api.groupResponse(stored), "workspace")
}

// setGroupSay sets a workspace's level (unless mode is empty) and her words
// (unless nil), from its settings or her set_say in its chat.
func (api *API) setGroupSay(ctx context.Context, groupID string, mode project.AssistantMode, words *string) (group.Group, error) {
	stored, err := api.groups.GetGroup(ctx, groupID)
	if err != nil {
		return group.Group{}, err
	}
	if words != nil {
		keeper, ok := api.conversations.(sayKeeper)
		if !ok {
			return group.Group{}, errAssistantModeUnavailable
		}
		if err := keeper.SetSay(ctx, groupID, *words); err != nil {
			return group.Group{}, err
		}
	}
	if mode == "" || mode == stored.AssistantMode {
		return stored, nil
	}
	// The projects that follow it, as they were, to tell which it raises.
	projects, err := api.projects.List(ctx)
	if err != nil {
		return group.Group{}, err
	}
	updated, err := api.groups.SetAssistantMode(ctx, groupID, mode)
	if err != nil {
		return group.Group{}, err
	}
	if marker, ok := api.conversations.(handOverMarker); ok && mode == project.AssistantModeBuilds {
		// Cards dismissed in its chats before no longer stand.
		if err := marker.MarkHandedOver(ctx, groupID); err != nil {
			log.Printf("mark workspace %s handed over: %v", groupID, err)
		}
	}
	for _, member := range projects {
		if member.GroupID != groupID || !member.FollowsGroup() {
			continue
		}
		before := member
		before.GroupAssistantMode = stored.AssistantMode
		after := member
		after.GroupAssistantMode = updated.AssistantMode
		api.raised(ctx, before, after)
	}
	return updated, nil
}
