package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

func (service *recordingWorkspaceService) MergedVersions(
	_ context.Context,
	projectID string,
) (workspace.MergedVersions, error) {
	service.projectID = projectID
	return service.mergedVersions, service.err
}

func TestGetMergedVersionsAnswersNewestFirst(t *testing.T) {
	mergedAt := time.Date(2026, time.December, 13, 10, 0, 0, 0, time.UTC)
	newer := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	older := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	service := &recordingWorkspaceService{mergedVersions: workspace.MergedVersions{
		ProjectName: "Simple To-Do",
		Versions: []workspace.MergedVersion{
			{CommitID: newer, Title: "Add search", MergedAt: mergedAt},
			{CommitID: older, Title: "Add login", MergedAt: mergedAt.Add(-time.Hour)},
		},
	}}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/projects/prj_test/merged-versions", nil)
	recorder := httptest.NewRecorder()
	NewWithWorkspaceService(nil, nil, nil, nil, nil, nil, service).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var body mergedVersionsResponse
	if err := json.NewDecoder(recorder.Body).Decode(&body); err != nil {
		t.Fatalf("decode merged versions: %v", err)
	}
	if service.projectID != "prj_test" || body.ProjectName != "Simple To-Do" || len(body.Versions) != 2 ||
		body.Versions[0].Title != "Add search" || body.Versions[1].CommitID != older ||
		!body.Versions[0].MergedAt.Equal(mergedAt) {
		t.Fatalf("unexpected merged versions %+v", body)
	}
}

func TestGetMergedVersionsOfAMissingProject(t *testing.T) {
	service := &recordingWorkspaceService{err: project.ErrNotFound}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/projects/prj_none/merged-versions", nil)
	recorder := httptest.NewRecorder()
	NewWithWorkspaceService(nil, nil, nil, nil, nil, nil, service).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected %d, got %d", http.StatusNotFound, recorder.Code)
	}
}
