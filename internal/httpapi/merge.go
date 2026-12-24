package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/orchestration"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

const validationRunning = "Validation must pass before this can merge. It is running now."

// mergeRun merges a run at its merge gate, for the user's Merge or Mayka's.
// Validation configured after the work reached the gate has no job yet: it
// gets one, which the host runs by itself, and waits says so in plain words.
func (api *API) mergeRun(ctx context.Context, runID, idempotencyKey string) (merged execution.Run, waits string, err error) {
	merged, _, err = api.realWorkflow.Merge(ctx, runID, idempotencyKey)
	if errors.Is(err, validation.ErrRequired) {
		if ensurer, ok := api.realWorkflow.(validationJobEnsurer); ok {
			job, _, ensureErr := ensurer.EnsureValidationJob(ctx, runID)
			if ensureErr == nil {
				if job.Status == validation.StatusFailed {
					return merged, "Validation failed for this revision, so it can't merge. Run it again once the cause is fixed.", err
				}
				return merged, validationRunning, err
			}
			log.Printf("ensure the validation job of run %q: %v", runID, ensureErr)
		}
	}
	return merged, "", err
}

// applyMergeWorkOrder merges a work order for Mayka, as the user's Merge
// does, and says in plain words when it cannot merge yet.
func (api *API) applyMergeWorkOrder(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	ctx := r.Context()
	stored, err := api.features.GetByID(ctx, projectID, action.WorkOrderID)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	refuse := func(why string) (string, bool) {
		writeError(w, http.StatusConflict, "merge_not_ready", fmt.Sprintf("“%s” %s", stored.Title, why))
		return "", false
	}
	runs, err := api.execution.RunsForFeature(ctx, stored.ID)
	if err != nil || len(runs) == 0 {
		return refuse("has no work to merge yet.")
	}
	latest := execution.NewestRun(runs)
	if latest.Status != execution.RunStatusWaitingForUser || latest.WaitKind != execution.RunWaitKindMergeGate {
		return refuse("is not waiting to be merged: its work is not approved by both agents yet.")
	}
	merged, waits, err := api.mergeRun(ctx, latest.ID, "assistant-"+action.ID)
	// The user's word holds for this work order until it is merged: through
	// a check that still runs, and an update onto main, after which it
	// merges by itself as work under Build everything does.
	holds := func() {
		store, ok := api.execution.(interface {
			SetRunMergePolicy(context.Context, string, project.MergePolicy) error
		})
		if !ok {
			return
		}
		if err := store.SetRunMergePolicy(ctx, latest.ID, project.MergePolicyAutoAfterGates); err != nil {
			log.Printf("keep the word to merge run %q: %v", latest.ID, err)
		}
	}
	switch {
	case waits == validationRunning:
		holds()
		return fmt.Sprintf("“%s” merges by itself once its validation passes; it is running now.", stored.Title), true
	case waits != "":
		return refuse("cannot merge yet. " + waits)
	case errors.Is(err, orchestration.ErrRunControlNotAllowed):
		return refuse("is paused; it merges once it is resumed.")
	case err != nil:
		log.Printf("merge run %q for Mayka: %v", latest.ID, err)
		return refuse("could not be merged right now: its checks have not all passed for the approved revision.")
	case merged.Status == execution.RunStatusRunning:
		holds()
		// Main moved past it: the lead brings main in first, and the
		// updated work goes through its checks again (ADR-025).
		return fmt.Sprintf("“%s” is being brought up to date with main first; it merges after its checks pass again.", stored.Title), true
	}
	return fmt.Sprintf("Merged “%s”.", stored.Title), true
}

func (api *API) mergeRunHandler(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	runID := r.PathValue("id")
	merged, waits, err := api.mergeRun(r.Context(), runID, idempotencyKey)
	if waits != "" {
		writeError(w, http.StatusConflict, "validation_not_passed", waits)
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, execution.ErrNotFound):
			writeError(w, http.StatusNotFound, "run_not_found", "run not found")
		case errors.Is(err, orchestration.ErrRunControlNotAllowed):
			writeError(w, http.StatusConflict, "run_paused", "resume the run before merging")
		case errors.Is(err, orchestration.ErrImplementationNotAllowed),
			errors.Is(err, validation.ErrRequired),
			errors.Is(err, orchestration.ErrPreviewCheckRequired),
			errors.Is(err, workspace.ErrFeatureNotReadyToMerge),
			errors.Is(err, workspace.ErrConflict),
			errors.Is(err, workspace.ErrBranchConflict),
			errors.Is(err, workspace.ErrCheckoutConflict),
			errors.Is(err, workspace.ErrPullRequestConflict),
			errors.Is(err, feature.ErrInvalidTransition):
			writeError(w, http.StatusConflict, "merge_not_ready", "merge requires the unchanged Forgejo pull request, the exact commit approved by both agents, passing isolated validation when configured, and a passing preview check for a preview setup")
		case errors.Is(err, workspace.ErrCheckoutUnavailable),
			errors.Is(err, project.ErrForgejoUnavailable):
			writeError(w, http.StatusServiceUnavailable, "merge_unavailable", "the approved Forgejo revision cannot be merged right now")
		default:
			log.Printf("merge run %q: %v", runID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	api.writeRun(w, r, http.StatusOK, merged)
}
