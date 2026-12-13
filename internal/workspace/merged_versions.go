package workspace

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
)

// MergedVersions is a project's name and each version its merged work left
// on the default branch, newest first: what a deployment can be set to.
type MergedVersions struct {
	ProjectName string
	Versions    []MergedVersion
}

// MergedVersion is the default-branch commit one completed work order's merge
// produced, named after the work order.
type MergedVersion struct {
	CommitID string
	Title    string
	MergedAt time.Time
}

// MergedVersions reads the completed work orders' merge commits from the
// coordinator's own records, without contacting Forgejo. A work order merged
// with nothing to add records an earlier merge's commit: each commit is kept
// once, under the work order that merged it first.
func (service *Service) MergedVersions(ctx context.Context, projectID string) (MergedVersions, error) {
	storedProject, err := service.projects.GetByID(ctx, projectID)
	if err != nil {
		return MergedVersions{}, err
	}
	features, err := service.features.List(ctx, projectID)
	if err != nil {
		return MergedVersions{}, err
	}
	versions := make([]MergedVersion, 0)
	for _, storedFeature := range features {
		if storedFeature.State != feature.StateCompleted {
			continue
		}
		stored, err := service.store.GetByFeatureID(ctx, storedFeature.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return MergedVersions{}, fmt.Errorf("get merged version of feature %q: %w", storedFeature.ID, err)
		}
		if stored.ProjectID != projectID || stored.MergeCommitID == "" || stored.MergedAt == nil {
			continue
		}
		versions = append(versions, MergedVersion{
			CommitID: stored.MergeCommitID,
			Title:    storedFeature.Title,
			MergedAt: *stored.MergedAt,
		})
	}
	return MergedVersions{ProjectName: storedProject.Name, Versions: newestFirstOnce(versions)}, nil
}

// newestFirstOnce keeps each commit once, under its earliest merge, and
// orders the result newest first.
func newestFirstOnce(versions []MergedVersion) []MergedVersion {
	sort.SliceStable(versions, func(i, j int) bool {
		return versions[i].MergedAt.Before(versions[j].MergedAt)
	})
	seen := make(map[string]bool, len(versions))
	kept := make([]MergedVersion, 0, len(versions))
	for _, version := range versions {
		if seen[version.CommitID] {
			continue
		}
		seen[version.CommitID] = true
		kept = append(kept, version)
	}
	for left, right := 0, len(kept)-1; left < right; left, right = left+1, right-1 {
		kept[left], kept[right] = kept[right], kept[left]
	}
	return kept
}
