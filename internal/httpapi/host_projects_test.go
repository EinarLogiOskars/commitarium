package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// The host reads when work last merged and which sessions are open.
func TestHostProjectsSaysWhatMergedAndWhichSessionsAreOpen(t *testing.T) {
	early := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	projects := &recordingProjectService{listResult: []project.Project{{ID: "prj_one", Name: "One"}}}
	features := &recordingFeatureService{listResult: []feature.Feature{
		{ID: "fea_merged", Kind: feature.KindWorkOrder, State: feature.StateCompleted, UpdatedAt: early},
		{ID: "fea_session_merged", Kind: feature.KindSession, State: feature.StateCompleted, UpdatedAt: late},
		{ID: "fea_open", Kind: feature.KindSession, State: feature.StateImplementing, UpdatedAt: late.Add(time.Hour)},
		{ID: "fea_discarded", Kind: feature.KindSession, State: feature.StateCancelled},
		{ID: "fea_running", Kind: feature.KindWorkOrder, State: feature.StateImplementing},
	}}
	recorder := httptest.NewRecorder()
	New(projects, features, nil, nil, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/host/projects", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		Projects []struct {
			ID           string     `json:"id"`
			Name         string     `json:"name"`
			LastMergedAt *time.Time `json:"last_merged_at"`
			OpenSessions []string   `json:"open_sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Projects) != 1 {
		t.Fatalf("projects = %+v", answer.Projects)
	}
	got := answer.Projects[0]
	if got.ID != "prj_one" || got.Name != "One" || got.LastMergedAt == nil || !got.LastMergedAt.Equal(late) {
		t.Fatalf("project = %+v", got)
	}
	if len(got.OpenSessions) != 1 || got.OpenSessions[0] != "fea_open" {
		t.Fatalf("open sessions = %v", got.OpenSessions)
	}
}

// The newest work setting the preview up is named with its state.
func TestHostProjectNamesTheNewestPreviewWork(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	got := hostProjectOf("prj_one", []feature.Feature{
		{ID: "fea_setup", Background: true, State: feature.StateCompleted, CreatedAt: at},
		{ID: "fea_fix", Background: true, PreviewCheck: true, State: feature.StateImplementing, CreatedAt: at.Add(time.Hour)},
		{ID: "fea_user", State: feature.StateImplementing, CreatedAt: at.Add(2 * time.Hour)},
	})
	if got.PreviewWork == nil || got.PreviewWork.ID != "fea_fix" || got.PreviewWork.State != feature.StateImplementing {
		t.Fatalf("preview work = %+v", got.PreviewWork)
	}
}

// A project with nothing merged and no sessions answers an empty list, not
// null, so the host reads every session as closed.
func TestHostProjectWithNothingMerged(t *testing.T) {
	got := hostProjectOf("prj_new", nil)
	if got.LastMergedAt != nil || got.OpenSessions == nil || len(got.OpenSessions) != 0 {
		t.Fatalf("project = %+v", got)
	}
}
