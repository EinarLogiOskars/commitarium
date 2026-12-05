package database

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/pressly/goose/v3"
)

func newTestProject(t *testing.T, projects *ProjectStore, id string, at time.Time) {
	t.Helper()
	if err := projects.Create(t.Context(), project.Project{
		ID: id, Name: id, RecoveryPolicy: project.RecoveryPolicyApprovalRequired,
		MergePolicy: project.DefaultMergePolicy(), AutonomyPolicy: project.DefaultAutonomyPolicy(),
		DialogueLimits: project.DefaultDialogueLimits(), CreatedAt: at,
	}); err != nil {
		t.Fatalf("create project %s: %v", id, err)
	}
}

// A workspace is created, renamed, listed, holds projects, and when deleted
// leaves its projects in place, moved out.
func TestGroupStoreKeepsWorkspacesAndTheirProjects(t *testing.T) {
	projects := newTestProjectStore(t)
	groups := NewGroupStore(projects.db)
	ctx := t.Context()
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	newTestProject(t, projects, "prj_api", now)
	newTestProject(t, projects, "prj_ui", now.Add(time.Second))

	for i, id := range []string{"grp_shop", "grp_home"} {
		at := now.Add(time.Duration(i) * time.Minute)
		if err := groups.Create(ctx, group.Group{ID: id, Name: "Shop", CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	stored, err := groups.GetByID(ctx, "grp_shop")
	if err != nil || stored.Name != "Shop" || stored.AssistantMode != project.AssistantModeAssists || !stored.CreatedAt.Equal(now) {
		t.Fatalf("stored = %+v err=%v", stored, err)
	}
	if _, err := groups.GetByID(ctx, "grp_missing"); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("missing workspace err = %v", err)
	}
	renamed, err := groups.Rename(ctx, "grp_home", "Home", now.Add(time.Hour))
	if err != nil || renamed.Name != "Home" || !renamed.UpdatedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("renamed = %+v err=%v", renamed, err)
	}
	if _, err := groups.Rename(ctx, "grp_missing", "x", now); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("rename missing err = %v", err)
	}
	listed, err := groups.List(ctx)
	if err != nil || len(listed) != 2 || listed[0].ID != "grp_shop" || listed[1].ID != "grp_home" {
		t.Fatalf("listed = %+v err=%v", listed, err)
	}

	// Moving in, then into another, replaces the membership; out clears it.
	for _, move := range []struct{ project, group string }{
		{"prj_api", "grp_shop"}, {"prj_ui", "grp_shop"}, {"prj_ui", "grp_home"}, {"prj_ui", ""}, {"prj_ui", "grp_shop"},
	} {
		if err := groups.SetProjectGroup(ctx, move.project, move.group); err != nil {
			t.Fatalf("move %s into %q: %v", move.project, move.group, err)
		}
		if got, _ := projects.GetByID(ctx, move.project); got.GroupID != move.group {
			t.Fatalf("%s is in %q, want %q", move.project, got.GroupID, move.group)
		}
	}
	if err := groups.SetProjectGroup(ctx, "prj_api", "grp_missing"); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("move into a missing workspace err = %v", err)
	}
	if err := groups.SetProjectGroup(ctx, "prj_missing", "grp_shop"); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("move a missing project err = %v", err)
	}

	if err := groups.Delete(ctx, "grp_shop"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := groups.Delete(ctx, "grp_shop"); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("delete again err = %v", err)
	}
	all, err := projects.List(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("projects after the delete = %+v err=%v", all, err)
	}
	for _, kept := range all {
		if kept.GroupID != "" {
			t.Fatalf("%s is still in %q", kept.ID, kept.GroupID)
		}
	}
}

// A project that sets no level reads its workspace's with it, and follows a
// change to it; one that set its own keeps it; outside a workspace an unset
// level is Ask first (W3).
func TestAProjectReadsItsWorkspacesLevel(t *testing.T) {
	projects := newTestProjectStore(t)
	groups := NewGroupStore(projects.db)
	ctx := t.Context()
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	newTestProject(t, projects, "prj_api", now)
	newTestProject(t, projects, "prj_ui", now.Add(time.Second))
	if err := groups.Create(ctx, group.Group{ID: "grp_shop", Name: "Shop", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := projects.UpdateAssistantMode(ctx, "prj_ui", project.AssistantModeAssists); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prj_api", "prj_ui"} {
		if err := groups.SetProjectGroup(ctx, id, "grp_shop"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := groups.SetAssistantMode(ctx, "grp_shop", project.AssistantModeBuilds, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := groups.SetAssistantMode(ctx, "grp_missing", project.AssistantModeBuilds, now); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("a missing workspace's say: %v", err)
	}
	api, _ := projects.GetByID(ctx, "prj_api")
	ui, _ := projects.GetByID(ctx, "prj_ui")
	if !api.FollowsGroup() || !api.BuildsEverything() || ui.FollowsGroup() || ui.BuildsEverything() {
		t.Fatalf("api %+v, ui %+v", api, ui)
	}
	listed, err := projects.List(ctx)
	if err != nil || len(listed) != 2 || !listed[0].BuildsEverything() {
		t.Fatalf("listed = %+v err=%v", listed, err)
	}
	if err := groups.SetProjectGroup(ctx, "prj_api", ""); err != nil {
		t.Fatal(err)
	}
	if out, _ := projects.GetByID(ctx, "prj_api"); out.FollowsGroup() || out.Assistant() != project.AssistantModeAssists {
		t.Fatalf("moved out: %+v", out)
	}
}

// The foreign key moves projects out too, for a group deleted by hand.
func TestDeletingAGroupRowMovesItsProjectsOut(t *testing.T) {
	projects := newTestProjectStore(t)
	groups := NewGroupStore(projects.db)
	now := time.Now().UTC()
	newTestProject(t, projects, "prj_api", now)
	if err := groups.Create(t.Context(), group.Group{ID: "grp_shop", Name: "Shop", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := groups.SetProjectGroup(t.Context(), "prj_api", "grp_shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := projects.db.ExecContext(t.Context(), `DELETE FROM groups WHERE id = 'grp_shop'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := projects.GetByID(t.Context(), "prj_api"); got.GroupID != "" {
		t.Fatalf("prj_api is still in %q", got.GroupID)
	}
}

// Migration 00066 keeps every project's say level and lets a project's be
// unset, which reads as Ask first.
func TestGroupsMigrationKeepsSayLevelsAndAllowsUnset(t *testing.T) {
	db, err := OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "coordinator.db"))
	if err != nil {
		t.Fatalf("open SQLite database: %v", err)
	}
	defer db.Close()
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 65); err != nil {
		t.Fatalf("migrate the schema before groups: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for id, mode := range map[string]string{"prj_builds": "builds", "prj_asks": "assists"} {
		if _, err := db.ExecContext(t.Context(), `
			INSERT INTO projects (id, name, recovery_policy, lead_provider, reviewer_provider, assistant_mode, created_at)
			VALUES (?, 'Existing', 'approval_required', 'claude', 'codex', ?, ?)`, id, mode, now); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("apply the groups migration: %v", err)
	}
	projects := NewProjectStore(db)
	for id, mode := range map[string]project.AssistantMode{
		"prj_builds": project.AssistantModeBuilds, "prj_asks": project.AssistantModeAssists,
	} {
		if stored, err := projects.GetByID(t.Context(), id); err != nil || stored.AssistantMode != mode || stored.GroupID != "" {
			t.Fatalf("%s = %+v err=%v, want %q in no workspace", id, stored, err, mode)
		}
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE projects SET assistant_mode = NULL WHERE id = 'prj_builds'`); err != nil {
		t.Fatalf("unset a say level: %v", err)
	}
	stored, err := projects.GetByID(t.Context(), "prj_builds")
	if err != nil || stored.AssistantMode != "" || stored.Assistant() != project.AssistantModeAssists {
		t.Fatalf("unset level = %+v err=%v, want unset reading as Ask first", stored, err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE projects SET assistant_mode = 'advises' WHERE id = 'prj_asks'`); err == nil {
		t.Fatal("the schema takes an unknown say level")
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE projects SET group_id = 'grp_missing' WHERE id = 'prj_asks'`); err == nil {
		t.Fatal("the schema takes a project in a missing workspace")
	}
}
