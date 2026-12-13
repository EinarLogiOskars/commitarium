package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// byFeatureStore answers each feature's own workspace.
type byFeatureStore struct {
	memoryStore
	byFeature map[string]Workspace
}

func (store *byFeatureStore) GetByFeatureID(_ context.Context, featureID string) (Workspace, error) {
	stored, found := store.byFeature[featureID]
	if !found {
		return Workspace{}, ErrNotFound
	}
	return stored, nil
}

func TestMergedVersionsAreNewestFirstAndEachCommitOnce(t *testing.T) {
	now := time.Date(2026, time.December, 13, 10, 0, 0, 0, time.UTC)
	merged := func(featureID, commit string, at time.Duration) Workspace {
		stored := testWorkspace(now)
		stored.FeatureID = featureID
		mergedAt := now.Add(at)
		stored.MergeCommitID = commitOf(commit)
		stored.MergedAt = &mergedAt
		return stored
	}
	completed := func(id, title string) feature.Feature {
		return feature.Feature{ID: id, ProjectID: "prj_test", Title: title, State: feature.StateCompleted}
	}
	store := &byFeatureStore{byFeature: map[string]Workspace{
		"fea_one":   merged("fea_one", "a", time.Minute),
		"fea_two":   merged("fea_two", "b", 3*time.Minute),
		"fea_empty": merged("fea_empty", "a", 5*time.Minute), // nothing merged: one's commit
		"fea_open":  testWorkspace(now),
	}}
	service := NewService(
		store,
		fixedFeatureFinder{listed: []feature.Feature{
			completed("fea_one", "Add login"),
			completed("fea_empty", "Nothing to do"),
			completed("fea_two", "Add search"),
			completed("fea_gone", "No workspace"),
			{ID: "fea_open", ProjectID: "prj_test", Title: "Still going", State: feature.StateImplementing},
		}},
		fixedProjectFinder{stored: project.Project{ID: "prj_test", Name: "Simple To-Do"}},
		&recordingBranches{},
	)

	got, err := service.MergedVersions(t.Context(), "prj_test")
	if err != nil {
		t.Fatalf("merged versions: %v", err)
	}
	if got.ProjectName != "Simple To-Do" {
		t.Fatalf("project name %q", got.ProjectName)
	}
	want := []MergedVersion{
		{CommitID: commitOf("b"), Title: "Add search", MergedAt: now.Add(3 * time.Minute)},
		{CommitID: commitOf("a"), Title: "Add login", MergedAt: now.Add(time.Minute)},
	}
	if len(got.Versions) != len(want) {
		t.Fatalf("versions %+v, want %+v", got.Versions, want)
	}
	for index := range want {
		if got.Versions[index] != want[index] {
			t.Fatalf("version %d is %+v, want %+v", index, got.Versions[index], want[index])
		}
	}
}

func TestMergedVersionsOfAMissingProject(t *testing.T) {
	service := NewService(
		&memoryStore{},
		fixedFeatureFinder{},
		fixedProjectFinder{err: project.ErrNotFound},
		&recordingBranches{},
	)
	if _, err := service.MergedVersions(t.Context(), "prj_none"); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("expected project not found, got %v", err)
	}
}
