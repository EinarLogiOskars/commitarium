package database

import (
	"context"
	"fmt"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// SetOpenMergePolicy gives a project's unfinished work orders and their
// unfinished runs a merge policy, so a change of who merges holds for the
// work already under way and not only for what starts after it. It answers
// the runs that wait at their merge gate now, oldest first.
func (s *ExecutionStore) SetOpenMergePolicy(
	ctx context.Context, projectID string, policy project.MergePolicy,
) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin merge policy of open work: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	const open = `project_id = ? AND state NOT IN (?, ?)`
	if _, err := tx.ExecContext(ctx,
		`UPDATE features SET merge_policy = ? WHERE `+open,
		policy, projectID, feature.StateCompleted, feature.StateCancelled,
	); err != nil {
		return nil, fmt.Errorf("set merge policy of open work orders: %w", err)
	}
	const openRuns = `status IN (?, ?) AND feature_id IN (SELECT id FROM features WHERE ` + open + `)`
	if _, err := tx.ExecContext(ctx,
		`UPDATE runs SET merge_policy = ? WHERE `+openRuns,
		policy, execution.RunStatusRunning, execution.RunStatusWaitingForUser,
		projectID, feature.StateCompleted, feature.StateCancelled,
	); err != nil {
		return nil, fmt.Errorf("set merge policy of open runs: %w", err)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM runs WHERE wait_kind = ? AND paused = 0 AND `+openRuns+` ORDER BY started_at, id`,
		execution.RunWaitKindMergeGate, execution.RunStatusRunning, execution.RunStatusWaitingForUser,
		projectID, feature.StateCompleted, feature.StateCancelled,
	)
	if err != nil {
		return nil, fmt.Errorf("list runs at the merge gate: %w", err)
	}
	defer rows.Close()
	var waiting []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read a run at the merge gate: %w", err)
		}
		waiting = append(waiting, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list runs at the merge gate: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return waiting, tx.Commit()
}
