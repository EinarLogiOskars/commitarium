package httpapi

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/orchestration"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

func (api *API) mergeRunHandler(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	runID := r.PathValue("id")
	merged, _, err := api.realWorkflow.Merge(r.Context(), runID, idempotencyKey)
	if errors.Is(err, validation.ErrRequired) {
		// Validation configured after the work reached the merge gate has no
		// job yet: it gets one, which the host runs by itself.
		if ensurer, ok := api.realWorkflow.(validationJobEnsurer); ok {
			job, _, ensureErr := ensurer.EnsureValidationJob(r.Context(), runID)
			if ensureErr == nil {
				message := "Validation must pass before this can merge. It is running now."
				if job.Status == validation.StatusFailed {
					message = "Validation failed for this revision, so it can't merge. Run it again once the cause is fixed."
				}
				writeError(w, http.StatusConflict, "validation_not_passed", message)
				return
			}
			log.Printf("ensure the validation job of run %q: %v", runID, ensureErr)
		}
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
