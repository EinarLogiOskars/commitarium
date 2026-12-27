package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/group"
)

// sayKeeper keeps Mayka's own words in a project's say (ADR-041).
type sayKeeper interface {
	SetSay(ctx context.Context, scope, words string) error
}

// applySetSay records how the user likes Mayka to work in a project, as
// they told her, in her own words, kept with the project's chats (ADR-044:
// the say has no level). From a workspace's chat naming no project
// (projectID is the workspace), it sets the workspace's say.
func (api *API) applySetSay(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	if action.Words == "" {
		// A card from when the say had a level: there is none to set.
		return "Noted. Mayka finishes what you ask her for, and asks about her own ideas.", true
	}
	if conversations.IsGroup(projectID) {
		if api.groups == nil {
			writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the workspace's say cannot be kept")
			return "", false
		}
		if _, err := api.setGroupSay(r.Context(), projectID, &action.Words); err != nil {
			switch {
			case errors.Is(err, errSayUnavailable):
				writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the workspace's say cannot be kept")
			case errors.Is(err, group.ErrNotFound):
				writeError(w, http.StatusNotFound, "group_not_found", "workspace not found")
			default:
				writeConversationError(w, err)
			}
			return "", false
		}
		return "Noted: " + action.Words, true
	}
	keeper, ok := api.conversations.(sayKeeper)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the say cannot be kept")
		return "", false
	}
	if err := keeper.SetSay(r.Context(), projectID, action.Words); err != nil {
		writeConversationError(w, err)
		return "", false
	}
	return "Noted: " + action.Words, true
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
