package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// BuildsOnStore keeps what each work order builds on (TECH_TREE_PLAN.md,
// T1), as Mayka named it.
type BuildsOnStore struct {
	db *sql.DB
}

func NewBuildsOnStore(db *sql.DB) *BuildsOnStore {
	return &BuildsOnStore{db: db}
}

// SetBuildsOn replaces what a work order builds on; an empty list clears it.
func (s *BuildsOnStore) SetBuildsOn(ctx context.Context, featureID string, entries []string) error {
	if len(entries) == 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM feature_builds_on WHERE feature_id = ?`, featureID); err != nil {
			return fmt.Errorf("clear builds_on of %q: %w", featureID, err)
		}
		return nil
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encode builds_on of %q: %w", featureID, err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO feature_builds_on (feature_id, entries_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(feature_id) DO UPDATE SET entries_json = excluded.entries_json, updated_at = excluded.updated_at`,
		featureID, string(encoded), time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("set builds_on of %q: %w", featureID, err)
	}
	return nil
}

// BuildsOnByProject answers what each of a project's work orders builds on, by
// work order ID.
func (s *BuildsOnStore) BuildsOnByProject(ctx context.Context, projectID string) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.feature_id, b.entries_json FROM feature_builds_on b
		JOIN features f ON f.id = b.feature_id WHERE f.project_id = ?`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list builds_on of project %q: %w", projectID, err)
	}
	defer rows.Close()
	found := map[string][]string{}
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, fmt.Errorf("scan builds_on: %w", err)
		}
		var entries []string
		if err := json.Unmarshal([]byte(encoded), &entries); err != nil {
			return nil, fmt.Errorf("decode builds_on of %q: %w", id, err)
		}
		found[id] = entries
	}
	return found, rows.Err()
}
