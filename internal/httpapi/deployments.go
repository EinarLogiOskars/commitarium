package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// deploymentRequest is what the host reports of a project's deployment: up
// at a commit (live), or failed or stopped.
type deploymentRequest struct {
	CommitID string `json:"commit_id"`
	Live     bool   `json:"live"`
}

// deploymentRecorder keeps the host's reports, so work can wait until other
// work is deployed (ONE_MAYKA_PLAN.md, W6).
type deploymentRecorder interface {
	RecordDeployment(projectID, commitID string, live bool) error
}

// reportDeploymentHandler records what the host reports of a project's
// deployment. It changes nothing on the host.
func (api *API) reportDeploymentHandler(w http.ResponseWriter, r *http.Request) {
	var body deploymentRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	if body.CommitID != "" && !workspace.ValidCommitID(body.CommitID) {
		writeError(w, http.StatusBadRequest, "invalid_commit", "commit_id must be a full commit ID")
		return
	}
	if body.Live && body.CommitID == "" {
		writeError(w, http.StatusBadRequest, "invalid_commit", "a live deployment names its commit")
		return
	}
	projectID := r.PathValue("id")
	if _, err := api.projects.GetByID(r.Context(), projectID); err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		}
		log.Printf("report the deployment of project %q: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	if recorder, ok := api.conversations.(deploymentRecorder); ok {
		if err := recorder.RecordDeployment(projectID, body.CommitID, body.Live); err != nil {
			log.Printf("record the deployment of project %q: %v", projectID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
