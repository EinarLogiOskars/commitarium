package workspace

import (
	"regexp"
	"slices"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Read-only checkouts of sibling projects (ONE_MAYKA_PLAN.md, Decision 3,
// W5): a workspace's chat reads every one of its projects' code, and a
// project's chat and agents read the other projects in its workspace. They
// are references only; the published OpenAPI contract stays the stable
// interface between projects. Which projects a turn or run reads is worked
// out at its start from the workspace's projects then, so a project moved
// out is gone from the next.

// SiblingsDir holds the sibling checkouts inside a checkout or the
// assistant's working directory, one directory per project, named after its
// repository. Commitarium excludes it from the checkout's Git, as it does
// the project's documents.
const SiblingsDir = ".commitarium/siblings"

// MaxSiblings bounds how many projects one turn or run reads.
const MaxSiblings = 8

var safeSiblingName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// Sibling is one project a turn or run reads, at its default branch.
type Sibling struct {
	ProjectID, ProjectName                  string
	RepositoryOwner, RepositoryName, Branch string
}

// Path is where the sibling's checkout is, relative to the working
// directory.
func (sibling Sibling) Path() string {
	return SiblingsDir + "/" + sibling.RepositoryName
}

// Siblings are the projects of group a turn or run reads: every one but
// except (empty for a workspace's own chat) that has a repository, by name,
// at most MaxSiblings. Without a group there are none.
func Siblings(projects []project.Project, group, except string) []Sibling {
	if group == "" {
		return nil
	}
	members := make([]project.Project, 0)
	for _, candidate := range projects {
		repository := candidate.ForgejoRepository
		if candidate.GroupID != group || candidate.ID == except || repository == nil ||
			repository.Owner == "" || strings.Contains(repository.Owner, "/") ||
			!safeSiblingName.MatchString(repository.Name) || repository.DefaultBranch == "" {
			continue
		}
		members = append(members, candidate)
	}
	slices.SortStableFunc(members, func(a, b project.Project) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	siblings := make([]Sibling, 0, len(members))
	for _, member := range members {
		repository := member.ForgejoRepository
		// Two owners may hold a repository of the same name, or of names
		// that differ only in case, which a Mac's disk takes for one; the
		// first keeps the directory.
		if len(siblings) == MaxSiblings || slices.ContainsFunc(siblings, func(sibling Sibling) bool {
			return strings.EqualFold(sibling.RepositoryName, repository.Name)
		}) {
			continue
		}
		siblings = append(siblings, Sibling{
			ProjectID: member.ID, ProjectName: member.Name,
			RepositoryOwner: repository.Owner, RepositoryName: repository.Name, Branch: repository.DefaultBranch,
		})
	}
	return siblings
}

// The agents' note on sibling checkouts begins and ends with these, so a
// turn sent again can have its note replaced rather than doubled.
const (
	siblingsNoteStart = "\n\nThis project is in a workspace with other projects. Read-only checkouts of their " +
		"default branches, refreshed at the start of each turn, are in your working directory:"
	siblingsNoteEnd = "\nRead them to see how the other projects work, never edit, commit, or push there, " +
		"and keep your changes to this project's own repository. The published OpenAPI contract stays the " +
		"stable interface between the projects: rely on it over another project's internals."
)

// SiblingsNote tells an agent where the other projects of its project's
// workspace are; "" when there are none.
func SiblingsNote(siblings []Sibling) string {
	if len(siblings) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString(siblingsNoteStart)
	for _, sibling := range siblings {
		builder.WriteString("\n- " + sibling.Path() + "/: " + sibling.ProjectName)
	}
	builder.WriteString(siblingsNoteEnd)
	return builder.String()
}

// WithoutSiblingsNote is instructions without a SiblingsNote in them.
func WithoutSiblingsNote(instructions string) string {
	start := strings.Index(instructions, siblingsNoteStart)
	if start < 0 {
		return instructions
	}
	end := strings.Index(instructions[start:], siblingsNoteEnd)
	if end < 0 {
		return instructions
	}
	return instructions[:start] + instructions[start+end+len(siblingsNoteEnd):]
}
