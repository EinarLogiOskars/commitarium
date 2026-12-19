package conversations

import (
	"context"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

type repositoryProjects struct{ projectsStub }

func (repositoryProjects) GetByID(ctx context.Context, id string) (project.Project, error) {
	stored, err := projectsStub{}.GetByID(ctx, id)
	stored.ForgejoRepository = &project.ForgejoRepository{Owner: "commitarium", Name: "calories", DefaultBranch: "main"}
	return stored, err
}

type movingBranch struct{ head *string }

func (branch movingBranch) GetBranch(context.Context, string, string, string) (workspace.Branch, error) {
	return workspace.Branch{Name: "main", CommitID: *branch.head}, nil
}

// checkoutsAt keeps each checkout's commit, as git would.
type checkoutsAt struct {
	at       map[string]string
	ensured  int
	advanced int
}

func (checkouts *checkoutsAt) Ensure(_ context.Context, spec workspace.CheckoutSpec) error {
	checkouts.ensured++
	checkouts.at[spec.WorkspaceID] = spec.BaseCommitID
	return nil
}

func (checkouts *checkoutsAt) Contains(_ context.Context, workspaceID, commitID string) (bool, error) {
	at, ok := checkouts.at[workspaceID]
	if !ok {
		return false, workspace.ErrCheckoutConflict
	}
	return at == commitID, nil
}

func (checkouts *checkoutsAt) Advance(_ context.Context, spec workspace.CheckoutSpec) error {
	checkouts.advanced++
	checkouts.at[spec.WorkspaceID] = spec.BaseCommitID
	return nil
}

// Work that merges mid-session reaches her checkout at her next turn; a
// turn with nothing new keeps it as it is.
func TestHerCheckoutFollowsTheDefaultBranch(t *testing.T) {
	head := "1111111111111111111111111111111111111111"
	checkouts := &checkoutsAt{at: map[string]string{}}
	worker := &workerStub{}
	state := "## State"
	service, err := NewService(Config{
		Root: t.TempDir(), WorkspaceRoot: t.TempDir(), Projects: repositoryProjects{}, Agents: agentsStub{},
		Describer: changingDescriber{&state}, Checkouts: checkouts, Branches: movingBranch{&head},
		Workers: func(string) (workerhttp.Service, error) { return worker, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveSettings(t.Context(), Settings{Agent: "codex", Model: "codex-default", AskBefore: DefaultAskBefore}); err != nil {
		t.Fatal(err)
	}
	say(t, service, worker, "What does it do?", "msg-1")
	say(t, service, worker, "And now?", "msg-2")
	if checkouts.ensured != 1 || checkouts.advanced != 0 {
		t.Fatalf("nothing merged, yet ensured %d advanced %d", checkouts.ensured, checkouts.advanced)
	}
	head = "2222222222222222222222222222222222222222"
	say(t, service, worker, "And after the merge?", "msg-3")
	stored, _ := service.read("prj_test")
	workspaceID := conversationID(stored.idPart(), stored.Session)
	if checkouts.advanced != 1 || checkouts.ensured != 1 || checkouts.at[workspaceID] != head {
		t.Fatalf("after a merge the checkout is at %q (advanced %d)", checkouts.at[workspaceID], checkouts.advanced)
	}
}
