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
	// Only the request the work order's run waits on now is answered: an
	// older one, or one of a run that has moved on, is nobody's to approve.
	var request projectenvironment.Request
	if runs, err := api.execution.RunsForFeature(ctx, stored.ID); err != nil {
		writeConversationError(w, err)
		return "", false
	} else if latest := execution.NewestRun(runs); len(runs) > 0 &&
		latest.Status == execution.RunStatusWaitingForUser && execution.AwaitsEnvironment(latest.Reason) {
		requests, err := api.environments.ListByProject(ctx, projectID)
		if err != nil {
			api.writeEnvironmentError(w, err)
			return "", false
		}
		// Newest first: the run's latest request is the one it waits on.
		for _, candidate := range requests {
			if candidate.RunID == latest.ID {
				request = candidate
				break
			}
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
		if request.Status == projectenvironment.StatusFailed && approvedByAutopilot(ctx) && !action.Asked {
			// One more try is hers; a second failure is not passing, and
			// every try rebuilds the agents' images and tells the user.
			if counter, ok := api.conversations.(packageRetryCounter); ok && !counter.RetryPackages(ctx, projectID, request.ID) {
				writeError(w, http.StatusConflict, "left_for_user", fmt.Sprintf(
					"it waits for the user's approval: installing %s for “%s” failed again after one more try, so the next try is yours to approve.",
					packages, stored.Title))
				return "", false
			}
		}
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

// packageRetryCounter bounds Mayka's own tries at a failed install.
type packageRetryCounter interface {
	// RetryPackages counts one more try of hers at a request whose install
	// failed, and reports whether she still had one.
	RetryPackages(ctx context.Context, projectID, requestID string) bool
}

// passedPackages is what a request nobody answered is declined with once
// its work went on, so it does not stay open, out of everyone's sight.
const passedPackages = "The work went on without these packages."

// settlePassedPackages declines the packages a run still waited for when
// it was recovered past them: the run no longer waits for the request.
func (api *API) settlePassedPackages(ctx context.Context, projectID string, run execution.Run) {
	if !execution.AwaitsEnvironment(run.Reason) {
		return
	}
	api.declineUnanswered(ctx, projectID, func(request projectenvironment.Request) bool { return request.RunID == run.ID })
}

// settleContinuedPackages is settlePassedPackages for the user's own
// Continue, which knows the run but not its project.
func (api *API) settleContinuedPackages(ctx context.Context, run execution.Run) {
	if api.environments == nil || api.projects == nil ||
		(run.Status == execution.RunStatusWaitingForUser && execution.AwaitsEnvironment(run.Reason)) {
		// It waits for them still.
		return
	}
	projects, err := api.projects.List(ctx)
	if err != nil {
		log.Printf("read the projects for the package requests of run %q: %v", run.ID, err)
		return
	}
	for _, stored := range projects {
		api.declineUnanswered(ctx, stored.ID, func(request projectenvironment.Request) bool { return request.RunID == run.ID })
	}
}

// settleResetPackages declines what a work order's runs still asked for
// when it went back to Ready or was closed: those runs are over.
func (api *API) settleResetPackages(ctx context.Context, projectID, featureID string) {
	api.declineUnanswered(ctx, projectID, func(request projectenvironment.Request) bool { return request.FeatureID == featureID })
}

// declineUnanswered declines the project's requests that still wait for an
// answer and that passed picks.
func (api *API) declineUnanswered(ctx context.Context, projectID string, passed func(projectenvironment.Request) bool) {
	if api.environments == nil {
		return
	}
	requests, err := api.environments.ListByProject(ctx, projectID)
	if err != nil {
		log.Printf("read the package requests of project %q: %v", projectID, err)
		return
	}
	for _, request := range requests {
		if request.Status != projectenvironment.StatusRequested || !passed(request) {
			continue
		}
		if _, _, err := api.environments.Reject(ctx, request.ID, passedPackages); err != nil {
			log.Printf("settle package request %q: %v", request.ID, err)
		}
	}
}
