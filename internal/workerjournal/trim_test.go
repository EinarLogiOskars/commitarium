package workerjournal

import (
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// journalAttempt creates a running attempt with two events, ended after
// them when ends is set, and returns it with when it last changed.
func journalAttempt(t *testing.T, store *Store, sessionID string, ends bool) (workerhttp.Attempt, time.Time) {
	t.Helper()
	attempt, created, err := store.CreateAttempt(t.Context(), validAttemptCreation(sessionID, "att_one", "idem_"+sessionID))
	if err != nil || !created {
		t.Fatalf("create attempt: created=%t error=%v", created, err)
	}
	at := attempt.StartedAt.Add(time.Second)
	attempt, err = store.TransitionAttempt(t.Context(), AttemptTransition{
		Reference: attempt.AttemptReference, Expected: workerhttp.AttemptStateStarting,
		State: workerhttp.AttemptStateRunning, ProviderSessionID: "provider_" + sessionID, OccurredAt: at,
	})
	if err != nil {
		t.Fatalf("start attempt: %v", err)
	}
	for sequence := int64(1); sequence <= 2; sequence++ {
		at = at.Add(time.Second)
		if _, _, err := store.AppendEvent(t.Context(), EventAppend{
			Event: validJournalEvent(attempt.AttemptReference, sequence, at), AcceptedAt: at,
		}); err != nil {
			t.Fatalf("append event: %v", err)
		}
	}
	if !ends {
		return attempt, at
	}
	at = at.Add(time.Second)
	attempt, err = store.TransitionAttempt(t.Context(), AttemptTransition{
		Reference: attempt.AttemptReference, Expected: workerhttp.AttemptStateRunning,
		State: workerhttp.AttemptStateTerminal, OccurredAt: at,
		Result: &workerhttp.TerminalResult{
			Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
			Summary: "Implementation completed",
		},
	})
	if err != nil {
		t.Fatalf("end attempt: %v", err)
	}
	return attempt, at
}

func launchRequestKept(t *testing.T, store *Store, reference workerhttp.AttemptReference) bool {
	t.Helper()
	var kept bool
	if err := store.db.QueryRowContext(t.Context(),
		`SELECT launch_request_json IS NOT NULL FROM worker_attempts WHERE session_id = ? AND attempt_id = ?`,
		reference.SessionID, reference.AttemptID).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

func TestTrimEndedDropsOnlyWhatAnAttemptEndedLongAgoLeftBehind(t *testing.T) {
	_, store := newTestJournal(t)
	ended, endedAt := journalAttempt(t, store, "ses_ended", true)
	running, _ := journalAttempt(t, store, "ses_running", false)

	// Not yet past the cutoff: nothing goes.
	if trimmed, err := store.TrimEnded(t.Context(), endedAt); err != nil || trimmed != 0 {
		t.Fatalf("trim at the attempt's end: trimmed=%d error=%v", trimmed, err)
	}
	if events, err := store.ListEventsAfter(t.Context(), ended.AttemptReference, 0); err != nil || len(events) != 2 {
		t.Fatalf("events before the cutoff: %d, %v", len(events), err)
	}

	trimmed, err := store.TrimEnded(t.Context(), endedAt.Add(time.Hour))
	if err != nil || trimmed != 2 {
		t.Fatalf("trim: trimmed=%d error=%v", trimmed, err)
	}
	if events, err := store.ListEventsAfter(t.Context(), ended.AttemptReference, 0); err != nil || len(events) != 0 {
		t.Fatalf("events of the ended attempt: %d, %v", len(events), err)
	}
	if launchRequestKept(t, store, ended.AttemptReference) {
		t.Fatal("the ended attempt kept its launch request")
	}
	// What the coordinator asks of an old attempt is all still there.
	stored, err := store.GetAttempt(t.Context(), ended.AttemptReference)
	if err != nil {
		t.Fatalf("get trimmed attempt: %v", err)
	}
	if stored.State != workerhttp.AttemptStateTerminal || stored.LatestEventSequence != 2 ||
		stored.ProviderSessionID != "provider_ses_ended" || stored.Result == nil ||
		stored.Result.Summary != "Implementation completed" {
		t.Fatalf("trimmed attempt = %+v", stored)
	}
	// A repeated launch is still recognised as the one already made.
	if _, created, err := store.CreateAttempt(t.Context(), validAttemptCreation("ses_ended", "att_one", "idem_ses_ended")); err != nil || created {
		t.Fatalf("repeat the launch: created=%t error=%v", created, err)
	}

	// An attempt still running keeps everything, however old.
	if events, err := store.ListEventsAfter(t.Context(), running.AttemptReference, 0); err != nil || len(events) != 2 {
		t.Fatalf("events of the running attempt: %d, %v", len(events), err)
	}
	if !launchRequestKept(t, store, running.AttemptReference) {
		t.Fatal("the running attempt lost its launch request")
	}
	// A second pass finds nothing left to do.
	if trimmed, err := store.TrimEnded(t.Context(), endedAt.Add(time.Hour)); err != nil || trimmed != 0 {
		t.Fatalf("trim again: trimmed=%d error=%v", trimmed, err)
	}
}
