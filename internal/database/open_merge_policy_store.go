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
	open := `project_id = ? AND state NOT IN (?, ?)`
	if policy != project.MergePolicyAutoAfterGates {
		// Commitarium's own quick changes (a preview's setup and its fixes)
		// are no work of the user's to approve: they keep merging once
		// their checks pass.
		open += ` AND preview_check = 0`
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE features SET merge_policy = ? WHERE `+open,
		policy, projectID, feature.StateCompleted, feature.StateCancelled,
	); err != nil {
		return nil, fmt.Errorf("set merge policy of open work orders: %w", err)
	}
	openRuns := `status IN (?, ?) AND feature_id IN (SELECT id FROM features WHERE ` + open + `)`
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

// SetRunMergePolicy gives one run a merge policy: the user's word to merge
// it holds through an update onto main or a check that still runs.
func (s *ExecutionStore) SetRunMergePolicy(ctx context.Context, runID string, policy project.MergePolicy) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE runs SET merge_policy = ? WHERE id = ?`, policy, runID); err != nil {
		return fmt.Errorf("set merge policy of run %q: %w", runID, err)
	}
	return nil
}
