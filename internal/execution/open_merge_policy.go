package execution

import (
	"context"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// SetOpenMergePolicy gives a project's unfinished work orders and runs a
// merge policy, when the store can, and answers the runs that wait at their
// merge gate now.
func (s *Service) SetOpenMergePolicy(ctx context.Context, projectID string, policy project.MergePolicy) ([]string, error) {
	if store, ok := s.store.(interface {
		SetOpenMergePolicy(context.Context, string, project.MergePolicy) ([]string, error)
	}); ok {
		return store.SetOpenMergePolicy(ctx, projectID, policy)
	}
	return nil, nil
}
