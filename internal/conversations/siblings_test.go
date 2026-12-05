package conversations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// siblingSyncer records which siblings each turn's working directory was
// given, and has them all ready.
type siblingSyncer struct{ synced map[string][]string }

func (syncer *siblingSyncer) SyncSiblings(
	_ context.Context, workspaceID string, siblings []workspace.Sibling,
) ([]workspace.Sibling, error) {
	names := make([]string, 0, len(siblings))
	for _, sibling := range siblings {
		names = append(names, sibling.ProjectID)
	}
	syncer.synced[workspaceID] = names
	return siblings, nil
}

// withRepositories gives shop's projects repositories, but the docs site.
func withRepositories(projects workspaceProjects) workspaceProjects {
	for id, stored := range projects.projects {
		if id != "prj_docs" {
			stored.ForgejoRepository = &project.ForgejoRepository{
				Owner: "commitarium", Name: strings.TrimPrefix(id, "prj_"), DefaultBranch: "main", BoundAt: time.Now(),
			}
		}
	}
	return projects
}

// A workspace's chat reads all of its projects with a repository, a project's
// chat the others in its workspace, and a chat outside any workspace none;
// a project moved out is gone from the next look.
func TestTheSiblingsAChatReads(t *testing.T) {
	service, _ := newTestService(t)
	projects := withRepositories(shop())
	service.config.Projects = projects
	ids := func(scope string) []string {
		siblings, err := service.siblingsOf(t.Context(), scope)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0)
		for _, sibling := range siblings {
			names = append(names, sibling.ProjectID)
		}
		return names
	}
	for scope, want := range map[string]string{
		"grp_shop": "prj_api prj_ui", "prj_api": "prj_ui", "prj_ui": "prj_api", "prj_out": "", TopLevel: "",
	} {
		if got := strings.Join(ids(scope), " "); got != want {
			t.Errorf("%s reads %q, want %q", scope, got, want)
		}
	}
	projects.projects["prj_ui"].GroupID = ""
	if got := ids("prj_api"); len(got) != 0 {
		t.Fatalf("a project moved out is still read: %v", got)
	}
	if got := ids("prj_ui"); len(got) != 0 {
		t.Fatalf("a project moved out still reads its old workspace: %v", got)
	}
}

// Each turn of a workspace's chat refreshes its siblings, and her brief says
// where they are and that the contract stays the interface.
func TestAWorkspaceTurnNamesItsSiblingCheckouts(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Projects = withRepositories(shop())
	service.config.Groups = groupsStub{live: map[string]bool{"grp_shop": true}}
	syncer := &siblingSyncer{synced: map[string][]string{}}
	service.config.Siblings = syncer
	if _, err := service.Send(t.Context(), "grp_shop", "How do the UI and the API fit?", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if len(syncer.synced) != 1 {
		t.Fatalf("synced %v", syncer.synced)
	}
	brief := worker.puts[0].Instructions
	for _, want := range []string{
		".commitarium/siblings/api/: API (prj_api)", ".commitarium/siblings/ui/: UI (prj_ui)", "OpenAPI contract",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("her brief lacks %q", want)
		}
	}
	if strings.Contains(brief, "Docs (prj_docs)") {
		t.Fatalf("a project without a repository is named")
	}
}

func TestSiblingsInstructionsAreEmptyWithoutSiblings(t *testing.T) {
	if text := siblingsInstructions("prj_api", nil); text != "" {
		t.Fatalf("instructions without siblings: %q", text)
	}
	text := siblingsInstructions("prj_api", []workspace.Sibling{{ProjectID: "prj_ui", ProjectName: "UI", RepositoryName: "ui"}})
	if !strings.Contains(text, "This project is in a workspace") || !strings.Contains(text, ".commitarium/siblings/ui/") {
		t.Fatalf("a project chat's instructions: %q", text)
	}
}
