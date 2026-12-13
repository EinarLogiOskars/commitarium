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
	// Name is what the user calls it, for the address its app is offered.
	Name string `json:"name"`
	// LastMergedAt is when its newest completed work order or session
	// merged, if any did.
	LastMergedAt *time.Time `json:"last_merged_at,omitempty"`
	// OpenSessions are its sessions that have neither merged nor been
	// discarded.
	OpenSessions []string `json:"open_sessions"`
	// PreviewWork is its newest work setting the preview up, if any: once
	// it merges, the host starts the preview (ADR-028).
	PreviewWork *hostPreviewWork `json:"preview_work,omitempty"`
}

type hostPreviewWork struct {
	ID    string        `json:"id"`
	State feature.State `json:"state"`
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
		shown := hostProjectOf(project.ID, features)
		shown.Name = project.Name
		answer = append(answer, shown)
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": answer}, "host projects")
}

func hostProjectOf(projectID string, features []feature.Feature) hostProject {
	answer := hostProject{ID: projectID, OpenSessions: []string{}}
	var newestSetup *feature.Feature
	for index, work := range features {
		if (work.Background || work.PreviewCheck) && (newestSetup == nil || work.CreatedAt.After(newestSetup.CreatedAt)) {
			newestSetup = &features[index]
		}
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
	if newestSetup != nil {
		answer.PreviewWork = &hostPreviewWork{ID: newestSetup.ID, State: newestSetup.State}
	}
	return answer
}
