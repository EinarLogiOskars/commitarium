package forgejo

import (
	"context"
	"errors"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// CommitContains reports whether ancestorID is commitID or one of its
// ancestors, read-only through Forgejo's compare: work can wait until a
// deployed commit holds another work order's merge (ONE_MAYKA_PLAN.md,
// W6).
func (client *Client) CommitContains(
	ctx context.Context,
	owner string,
	repository string,
	commitID string,
	ancestorID string,
) (bool, error) {
	var err error
	owner, repository, err = project.NormalizeRepositoryCoordinate(owner, repository)
	if err != nil {
		return false, err
	}
	if !workspace.ValidCommitID(commitID) || !workspace.ValidCommitID(ancestorID) {
		return false, errors.New("commit IDs must be lowercase SHA-1 or SHA-256 object IDs")
	}
	if commitID == ancestorID {
		return true, nil
	}
	return client.branchContainsCommit(ctx, owner, repository, commitID, ancestorID)
}
