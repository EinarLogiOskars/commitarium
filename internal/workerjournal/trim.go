package workerjournal

import (
	"context"
	"fmt"
	"time"
)

// TrimEnded removes what the journal kept of attempts that ended before
// cutoff and that nothing reads again: their events and their launch
// request. It returns how many events went.
//
// An attempt's events are read twice: by a restarted worker resuming an
// attempt that was still running (PrepareInterruptedRecovery), and by the
// coordinator, which copies them into its own history from its own cursor
// while it follows the attempt. Neither applies to an attempt that ended
// long ago. The launch request is read only to resume a running attempt.
// The attempt itself stays, with its result, its provider session and its
// event count, because the coordinator asks for those at any time and a
// repeated launch or command is recognised by them. A cursor behind the
// event count of a trimmed attempt is refused as incomplete history rather
// than answered short.
func (store *Store) TrimEnded(ctx context.Context, cutoff time.Time) (int64, error) {
	rows, err := store.db.QueryContext(ctx, `
		SELECT session_id, attempt_id, ended_at
		FROM worker_attempts AS attempts
		WHERE state = 'terminal' AND ended_at IS NOT NULL
		  AND (launch_request_json IS NOT NULL OR EXISTS (
		      SELECT 1 FROM worker_events AS events
		      WHERE events.session_id = attempts.session_id
		        AND events.attempt_id = attempts.attempt_id
		  ))`)
	if err != nil {
		return 0, fmt.Errorf("list ended worker attempts: %w", err)
	}
	type ended struct{ sessionID, attemptID string }
	var attempts []ended
	for rows.Next() {
		var attempt ended
		var endedAt string
		if err := rows.Scan(&attempt.sessionID, &attempt.attemptID, &endedAt); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan ended worker attempt: %w", err)
		}
		if at, err := parseTime(endedAt); err == nil && at.Before(cutoff) {
			attempts = append(attempts, attempt)
		}
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close ended worker attempts: %w", err)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate ended worker attempts: %w", err)
	}
	// One short write per attempt, so a running attempt's events never wait
	// behind the whole pass.
	var trimmed int64
	for _, attempt := range attempts {
		if err := ctx.Err(); err != nil {
			return trimmed, err
		}
		tx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			return trimmed, fmt.Errorf("begin worker journal trim: %w", err)
		}
		result, err := tx.ExecContext(ctx,
			`DELETE FROM worker_events WHERE session_id = ? AND attempt_id = ?
			 AND EXISTS (SELECT 1 FROM worker_attempts
			             WHERE session_id = ? AND attempt_id = ? AND state = 'terminal')`,
			attempt.sessionID, attempt.attemptID, attempt.sessionID, attempt.attemptID)
		if err == nil {
			_, err = tx.ExecContext(ctx,
				`UPDATE worker_attempts SET launch_request_json = NULL
				 WHERE session_id = ? AND attempt_id = ? AND state = 'terminal'`,
				attempt.sessionID, attempt.attemptID)
		}
		if err != nil {
			_ = tx.Rollback()
			return trimmed, fmt.Errorf("trim ended worker attempt: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return trimmed, fmt.Errorf("commit worker journal trim: %w", err)
		}
		if count, err := result.RowsAffected(); err == nil {
			trimmed += count
		}
	}
	return trimmed, nil
}
