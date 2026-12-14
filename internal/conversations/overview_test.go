package conversations

import (
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// finishWithOverview ends a turn whose answer writes the project's
// overview.
func (worker *chatsWorker) finishWithOverview(attemptID, reply, overview string) {
	worker.finish(attemptID, reply)
	worker.mu.Lock()
	defer worker.mu.Unlock()
	attempt := worker.attempts[attemptID]
	attempt.Result.AssistantTurn = &featureartifact.AssistantTurn{Overview: overview}
	worker.attempts[attemptID] = attempt
}

// overviewTurn sends a message in scope's main chat and ends Mayka's turn
// with overview.
func overviewTurn(t *testing.T, service *Service, worker *chatsWorker, scope, key, overview string) {
	t.Helper()
	if _, err := service.Send(InChat(t.Context(), MainChat), scope, "What does it do?", key); err != nil {
		t.Fatal(err)
	}
	stored, err := service.readChat(scope, MainChat)
	if err != nil {
		t.Fatal(err)
	}
	worker.finishWithOverview(stored.AttemptID, "It stores recipes.", overview)
	if _, err := service.Get(InChat(t.Context(), MainChat), scope); err != nil {
		t.Fatal(err)
	}
}

// A new app starts with the overview Mayka planned for it; her turns in its
// chat replace it, an empty one keeps it, and the top level keeps none.
func TestMaykaKeepsEachProjectsOverview(t *testing.T) {
	service, worker := newChatsService(t)
	for _, scope := range []string{"prj_recipes", TopLevel} {
		if created, err := service.CreateChat(t.Context(), scope, ""); err != nil || created.Chat != MainChat {
			t.Fatalf("%s chat = %+v err=%v", scope, created, err)
		}
	}
	if err := service.SeedOverview(t.Context(), "prj_recipes", "A JSON API\nthat stores recipes."); err != nil {
		t.Fatal(err)
	}
	if got := service.OverviewOf("prj_recipes"); got != "A JSON API that stores recipes." {
		t.Fatalf("seeded overview = %q", got)
	}
	if err := service.SeedOverview(t.Context(), "prj_recipes", "Something else."); err != nil {
		t.Fatal(err)
	}
	if got := service.OverviewOf("prj_recipes"); got != "A JSON API that stores recipes." {
		t.Fatalf("a second seed replaced the overview: %q", got)
	}

	overviewTurn(t, service, worker, "prj_recipes", "msg-1", "Stores recipes and serves them at /api/recipes, with search.")
	if got := service.OverviewOf("prj_recipes"); got != "Stores recipes and serves them at /api/recipes, with search." {
		t.Fatalf("overview after her turn = %q", got)
	}
	overviewTurn(t, service, worker, "prj_recipes", "msg-2", "")
	if got := service.OverviewOf("prj_recipes"); !strings.Contains(got, "/api/recipes") {
		t.Fatalf("an empty overview replaced it: %q", got)
	}

	overviewTurn(t, service, worker, TopLevel, "msg-3", "Not a project.")
	if got := service.OverviewOf(TopLevel); got != "" {
		t.Fatalf("the top level kept an overview: %q", got)
	}
}

// A long overview is cut on a character boundary.
func TestALongOverviewIsCut(t *testing.T) {
	got := featureartifact.ShortOverview(strings.Repeat("é", featureartifact.MaxOverviewBytes))
	if len(got) > featureartifact.MaxOverviewBytes+len("…") || !strings.HasSuffix(got, "…") ||
		!strings.HasPrefix(got, "é") || strings.ContainsRune(got, '�') {
		t.Fatalf("cut overview = %q (%d bytes)", got, len(got))
	}
}

// Every chat's list of projects gives each one's overview, and a project's
// own chat says whether it has one.
func TestTheStateGivesEachProjectsOverview(t *testing.T) {
	describer := StateDescriber{
		Projects: workspaceProjects{projects: map[string]*project.Project{
			"prj_api":  {ID: "prj_api", Name: "Recipes API"},
			"prj_site": {ID: "prj_site", Name: "Recipes site"},
		}},
		Agents: threeAgents{},
		Overview: func(scope string) string {
			if scope == "prj_api" {
				return "Stores recipes; serves them at /api/recipes."
			}
			return ""
		},
	}
	state, err := describer.Describe(t.Context(), TopLevel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state, "- Recipes API (prj_api) — Stores recipes; serves them at /api/recipes.") {
		t.Fatalf("the top level lacks the API's overview:\n%s", state)
	}
	state, err = describer.Describe(t.Context(), "prj_site")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state, "Overview: none yet.") || !strings.Contains(state, "/api/recipes") {
		t.Fatalf("the site's chat lacks its own and its neighbour's overview:\n%s", state)
	}
}
