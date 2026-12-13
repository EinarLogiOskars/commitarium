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
	if err := store.Remove("act_1", true, now); err != nil {
		t.Fatal(err)
	}
	if jobs, err := store.List(); err != nil || len(jobs) != 0 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("a finished card was queued again: %v", err)
	}
	// Forgotten after a week.
	if err := store.Add(Job{ID: "act_2", Scope: "prj_a", Type: "deploy_app"}, now.Add(KeepFinished+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if known, err := store.Known("act_1"); err != nil || known {
		t.Fatalf("a card finished a week ago is still known: %v, %v", known, err)
	}
}

// A finished job is queued again once, only while it is still done.
func TestRequeueActsOnlyOnADoneJob(t *testing.T) {
	store := newStore(t)
	now := time.Now().UTC()
	if err := store.Add(Job{ID: "forget:prj_a", Type: "forget_project"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Requeue("forget:prj_a", now, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("a pending job was queued again: %v", err)
	}
	if _, err := store.Claim("forget:prj_a", "run-a", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Finish("forget:prj_a", "run-a", Result{Outcome: "Docker is down.", Failed: true}, now); err != nil {
		t.Fatal(err)
	}
	due := now.Add(time.Minute)
	job, err := store.Requeue("forget:prj_a", due, now)
	if err != nil || job.Status != Pending || job.Attempts != 1 || job.HostRun != "" || job.Result != nil ||
		job.NotBefore == nil || !job.NotBefore.Equal(due) {
		t.Fatalf("queued again = %+v, %v", job, err)
	}
	if _, err := store.Requeue("forget:prj_a", due, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued twice: %v", err)
	}
	if _, err := store.Requeue("forget:prj_gone", due, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown job: %v", err)
	}
}

// A card handed back to the user may be queued again once they approve it.
func TestAHandedBackCardMayBeQueuedAgain(t *testing.T) {
	store := newStore(t)
	now := time.Now()
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim("act_1", "run-a", now); err != nil {
		t.Fatal(err)
	}
	if err := store.Beat("act_1", "run-b", now); !errors.Is(err, ErrConflict) {
		t.Fatalf("another run kept it alive: %v", err)
	}
	later := now.Add(time.Minute)
	if err := store.Beat("act_1", "run-a", later); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := store.List(); !jobs[0].UpdatedAt.Equal(later.UTC()) {
		t.Fatalf("the heartbeat was not kept: %+v", jobs[0])
	}
	if _, err := store.Finish("act_1", "run-a", Result{NeedsApproval: true}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove("act_1", false, now); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(Job{ID: "act_1", Scope: "prj_a", Type: "deploy_app"}, now); err != nil {
		t.Fatalf("an approved card was not queued: %v", err)
	}
}
