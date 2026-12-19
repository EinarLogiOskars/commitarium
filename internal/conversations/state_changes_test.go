package conversations

import (
	"context"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

type changingDescriber struct{ state *string }

func (describer changingDescriber) Describe(context.Context, string) (string, error) {
	return *describer.state, nil
}

func newChangingService(t *testing.T, state *string) (*Service, *workerStub) {
	t.Helper()
	worker := &workerStub{}
	service, err := NewService(Config{
		Root: t.TempDir(), WorkspaceRoot: t.TempDir(), Projects: projectsStub{}, Agents: agentsStub{},
		Describer: changingDescriber{state},
		Workers:   func(string) (workerhttp.Service, error) { return worker, nil },
		DefaultModel: func(_ context.Context, provider project.AgentProvider) string {
			return string(provider) + "-default"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveSettings(t.Context(), Settings{
		Agent: "codex", Model: "codex-default", AskBefore: DefaultAskBefore,
	}); err != nil {
		t.Fatal(err)
	}
	return service, worker
}

// turnPart is a turn as the worker got it, before the stub joins the system
// prompt to its instructions.
func turnPart(request workerhttp.PutAttemptRequest) string {
	return strings.TrimPrefix(request.Instructions, request.SystemPrompt+"\n\n")
}

// wholeState reports whether a turn shows the state whole, after her
// memory.
func wholeState(turn, state string) bool {
	return strings.Contains(turn, wholeStateIntro+"## What you remember") && strings.Contains(turn, state)
}

func say(t *testing.T, service *Service, worker *workerStub, text, key string) workerhttp.PutAttemptRequest {
	t.Helper()
	before := len(worker.puts)
	if _, err := service.Send(t.Context(), "prj_test", text, key); err != nil || len(worker.puts) != before+1 {
		t.Fatalf("send %q: err=%v puts=%d", text, err, len(worker.puts))
	}
	put := worker.puts[len(worker.puts)-1]
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Noted.",
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	return put
}

// Her rules go in the system prompt of every turn, never in the turn, and
// her provider's own memory stays out (MAYKA_MEMORY_PLAN.md, Decisions 1–2).
func TestHerRulesAreTheSystemPromptOfEveryTurn(t *testing.T) {
	state := "## This project: Calories"
	service, worker := newChangingService(t, &state)
	first := say(t, service, worker, "Hi", "msg-1")
	second := say(t, service, worker, "And now?", "msg-2")
	for index, put := range []workerhttp.PutAttemptRequest{first, second} {
		if !strings.Contains(put.SystemPrompt, "You are Mayka") || !strings.Contains(put.SystemPrompt, selfName) ||
			!put.NoProviderMemory {
			t.Fatalf("turn %d system prompt = %.200q, no memory = %v", index+1, put.SystemPrompt, put.NoProviderMemory)
		}
		if strings.Contains(turnPart(put), "You are Mayka") {
			t.Fatalf("turn %d repeats the rules: %.300q", index+1, turnPart(put))
		}
	}
	if first.SystemPrompt != second.SystemPrompt {
		t.Fatal("the system prompt changed between two turns with nothing changed")
	}
}

// A session sees the state whole once, then only what changed, and whole
// again every fullStateEvery turns (Decision 3).
func TestASessionSeesOnlyWhatChangedInTheState(t *testing.T) {
	state := "## This project: Calories\n- work order Log a meal (fea_1): running\n\n## Projects\n- To-do (prj_todo)" +
		strings.Repeat("\n- Another project (prj_other)", 10)
	service, worker := newChangingService(t, &state)
	first := say(t, service, worker, "Hi", "msg-1")
	if !wholeState(turnPart(first), state) {
		t.Fatalf("first turn = %q", turnPart(first))
	}
	same := say(t, service, worker, "Anything new?", "msg-2")
	if !strings.Contains(turnPart(same), sameState) || strings.Contains(turnPart(same), "Log a meal") {
		t.Fatalf("an unchanged state was sent again: %q", turnPart(same))
	}
	state = strings.Replace(state, "(fea_1): running", "(fea_1): ready to merge", 1)
	changed := say(t, service, worker, "And now?", "msg-3")
	want := changedStateIntro + "## This project: Calories\n" +
		"  gone: - work order Log a meal (fea_1): running\n" +
		"  new: - work order Log a meal (fea_1): ready to merge"
	if !strings.Contains(turnPart(changed), want) || strings.Contains(turnPart(changed), "To-do") {
		t.Fatalf("changes = %q", turnPart(changed))
	}
	for turn := 4; turn <= fullStateEvery; turn++ {
		say(t, service, worker, "More?", "msg-more-"+string(rune('a'+turn)))
	}
	again := say(t, service, worker, "Still there?", "msg-again")
	if !wholeState(turnPart(again), state) {
		t.Fatalf("turn %d did not show the state whole: %q", fullStateEvery+1, turnPart(again))
	}
}

// A new session sees the state whole, whatever the last one saw.
func TestANewSessionSeesTheStateWhole(t *testing.T) {
	state := "## This project: Calories"
	service, worker := newChangingService(t, &state)
	say(t, service, worker, "Hi", "msg-1")
	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	stored.SessionTurns = maxSessionTurns
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	fresh := say(t, service, worker, "Again", "msg-2")
	if fresh.Mode != workerhttp.AttemptModeStart || !wholeState(turnPart(fresh), state) {
		t.Fatalf("a new session's turn = %s %q", fresh.Mode, turnPart(fresh))
	}
}

func TestStateChangesKeepTheirSection(t *testing.T) {
	before := "## Agents\n- codex\n\n## This project\nStack: Go\n### Work orders\n- a\n- a\n- b\n    - lead: stuck\n" +
		"### Vision\n- none yet\n\n## Workspaces\n- w"
	now := "## Agents\n- codex\n\n## This project\nStack: Go\n### Work orders\n- a\n- c\n    - lead: done\n" +
		"### Vision\n- none yet\n\n## Projects\n- p"
	got := stateChanges(before, now)
	want := "## This project › ### Work orders\n  gone: - a\n  gone: - b\n    - lead: stuck\n  new: - c\n    - lead: done\n" +
		"## Projects\n  new: - p\n## Workspaces (gone)"
	if got != want {
		t.Fatalf("changes =\n%s\nwant\n%s", got, want)
	}
	if stateChanges(now, now) != "" {
		t.Fatal("no changes listed changes")
	}
}
