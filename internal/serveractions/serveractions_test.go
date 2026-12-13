package serveractions

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "server-actions.json"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// A card has one job, claimed once, and only the run that claimed it
// reports how it went.
func TestAJobIsClaimedOnce(t *testing.T) {
	store := newStore(t)
	now := time.Now()
	added := store.Added()
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); err != nil {
		t.Fatal(err)
	}
	select {
	case <-added:
	default:
		t.Fatal("adding a job did not wake a waiting host")
	}
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second job for the card: %v", err)
	}
	if _, err := store.Claim("act_1", "run-a", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim("act_1", "run-b", now); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second claim: %v", err)
	}
	if _, err := store.Finish("act_1", "run-b", Result{Outcome: "x"}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("another run reported it: %v", err)
	}
	job, err := store.Finish("act_1", "run-a", Result{Outcome: "Deployed."}, now)
	if err != nil || job.Status != Done || !job.Result.FromHost {
		t.Fatalf("finished = %+v, %v", job, err)
	}
	if _, err := store.Finish("act_1", "", Result{Outcome: "late"}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("a done job ended again: %v", err)
	}
	if err := store.Remove("act_1"); err != nil {
		t.Fatal(err)
	}
	if jobs, err := store.List(); err != nil || len(jobs) != 0 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); err != nil {
		t.Fatalf("a card approved again after its job ended: %v", err)
	}
}
