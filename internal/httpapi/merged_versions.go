package httpapi

import (
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

type mergedVersionsResponse struct {
	ProjectName string                  `json:"project_name"`
	Versions    []mergedVersionResponse `json:"versions"`
}

type mergedVersionResponse struct {
	CommitID string    `json:"commit_id"`
	Title    string    `json:"title"`
	MergedAt time.Time `json:"merged_at"`
}

// getMergedVersionsHandler answers the versions a deployment can be set to:
// each completed work order's merge commit, newest first.
func (api *API) getMergedVersionsHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	merged, err := api.workspaces.MergedVersions(r.Context(), projectID)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		}
		log.Printf("get merged versions for %q: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	versions := make([]mergedVersionResponse, 0, len(merged.Versions))
	for _, version := range merged.Versions {
		versions = append(versions, mergedVersionResponse{
			CommitID: version.CommitID, Title: version.Title, MergedAt: version.MergedAt,
		})
	}
	writeJSON(w, http.StatusOK, mergedVersionsResponse{
		ProjectName: merged.ProjectName, Versions: versions,
	}, "merged versions")
}
