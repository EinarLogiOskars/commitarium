package database

import (
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
)

func TestRunBlockersAndRecoveriesAreStored(t *testing.T) {
	db, store := newTestExecutionStore(t)
	run, _ := createExecutionRecords(t, db, store)
	now := time.Date(2026, time.October, 17, 9, 0, 0, 0, time.UTC)
	if _, found, err := store.RunBlocker(t.Context(), run.ID); err != nil || found {
		t.Fatalf("no blocker yet: found=%t err=%v", found, err)
	}
	blocker := execution.Blocker{RunID: run.ID, Kind: execution.BlockerCheck, Check: "verify", Detail: "missing",
		Reason: "paused", Fingerprint: "abc", RecordedAt: now}
	if err := store.RecordRunBlocker(t.Context(), blocker); err != nil {
		t.Fatal(err)
	}
	blocker.Kind, blocker.Fingerprint = execution.BlockerAgent, "def"
	if err := store.RecordRunBlocker(t.Context(), blocker); err != nil {
		t.Fatal(err)
	}
	if got, found, err := store.RunBlocker(t.Context(), run.ID); err != nil || !found || got.Kind != execution.BlockerAgent ||
		got.Fingerprint != "def" || !got.RecordedAt.Equal(now) {
		t.Fatalf("blocker = %+v found=%t err=%v", got, found, err)
	}
	recovery := execution.Recovery{ID: "act_1", RunID: run.ID, Fingerprint: "def", How: execution.RecoveryRecheck,
		FromAssistant: true, CreatedAt: now}
	for range 2 {
		if err := store.RecordRunRecovery(t.Context(), recovery); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordRunRecovery(t.Context(), execution.Recovery{ID: "act_2", RunID: run.ID, Fingerprint: "def",
		How: execution.RecoveryContinue, Guidance: "post it", CreatedAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	recoveries, err := store.RunRecoveries(t.Context(), run.ID)
	if err != nil || len(recoveries) != 2 || recoveries[0].How != execution.RecoveryRecheck || !recoveries[0].FromAssistant ||
		recoveries[1].Guidance != "post it" {
		t.Fatalf("recoveries = %+v err=%v", recoveries, err)
	}
}

func TestLastTurnSaysWhatTheAgentDid(t *testing.T) {
	db, store := newTestExecutionStore(t)
	run, session := createExecutionRecords(t, db, store)
	if _, found, err := store.LastTurn(t.Context(), run.ID); err != nil || found {
		t.Fatalf("no turn yet: found=%t err=%v", found, err)
	}
	start := time.Date(2026, time.November, 7, 15, 19, 6, 0, time.UTC)
	events := []struct {
		kind, text string
		after      time.Duration
	}{
		{"activity", "Codex started working.", 0},
		{"activity", "Codex ran command with exit code 0: git status", time.Second},
		{"attempt_terminal", "Done.", 30 * time.Second},
		{"activity", "Codex started working.", time.Minute},
		{"input_required", "Unable to verify Git HEAD.", time.Minute + 4*time.Second},
		{"attempt_terminal", "Unable to verify Git HEAD.", time.Minute + 4*time.Second},
	}
	for index, event := range events {
		if _, err := db.ExecContext(t.Context(),
			`INSERT INTO session_events (id, session_id, sequence, event_type, text, occurred_at) VALUES (?, ?, ?, ?, ?, ?)`,
			"sev_turn_"+string(rune('a'+index)), session.ID, 1000+index, event.kind, event.text,
			start.Add(event.after).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO attempt_token_usage (session_id, attempt_id, input_tokens, cached_input_tokens, cache_write_tokens,
		   output_tokens, recorded_at) VALUES (?, 'attempt_2', 16320, 0, 0, 57, ?)`,
		session.ID, start.Add(time.Minute+4*time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	turn, found, err := store.LastTurn(t.Context(), run.ID)
	if err != nil || !found || turn.Duration != 4*time.Second || turn.Steps != 0 || !turn.HasTokens ||
		turn.OutputTokens != 57 || turn.Role != string(session.Role) {
		t.Fatalf("turn = %+v found=%t err=%v", turn, found, err)
	}
}

// A change of who merges reaches the work already under way: its work order
// and run take the new policy, and the run waiting at its merge gate is
// answered; another project's work is left as it was.
func TestOpenWorkTakesTheNewMergePolicy(t *testing.T) {
	db, store := newTestExecutionStore(t)
	run, session := createExecutionRecords(t, db, store)
	var projectID string
	if err := db.QueryRowContext(t.Context(),
		`SELECT project_id FROM features WHERE id = ?`, run.FeatureID).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	set := func(project string) []string {
		t.Helper()
		waiting, err := store.SetOpenMergePolicy(t.Context(), project, "auto_after_gates")
		if err != nil {
			t.Fatal(err)
		}
		return waiting
	}
	if waiting := set("another-project"); len(waiting) != 0 {
		t.Fatalf("another project's runs = %v", waiting)
	}
	if got, err := store.GetRun(t.Context(), run.ID); err != nil || got.MergePolicy != run.MergePolicy {
		t.Fatalf("policy changed for another project: %q err=%v", got.MergePolicy, err)
	}
	if waiting := set(projectID); len(waiting) != 0 {
		t.Fatalf("a running run was answered as waiting: %v", waiting)
	}
	got, err := store.GetRun(t.Context(), run.ID)
	if err != nil || got.MergePolicy != "auto_after_gates" {
		t.Fatalf("run policy = %q err=%v", got.MergePolicy, err)
	}
	var featurePolicy string
	if err := db.QueryRowContext(t.Context(),
		`SELECT merge_policy FROM features WHERE id = ?`, run.FeatureID).Scan(&featurePolicy); err != nil ||
		featurePolicy != "auto_after_gates" {
		t.Fatalf("work order policy = %q err=%v", featurePolicy, err)
	}
	now := session.UpdatedAt.Add(time.Minute)
	if _, err := store.TransitionSession(t.Context(), execution.SessionTransition{
		SessionID: session.ID, Expected: execution.SessionStatusRunning,
		Status: execution.SessionStatusWaitingForUser, OccurredAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionRun(t.Context(), execution.RunTransition{
		RunID: run.ID, Expected: execution.RunStatusRunning, Status: execution.RunStatusWaitingForUser,
		WaitKind: execution.RunWaitKindMergeGate, OccurredAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if waiting := set(projectID); len(waiting) != 1 || waiting[0] != run.ID {
		t.Fatalf("runs at the merge gate = %v", waiting)
	}
	// Back to the user's approval, Commitarium's own quick changes excepted;
	// and one run can be given the user's word by itself.
	if _, err := db.ExecContext(t.Context(), `UPDATE features SET preview_check = 1 WHERE id = ?`, run.FeatureID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMergePolicy(t.Context(), projectID, "require_user_approval"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetRun(t.Context(), run.ID); err != nil || got.MergePolicy != "auto_after_gates" {
		t.Fatalf("a quick change's policy = %q err=%v", got.MergePolicy, err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE features SET preview_check = 0 WHERE id = ?`, run.FeatureID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMergePolicy(t.Context(), projectID, "require_user_approval"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetRun(t.Context(), run.ID); err != nil || got.MergePolicy != "require_user_approval" {
		t.Fatalf("lowered policy = %q err=%v", got.MergePolicy, err)
	}
	if err := store.SetRunMergePolicy(t.Context(), run.ID, "auto_after_gates"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetRun(t.Context(), run.ID); err != nil || got.MergePolicy != "auto_after_gates" {
		t.Fatalf("one run's policy = %q err=%v", got.MergePolicy, err)
	}
}
