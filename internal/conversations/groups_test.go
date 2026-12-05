package conversations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// groupsStub knows the workspaces in live.
type groupsStub struct {
	live map[string]bool
	// modes are their say's levels; Ask first when absent.
	modes map[string]project.AssistantMode
}

func (stub groupsStub) GetGroup(_ context.Context, id string) (group.Group, error) {
	if !stub.live[id] {
		return group.Group{}, group.ErrNotFound
	}
	mode := stub.modes[id]
	if mode == "" {
		mode = project.AssistantModeAssists
	}
	return group.Group{ID: id, Name: "Shop", AssistantMode: mode}, nil
}

// A workspace's chats are a scope of their own (grp_…): created, listed,
// sent to, and deleted, without being taken for a project.
func TestAWorkspaceHasChatsOfItsOwn(t *testing.T) {
	service, worker := newTestService(t)
	groups := groupsStub{live: map[string]bool{"grp_shop": true}}
	service.config.Groups = groups
	ctx := t.Context()

	if _, err := service.CreateChat(ctx, "grp_missing", "Plans"); !errors.Is(err, group.ErrNotFound) {
		t.Fatalf("a chat in a missing workspace: %v", err)
	}
	created, err := service.CreateChat(ctx, "grp_shop", "Plans")
	if err != nil || created.Scope != "grp_shop" {
		t.Fatalf("create = %+v err=%v", created, err)
	}
	chats, err := service.Chats(ctx, "grp_shop", false)
	if err != nil || len(chats) != 1 || chats[0].Title != "Plans" {
		t.Fatalf("chats = %+v err=%v", chats, err)
	}

	sent, err := service.Send(InChat(ctx, created.Chat), "grp_shop", "How do the API and the UI fit together?", "msg-1")
	if err != nil || sent.Status != StatusRunning || len(worker.puts) != 1 {
		t.Fatalf("send = %+v err=%v puts=%d", sent, err, len(worker.puts))
	}
	turn := worker.puts[0]
	if turn.Assignment.ProjectID != "grp_shop" || !strings.Contains(turn.Instructions, "workspaces") ||
		strings.Contains(turn.Instructions, "New apps. When the user asks for one") {
		t.Fatalf("a workspace's turn = %+v", turn.Assignment)
	}
	// Only what a workspace's chat can apply becomes a card.
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Here is how.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Needs a project", Title: "Log a meal", Steps: "quick",
				LeadAgent: "codex", LeadModel: "gpt-6-luna"},
			{Type: featureartifact.AssistantResearch, Reason: "A fact", Title: "VAT", Description: "What is the VAT rate?"},
		}},
	})
	after, err := service.Get(InChat(ctx, created.Chat), "grp_shop")
	if err != nil || len(after.Actions) != 1 || after.Actions[0].Type != featureartifact.AssistantResearch {
		t.Fatalf("after the turn = %+v err=%v", after.Actions, err)
	}

	// A workspace keeps a say of its own words, as a project does.
	if err := service.SetSay(ctx, "grp_shop", "Ask before anything big."); err != nil ||
		service.SayOf("grp_shop").Words != "Ask before anything big." {
		t.Fatalf("say = %+v err=%v", service.SayOf("grp_shop"), err)
	}

	// Workspaces are no projects: the watcher's project looks pass them by.
	if scopes := service.projectScopes(); slices.Contains(scopes, "grp_shop") {
		t.Fatalf("project scopes = %v", scopes)
	}
	if scopes := service.groupScopes(); !slices.Equal(scopes, []string{"grp_shop"}) {
		t.Fatalf("workspace scopes = %v", scopes)
	}
	if err := service.Report(ctx, "grp_shop", "The app failed"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a report to a workspace: %v", err)
	}
	if _, err := service.StartGoal(ctx, "grp_shop", 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a goal in a workspace: %v", err)
	}

	if err := service.DeleteChat(ctx, "grp_shop", created.Chat); err != nil {
		t.Fatalf("delete the chat: %v", err)
	}
}

// The watcher keeps a live workspace's chats and forgets a deleted one's.
func TestTheWatcherForgetsOnlyDeletedWorkspacesChats(t *testing.T) {
	service, worker := newTestService(t)
	groups := groupsStub{live: map[string]bool{"grp_live": true, "grp_gone": true}}
	service.config.Groups = groups
	for _, scope := range []string{"grp_live", "grp_gone"} {
		if _, err := service.Send(t.Context(), scope, "Hi", "msg-"+scope); err != nil {
			t.Fatal(err)
		}
		worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Hello."})
		if _, err := service.Get(t.Context(), scope); err != nil {
			t.Fatal(err)
		}
	}
	delete(groups.live, "grp_gone")
	Watcher{Service: service}.Tick(t.Context())
	if scopes := service.groupScopes(); !slices.Equal(scopes, []string{"grp_live"}) {
		t.Fatalf("workspace scopes after the look = %v", scopes)
	}
	// Without a way to look workspaces up, none is taken for deleted.
	service.config.Groups = nil
	Watcher{Service: service}.Tick(t.Context())
	if scopes := service.groupScopes(); !slices.Equal(scopes, []string{"grp_live"}) {
		t.Fatalf("workspace scopes without lookups = %v", scopes)
	}
}
