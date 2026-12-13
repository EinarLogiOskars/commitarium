package httpapi

import (
	"net/http"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
)

// The host follows the projects by comparing what it reads here with what
// it read last (THIN_CLIENT_PLAN.md, T2): work that merged reaches the real
// app on this computer, and a session's preview goes once the session
// merges or is discarded. No app needs to be open. Only the owner token
// reaches this route, as every route but a turn's and a run's.

// hostProject is what the host needs of one project.
type hostProject struct {
	ID string `json:"id"`
	// LastMergedAt is when its newest completed work order or session
	// merged, if any did.
	LastMergedAt *time.Time `json:"last_merged_at,omitempty"`
	// OpenSessions are its sessions that have neither merged nor been
	// discarded.
	OpenSessions []string `json:"open_sessions"`
}

func (api *API) hostProjectsHandler(w http.ResponseWriter, r *http.Request) {
	projects, err := api.projects.List(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "projects_unavailable", "projects are unavailable")
		return
	}
	answer := make([]hostProject, 0, len(projects))
	for _, project := range projects {
		features, err := api.features.List(r.Context(), project.ID)
		if err != nil {
			// A partial list would read as sessions that closed.
			writeError(w, http.StatusServiceUnavailable, "work_unavailable", "work orders are unavailable")
			return
		}
		answer = append(answer, hostProjectOf(project.ID, features))
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": answer}, "host projects")
}

func hostProjectOf(projectID string, features []feature.Feature) hostProject {
	answer := hostProject{ID: projectID, OpenSessions: []string{}}
	for _, work := range features {
		switch {
		case work.State == feature.StateCompleted:
			if answer.LastMergedAt == nil || work.UpdatedAt.After(*answer.LastMergedAt) {
				merged := work.UpdatedAt.UTC()
				answer.LastMergedAt = &merged
			}
		case work.Kind == feature.KindSession && work.State != feature.StateCancelled:
			answer.OpenSessions = append(answer.OpenSessions, work.ID)
		}
	}
	return answer
}
