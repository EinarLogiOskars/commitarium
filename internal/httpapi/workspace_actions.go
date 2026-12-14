package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/group"
)

// Mayka's workspace cards (WORKSPACE_ACTIONS_PLAN.md): she creates a
// workspace, moves projects in and out, and deletes one, each once the user
// approves it. They act through the workspace routes, as the user's own
// changes do, so a project joining a workspace that builds everything is
// handed to her the same way.

// projectChat reports whether a scope is one project's chats.
func projectChat(scope string) bool {
	return scope != conversations.TopLevel && !conversations.IsGroup(scope)
}

// newProjectGroup is the workspace a new app or project joins: a workspace
// chat's own, or the workspace of the project whose chat made it; "" at
// the top level.
func (api *API) newProjectGroup(ctx context.Context, scope string) (string, error) {
	if conversations.IsGroup(scope) {
		return scope, nil
	}
	if !projectChat(scope) {
		return "", nil
	}
	own, err := api.projects.GetByID(ctx, scope)
	if err != nil {
		return "", err
	}
	return own.GroupID, nil
}

// projectNames are the projects' names, for a card's result.
func (api *API) projectNames(ctx context.Context, ids []string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		name := id
		if stored, err := api.projects.GetByID(ctx, id); err == nil {
			name = "“" + stored.Name + "”"
		}
		names = append(names, name)
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// moveProjects moves each project into groupID, or out when it is empty,
// through the workspace routes. It answers how many moved before one failed.
func (api *API) moveProjects(ctx context.Context, ids []string, groupID string) (int, error) {
	for index, id := range ids {
		path := "/api/v1/projects/" + url.PathEscape(id) + "/group"
		var err error
		if groupID == "" {
			err = api.callOwn(ctx, http.MethodDelete, path, "", nil, nil)
		} else {
			err = api.callOwn(ctx, http.MethodPut, path, "", projectGroupRequest{GroupID: groupID}, nil)
		}
		if err != nil {
			return index, err
		}
	}
	return len(ids), nil
}

// applyCreateWorkspace creates the workspace and moves its projects in. A
// project that could not move is named on the card rather than failing it,
// as the workspace exists by then.
func (api *API) applyCreateWorkspace(w http.ResponseWriter, r *http.Request, action conversations.Action) (string, string, bool) {
	if api.groups == nil {
		writeError(w, http.StatusServiceUnavailable, "workspaces_unavailable", "workspaces are not available")
		return "", "", false
	}
	created, err := api.groups.CreateGroup(r.Context(), action.Title)
	if err != nil {
		writeGroupError(w, err, "create workspace")
		return "", "", false
	}
	result := fmt.Sprintf("Created the workspace “%s”.", created.Name)
	moved, err := api.moveProjects(r.Context(), action.ProjectIDs, created.ID)
	if moved > 0 {
		result = fmt.Sprintf("Created the workspace “%s” with %s.", created.Name, api.projectNames(r.Context(), action.ProjectIDs[:moved]))
	}
	if err != nil {
		result += fmt.Sprintf(" %s could not move into it: %v", api.projectNames(r.Context(), action.ProjectIDs[moved:moved+1]), err)
	}
	return result, created.ID, true
}

// applyMoveProject moves the card's projects into its workspace, or out.
func (api *API) applyMoveProject(w http.ResponseWriter, r *http.Request, action conversations.Action) (string, bool) {
	into := ""
	if action.WorkspaceID != "" {
		if api.groups == nil {
			writeError(w, http.StatusServiceUnavailable, "workspaces_unavailable", "workspaces are not available")
			return "", false
		}
		target, err := api.groups.GetGroup(r.Context(), action.WorkspaceID)
		if err != nil {
			writeGroupError(w, err, "read workspace "+action.WorkspaceID)
			return "", false
		}
		into = target.Name
	}
	names := api.projectNames(r.Context(), action.ProjectIDs)
	moved, err := api.moveProjects(r.Context(), action.ProjectIDs, action.WorkspaceID)
	if err != nil && moved == 0 {
		writeError(w, http.StatusBadGateway, "project_not_moved", fmt.Sprintf("%s could not move: %v", names, err))
		return "", false
	}
	done := api.projectNames(r.Context(), action.ProjectIDs[:moved])
	result := fmt.Sprintf("Moved %s out of its workspace.", done)
	if moved > 1 {
		result = fmt.Sprintf("Moved %s out of their workspaces.", done)
	}
	if into != "" {
		result = fmt.Sprintf("Moved %s into “%s”.", done, into)
	}
	if err != nil {
		result += fmt.Sprintf(" %s could not move: %v", api.projectNames(r.Context(), action.ProjectIDs[moved:moved+1]), err)
	}
	return result, true
}

// deletedWorkspace answers a workspace card that deleted the workspace its
// own chat was in: the chat went with it, so there is no conversation to
// answer, and the app leaves the workspace.
type deletedWorkspace struct {
	DeletedWorkspace string `json:"deleted_workspace"`
	Result           string `json:"result"`
}

// applyDeleteWorkspace deletes the card's workspace; its projects stay,
// moved out. From the workspace's own chat the card goes with its chats, so
// it answers deletedWorkspace itself and reports done (true) with no result
// to record.
func (api *API) applyDeleteWorkspace(w http.ResponseWriter, r *http.Request, scope string, action conversations.Action) (result string, answered, ok bool) {
	if api.groups == nil {
		writeError(w, http.StatusServiceUnavailable, "workspaces_unavailable", "workspaces are not available")
		return "", false, false
	}
	target, err := api.groups.GetGroup(r.Context(), action.WorkspaceID)
	if err != nil {
		writeGroupError(w, err, "read workspace "+action.WorkspaceID)
		return "", false, false
	}
	result = fmt.Sprintf("Deleted the workspace “%s”. Its projects stay, out of any workspace.", target.Name)
	own := scope == action.WorkspaceID
	if !own {
		if err := api.groups.DeleteGroup(r.Context(), action.WorkspaceID); err != nil {
			writeGroupError(w, err, "delete workspace "+action.WorkspaceID)
			return "", false, false
		}
		return result, false, true
	}
	// Its own chat is idle while the user approves it; DeleteGroup refuses
	// while any of its chats is working.
	if err := api.groups.DeleteGroup(r.Context(), action.WorkspaceID); err != nil {
		if errors.Is(err, group.ErrBusy) {
			writeError(w, http.StatusConflict, "assistant_busy",
				"Mayka is still answering in one of the workspace's chats; delete it once she is done")
			return "", false, false
		}
		writeGroupError(w, err, "delete workspace "+action.WorkspaceID)
		return "", false, false
	}
	writeJSON(w, http.StatusOK, deletedWorkspace{DeletedWorkspace: action.WorkspaceID, Result: result}, "deleted workspace")
	return result, true, true
}

// followIntoWorkspace moves the top-level chat that created a workspace
// into it, as a chat moves into the app it created. A chat that cannot move
// stays where it is, with the card applied: the workspace exists either way.
func (api *API) followIntoWorkspace(ctx context.Context, action conversations.Action, groupID string) (conversations.Conversation, bool) {
	mover, ok := api.conversations.(chatMover)
	if !ok || action.Chat == "" {
		return conversations.Conversation{}, false
	}
	moved, err := mover.MoveChat(conversations.InChat(ctx, ""), conversations.TopLevel, action.Chat, groupID)
	if err != nil {
		return conversations.Conversation{}, false
	}
	return moved, true
}
