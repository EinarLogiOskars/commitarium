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

// Host is the name the sibling's running app answers to on the workspace's
// network (WORKSPACE_NETWORK_PLAN.md): its repository's name as a host
// name, "" when it has none. The desktop host joins the apps under the same
// name (workspace_net.rs, host_name); keep the two alike.
func (sibling Sibling) Host() string {
	return HostName(sibling.RepositoryName)
}

// HostName is a repository's name as a host name: lowercase letters, digits
// and hyphens, at most 63, "" when nothing is left.
func HostName(repository string) string {
	name := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		}
		return '-'
	}, repository), "-")
	if name == "" || len(name) > 63 {
		return ""
	}
	return name
}

// ReachNote says how a project's running app calls the workspace's other
// projects; it follows the list that gives their host names.
const ReachNote = "\nThe projects' running apps reach each other on the workspace's private network, with no " +
	"setting to pass: the service a project opens calls another project at http://<its host name above>:" +
	"<the container port its compose file opens (x-commitarium-preview)>. A preview reaches the other " +
	"projects' previews and their test data, the deployed app reaches their deployed apps, under the same " +
	"name, so one address serves both. Only the opened service is on that network, in both directions: call " +
	"from it on the server side or through its relative-path proxy, never from the browser and never through " +
	"a published localhost port. The other project may not be running, so look its name up per request, not " +
	"once at start (an nginx proxy_pass needs a resolver and a variable for that), and answer plainly when " +
	"it is away. A service of the project's own with the same name as a host name above answers first, so " +
	"do not name a service after another project's host name. A project already running when it joined the " +
	"workspace is reachable once any project of the workspace next starts."

// Reached is how a sibling's line in a note names its host name; "" when it
// has none.
func (sibling Sibling) Reached() string {
	if host := sibling.Host(); host != "" {
		return ", host name " + host
	}
	return ""
}

// AnyHost reports whether one of the siblings has a host name.
func AnyHost(siblings []Sibling) bool {
	return slices.ContainsFunc(siblings, func(sibling Sibling) bool { return sibling.Host() != "" })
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
		// Nor may two answer to one host name on the workspace's network.
		host := HostName(repository.Name)
		if len(siblings) == MaxSiblings || slices.ContainsFunc(siblings, func(sibling Sibling) bool {
			return strings.EqualFold(sibling.RepositoryName, repository.Name) || (host != "" && sibling.Host() == host)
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
		builder.WriteString("\n- " + sibling.Path() + "/: " + sibling.ProjectName + sibling.Reached())
	}
	if AnyHost(siblings) {
		builder.WriteString(ReachNote)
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
