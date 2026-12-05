package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// GroupStore keeps workspaces (groups) and which projects belong to them.
type GroupStore struct {
	db *sql.DB
}

var _ group.Store = (*GroupStore)(nil)

func NewGroupStore(db *sql.DB) *GroupStore {
	return &GroupStore{db: db}
}

func (s *GroupStore) Create(ctx context.Context, created group.Group) error {
	mode := created.AssistantMode
	if !mode.IsValid() {
		mode = project.DefaultAssistantMode()
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO groups (id, name, assistant_mode, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`,
		created.ID, created.Name, mode,
		created.CreatedAt.UTC().Format(time.RFC3339Nano), created.UpdatedAt.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("insert workspace %q: %w", created.ID, err)
	}
	return nil
}

const groupColumns = `id, name, assistant_mode, created_at, updated_at`

func (s *GroupStore) GetByID(ctx context.Context, id string) (group.Group, error) {
	stored, err := scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupColumns+` FROM groups WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return group.Group{}, group.ErrNotFound
	}
	if err != nil {
		return group.Group{}, fmt.Errorf("select workspace %q: %w", id, err)
	}
	return stored, nil
}

func (s *GroupStore) List(ctx context.Context) ([]group.Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupColumns+` FROM groups ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	groups := make([]group.Group, 0)
	for rows.Next() {
		stored, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		groups = append(groups, stored)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspaces: %w", err)
	}
	return groups, nil
}

func (s *GroupStore) Rename(ctx context.Context, id, name string, at time.Time) (group.Group, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE groups SET name = ?, updated_at = ? WHERE id = ?`,
		name, at.UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return group.Group{}, fmt.Errorf("rename workspace %q: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return group.Group{}, fmt.Errorf("read rename count for workspace %q: %w", id, err)
	} else if changed == 0 {
		return group.Group{}, group.ErrNotFound
	}
	return s.GetByID(ctx, id)
}

// SetAssistantMode sets the level of a group's say, which its projects
// without their own follow.
func (s *GroupStore) SetAssistantMode(ctx context.Context, id string, mode project.AssistantMode, at time.Time) (group.Group, error) {
	if !mode.IsValid() {
		return group.Group{}, project.ErrInvalidAssistantMode
	}
	result, err := s.db.ExecContext(ctx, `UPDATE groups SET assistant_mode = ?, updated_at = ? WHERE id = ?`,
		mode, at.UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return group.Group{}, fmt.Errorf("set the say of workspace %q: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return group.Group{}, fmt.Errorf("read say count for workspace %q: %w", id, err)
	} else if changed == 0 {
		return group.Group{}, group.ErrNotFound
	}
	return s.GetByID(ctx, id)
}

// Delete removes a group. Its projects move out with it: the foreign key
// sets their group_id to NULL, and the update here says so plainly too, so
// the move does not hang on the connection's foreign-key setting.
func (s *GroupStore) Delete(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin deleting workspace %q: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET group_id = NULL WHERE group_id = ?`, id); err != nil {
		return fmt.Errorf("move the projects out of workspace %q: %w", id, err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete workspace %q: %w", id, err)
	}
	if deleted, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read delete count for workspace %q: %w", id, err)
	} else if deleted == 0 {
		return group.ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit deleting workspace %q: %w", id, err)
	}
	return nil
}

// SetProjectGroup moves a project into a group, replacing the one it was
// in, or out of any when groupID is empty.
func (s *GroupStore) SetProjectGroup(ctx context.Context, projectID, groupID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin moving project %q: %w", projectID, err)
	}
	defer func() { _ = tx.Rollback() }()
	var target any
	if groupID != "" {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM groups WHERE id = ?)`, groupID).Scan(&exists); err != nil {
			return fmt.Errorf("find workspace %q: %w", groupID, err)
		}
		if exists == 0 {
			return group.ErrNotFound
		}
		target = groupID
	}
	result, err := tx.ExecContext(ctx, `UPDATE projects SET group_id = ? WHERE id = ?`, target, projectID)
	if err != nil {
		return fmt.Errorf("move project %q: %w", projectID, err)
	}
	if moved, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read move count for project %q: %w", projectID, err)
	} else if moved == 0 {
		return project.ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit moving project %q: %w", projectID, err)
	}
	return nil
}

func scanGroup(scanner projectScanner) (group.Group, error) {
	var stored group.Group
	var createdAt, updatedAt string
	if err := scanner.Scan(&stored.ID, &stored.Name, &stored.AssistantMode, &createdAt, &updatedAt); err != nil {
		return group.Group{}, err
	}
	var err error
	if stored.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return group.Group{}, fmt.Errorf("parse creation time for workspace %q: %w", stored.ID, err)
	}
	if stored.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return group.Group{}, fmt.Errorf("parse update time for workspace %q: %w", stored.ID, err)
	}
	return stored, nil
}
