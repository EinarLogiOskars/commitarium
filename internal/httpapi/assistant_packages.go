package httpapi

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
)

// applyAnswerPackages answers the system packages a work order's lead asked
// for, as Mayka chose: approve_packages runs the user's own approval (the
// host installs them and resumes the lead), decline_packages the user's own
// rejection (the lead goes on without, told why). Whether it is hers to
// take was judged before (conversations.HardLimit); a card the user
// approves instead runs the same.
func (api *API) applyAnswerPackages(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	ctx := r.Context()
	if api.environments == nil {
		writeError(w, http.StatusServiceUnavailable, "package_requests_unavailable", "package requests cannot be answered here")
		return "", false
	}
	stored, err := api.features.GetByID(ctx, projectID, action.WorkOrderID)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	requests, err := api.environments.ListByProject(ctx, projectID)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return "", false
	}
	// Newest first: the work order's latest request is the one it waits on.
	var request projectenvironment.Request
	for _, candidate := range requests {
		if candidate.FeatureID == stored.ID {
			request = candidate
			break
		}
	}
	packages := strings.Join(request.SystemPackages, ", ")
	approve := action.Type == featureartifact.AssistantApprovePackages
	switch request.Status {
	case projectenvironment.StatusRequested, projectenvironment.StatusFailed:
	case projectenvironment.StatusApproved, projectenvironment.StatusProvisioning:
		if approve {
			return fmt.Sprintf("The packages %s for “%s” are already being installed.", packages, stored.Title), true
		}
		if request.Status == projectenvironment.StatusProvisioning {
			writeError(w, http.StatusConflict, "packages_installing", fmt.Sprintf(
				"the packages for “%s” are being installed now; wait for how it goes", stored.Title))
			return "", false
		}
	default:
		writeError(w, http.StatusConflict, "no_package_request", fmt.Sprintf(
			"“%s” has no package request waiting for an answer", stored.Title))
		return "", false
	}
	if approve {
		if _, _, err := api.environments.Approve(ctx, request.ID); err != nil {
			api.writeEnvironmentError(w, err)
			return "", false
		}
		return fmt.Sprintf("Approved the system packages %s for “%s”. Commitarium installs them, and the work goes on by itself once they are in.",
			packages, stored.Title), true
	}
	by := byUser
	if approvedByAutopilot(ctx) {
		by = byMayka
	}
	_, resumeErr, err := api.rejectEnvironmentRequest(ctx, request.ID, action.Reason, by)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return "", false
	}
	result := fmt.Sprintf("Declined the system packages %s for “%s”. The work goes on without them.", packages, stored.Title)
	if resumeErr != nil {
		// Declined all the same: she continues the lead from her state.
		log.Printf("resume run after Mayka declined packages %q: %v", request.ID, resumeErr)
		result = fmt.Sprintf("Declined the system packages %s for “%s”, but its lead could not be resumed yet: continue it.",
			packages, stored.Title)
	}
	return result, true
}

// settlePassedPackages declines the packages a run still waited for when
// it was recovered past them, so a request nobody will answer does not
// stay open, out of everyone's sight: the run no longer waits for it.
func (api *API) settlePassedPackages(ctx context.Context, projectID string, run execution.Run) {
	if api.environments == nil || !execution.AwaitsEnvironment(run.Reason) {
		return
	}
	requests, err := api.environments.ListByProject(ctx, projectID)
	if err != nil {
		log.Printf("read the package requests of run %q: %v", run.ID, err)
		return
	}
	for _, request := range requests {
		if request.RunID != run.ID || request.Status != projectenvironment.StatusRequested {
			continue
		}
		if _, _, err := api.environments.Reject(ctx, request.ID, "The work went on without these packages."); err != nil {
			log.Printf("settle package request %q: %v", request.ID, err)
		}
	}
}
