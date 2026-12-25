package workspace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

func memberProject(id, name, group string) project.Project {
	return project.Project{ID: id, Name: name, GroupID: group, ForgejoRepository: &project.ForgejoRepository{
		Owner: "commitarium", Name: strings.TrimPrefix(id, "prj_"), DefaultBranch: "main",
	}}
}

// A workspace's own chat reads every member, a member the others; projects
// without a repository or outside the workspace are left out, by name, and
// at most MaxSiblings.
func TestSiblingsOfAWorkspace(t *testing.T) {
	bare := memberProject("prj_bare", "Bare", "grp_a")
	bare.ForgejoRepository = nil
	projects := []project.Project{
		memberProject("prj_ui", "UI", "grp_a"), memberProject("prj_api", "API", "grp_a"),
		memberProject("prj_out", "Out", ""), memberProject("prj_other", "Other", "grp_b"), bare,
	}
	names := func(siblings []Sibling) string {
		listed := make([]string, 0)
		for _, sibling := range siblings {
			listed = append(listed, sibling.ProjectID)
		}
		return strings.Join(listed, " ")
	}
	for _, check := range []struct{ group, except, want string }{
		{"grp_a", "", "prj_api prj_ui"},
		{"grp_a", "prj_ui", "prj_api"},
		{"", "prj_out", ""},
	} {
		if got := names(Siblings(projects, check.group, check.except)); got != check.want {
			t.Errorf("siblings of %q but %q: %q, want %q", check.group, check.except, got, check.want)
		}
	}
	many := make([]project.Project, 0)
	for index := range MaxSiblings + 3 {
		many = append(many, memberProject(fmt.Sprintf("prj_%02d", index), fmt.Sprintf("P%02d", index), "grp_a"))
	}
	if got := Siblings(many, "grp_a", ""); len(got) != MaxSiblings || got[0].Path() != SiblingsDir+"/00" {
		t.Fatalf("bounded siblings: %+v", got)
	}
}

// The agents' note names each sibling's path, and a turn sent again has it
// replaced, not doubled.
func TestSiblingsNoteIsReplacedNotDoubled(t *testing.T) {
	if SiblingsNote(nil) != "" {
		t.Fatal("a note without siblings")
	}
	note := SiblingsNote([]Sibling{{ProjectID: "prj_api", ProjectName: "API", RepositoryName: "api"}})
	for _, want := range []string{".commitarium/siblings/api/: API", "read-only", "OpenAPI contract", "never edit"} {
		if !strings.Contains(strings.ToLower(note), strings.ToLower(want)) {
			t.Errorf("the note lacks %q: %s", want, note)
		}
	}
	instructions := "Brief." + note + "\n\nLater guidance."
	if got := WithoutSiblingsNote(instructions); got != "Brief.\n\nLater guidance." {
		t.Fatalf("without the note: %q", got)
	}
	if got := WithoutSiblingsNote("Brief."); got != "Brief." {
		t.Fatalf("without a note: %q", got)
	}
}

// Repositories whose names differ only in case share no directory: a Mac's
// disk takes them for one.
func TestSiblingsDirectoriesDifferBeyondCase(t *testing.T) {
	upper := memberProject("prj_upper", "A", "grp_a")
	upper.ForgejoRepository.Name = "App"
	lower := memberProject("prj_lower", "B", "grp_a")
	lower.ForgejoRepository.Name = "app"
	if got := Siblings([]project.Project{upper, lower}, "grp_a", ""); len(got) != 1 || got[0].ProjectID != "prj_upper" {
		t.Fatalf("siblings: %+v", got)
	}
}

func TestHostNameMatchesTheDesktopHost(t *testing.T) {
	// The same cases as workspace_net.rs: the two must agree.
	for repository, want := range map[string]string{
		"jitr-backend": "jitr-backend", "JITR_Backend": "jitr-backend", "our.week": "our-week",
		"-api-": "api", "___": "", strings.Repeat("a", 64): "",
	} {
		if got := HostName(repository); got != want {
			t.Errorf("HostName(%q) = %q, want %q", repository, got, want)
		}
	}
}

func TestSiblingsNoteSaysHowToReachTheOtherProjects(t *testing.T) {
	note := SiblingsNote([]Sibling{{ProjectID: "prj_api", ProjectName: "API", RepositoryName: "JITR_Backend"}})
	for _, want := range []string{"API, host name jitr-backend", "http://<its host name above>", "never from the browser"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note misses %q:\n%s", want, note)
		}
	}
	if got := WithoutSiblingsNote("Brief." + note); got != "Brief." {
		t.Errorf("the note was not removed whole: %q", got)
	}
}
