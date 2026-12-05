package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// sayKeeper keeps Mayka's own words in a project's say (ADR-041).
type sayKeeper interface {
	SetSay(ctx context.Context, scope, words string) error
}

// applySetSay records how much Mayka does in a project, as the user told
// her: the level goes through the same path as the Project settings
// switcher, and her words are kept with the project's chats. From a
// workspace's chat naming no project (projectID is the workspace), it sets
// the workspace's say, as its settings do.
func (api *API) applySetSay(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	ctx := r.Context()
	if conversations.IsGroup(projectID) {
		return api.applyGroupSay(w, r, projectID, action)
	}
	result := "Noted how much Mayka does here."
	if action.Level != "" {
		mode := project.AssistantModeAssists
		result = "Mayka asks first here."
		if action.Level == featureartifact.SayBuildEverything {
			mode, result = project.AssistantModeBuilds, "Mayka builds everything here."
		}
		if _, err := api.setAssistantMode(ctx, projectID, mode); err != nil {
			switch {
			case errors.Is(err, errAssistantModeUnavailable):
				writeError(w, http.StatusServiceUnavailable, "assistant_mode_unavailable", err.Error())
			case errors.Is(err, project.ErrNotFound):
				writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			default:
				writeConversationError(w, err)
			}
			return "", false
		}
	}
	if action.Words != "" {
		keeper, ok := api.conversations.(sayKeeper)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the say cannot be kept")
			return "", false
		}
		if err := keeper.SetSay(ctx, projectID, action.Words); err != nil {
			writeConversationError(w, err)
			return "", false
		}
		if action.Level != "" {
			result += " Her words: " + action.Words
		} else {
			result = "Noted: " + action.Words
		}
	}
	return result, true
}

// applyGroupSay sets a workspace's say from her set_say in its chat.
func (api *API) applyGroupSay(
	w http.ResponseWriter, r *http.Request, groupID string, action conversations.Action,
) (string, bool) {
	if api.groups == nil {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the workspace's say cannot be kept")
		return "", false
	}
	mode, result := project.AssistantMode(""), "Noted how much Mayka does in this workspace."
	switch action.Level {
	case featureartifact.SayBuildEverything:
		mode, result = project.AssistantModeBuilds, "Mayka builds everything in this workspace."
	case featureartifact.SayAskFirst:
		mode, result = project.AssistantModeAssists, "Mayka asks first in this workspace."
	}
	var words *string
	if action.Words != "" {
		words = &action.Words
		if mode != "" {
			result += " Her words: " + action.Words
		} else {
			result = "Noted: " + action.Words
		}
	}
	if _, err := api.setGroupSay(r.Context(), groupID, mode, words); err != nil {
		switch {
		case errors.Is(err, errAssistantModeUnavailable):
			writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the workspace's say cannot be kept")
		case errors.Is(err, group.ErrNotFound):
			writeError(w, http.StatusNotFound, "group_not_found", "workspace not found")
		default:
			writeConversationError(w, err)
		}
		return "", false
	}
	return result, true
}

// goalDropper drops an item the user said to skip from their autopilot goal
// (ADR-041).
type goalDropper interface {
	DropGoalItem(ctx context.Context, scope, itemID, reason string) (string, error)
}

// applyDropGoalItem drops a vision item from the goal the user handed Mayka,
// so it can finish without it.
func (api *API) applyDropGoalItem(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	dropper, ok := api.conversations.(goalDropper)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the goal cannot be changed")
		return "", false
	}
	result, err := dropper.DropGoalItem(r.Context(), projectID, action.VisionItemID, action.Reason)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	return result, true
}
