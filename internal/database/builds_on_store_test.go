package database

import (
	"slices"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// What a work order builds on is kept, replaced, cleared, listed by
// project, and goes with the work order.
func TestBuildsOnStoreKeepsWhatWorkBuildsOn(t *testing.T) {
	features, projects := newTestFeatureStore(t)
	store := NewBuildsOnStore(features.db)
	ctx := t.Context()
	now := time.Now().UTC()
	newTestProject(t, projects, "prj_notes", now)
	for _, id := range []string{"fea_editor", "fea_markdown"} {
		if err := features.Create(ctx, feature.Feature{
			ID: id, ProjectID: "prj_notes", Title: id, State: feature.StateDraft,
			DialogueLimits: project.DefaultDialogueLimits(), CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	if err := store.SetBuildsOn(ctx, "fea_markdown", []string{"Editor"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetBuildsOn(ctx, "fea_markdown", []string{"fea_editor", "Storage"}); err != nil {
		t.Fatal(err)
	}
	listed, err := store.BuildsOnByProject(ctx, "prj_notes")
	if err != nil || !slices.Equal(listed["fea_markdown"], []string{"fea_editor", "Storage"}) || len(listed) != 1 {
		t.Fatalf("listed = %v err=%v", listed, err)
	}
	if err := store.SetBuildsOn(ctx, "fea_markdown", nil); err != nil {
		t.Fatal(err)
	}
	if listed, _ := store.BuildsOnByProject(ctx, "prj_notes"); len(listed) != 0 {
		t.Fatalf("a cleared list stayed: %v", listed)
	}
	if err := store.SetBuildsOn(ctx, "fea_markdown", []string{"fea_editor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := features.db.ExecContext(ctx, `DELETE FROM features WHERE id = 'fea_markdown'`); err != nil {
		t.Fatal(err)
	}
	if listed, _ := store.BuildsOnByProject(ctx, "prj_notes"); len(listed) != 0 {
		t.Fatalf("a deleted work order's list stayed: %v", listed)
	}
}
