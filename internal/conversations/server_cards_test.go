package conversations

import (
	"errors"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// The server's facts reach every chat's turn, not only one opened on the
// server, so Mayka never asks for an address the server already reports.
// They outlive the coordinator, and a project's chat knows its own app.
func TestServerFactsReachEveryTurn(t *testing.T) {
	service, _ := newTestService(t)
	if err := service.SetServerFacts(ServerFacts{
		Place: PlaceServer,
		Text:  "Domain: example.com\nDeployed apps: notes.example.com (open to anyone)",
		Apps:  []ServerApp{{ProjectID: "prj_test", Address: "notes.example.com"}, {ProjectID: "prj_other", Address: "x.example.com"}},
	}); err != nil {
		t.Fatal(err)
	}
	restarted, worker := newTestService(t)
	restarted.config.Root = service.config.Root
	restarted.loadServerFacts()
	if _, err := restarted.Send(t.Context(), "prj_test", "Make notes private", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	for _, want := range []string{
		"What the user's server last reported",
		"Deployed apps: notes.example.com (open to anyone)",
		"This project's app is at notes.example.com",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("the turn misses %q:\n%s", want, instructions)
		}
	}
	if strings.Contains(instructions, "This project's app is at x.example.com") {
		t.Fatal("another project's app was called this one's")
	}
}

// On the user's computer the host says there is no server, and a report
// that names no place or no project is refused.
func TestTheHostSaysWhereCommitariumRuns(t *testing.T) {
	service, worker := newTestService(t)
	for _, bad := range []ServerFacts{
		{Place: "moon", Text: "x"},
		{Place: PlaceServer, Text: " \n "},
		{Place: PlaceServer, Text: "x", Apps: []ServerApp{{ProjectID: "../x", Address: "a.example.com"}}},
	} {
		if err := service.SetServerFacts(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if err := service.SetServerFacts(ServerFacts{Place: PlaceComputer, Text: "No server: Commitarium runs on this computer."}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Deploy it", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	if !strings.Contains(instructions, "No server: Commitarium runs on this computer.") ||
		strings.Contains(instructions, "What the user's server last reported") {
		t.Fatalf("the turn does not say there is no server:\n%s", instructions)
	}
}

// A card the app applied and the server refused wakes Mayka at once to
// explain it; one that went through waits for the user's next message.
func TestAFailedServerCardWakesMayka(t *testing.T) {
	service, worker := newTestService(t)
	if _, err := service.Send(t.Context(), "prj_test", "Add example.com and deploy", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Two cards.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantAddDomain, Reason: "Asked", Domain: "example.com", How: "wildcard", Asked: true},
			{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil || len(conversation.Actions) != 2 || !conversation.Actions[0].Asked {
		t.Fatalf("after the turn = %+v err=%v", conversation, err)
	}
	pending := func() []string {
		stored, done, err := service.open("prj_test", "")
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		return stored.PendingEvents
	}
	if _, err := service.Resolve(t.Context(), "prj_test", conversation.Actions[1].ID, ActionApplied,
		"Deploying the latest version for visitors. Deployed at notes.example.com.", Created{}); err != nil {
		t.Fatal(err)
	}
	if events := pending(); len(events) != 0 {
		t.Fatalf("Mayka was woken while the reply's other change was still being applied: %+v", events)
	}
	if _, err := service.Resolve(t.Context(), "prj_test", conversation.Actions[0].ID, ActionFailed,
		"Adding example.com. The server refused: *.example.com does not point at this server yet.", Created{}); err != nil {
		t.Fatal(err)
	}
	events := pending()
	if len(events) != 1 || !strings.Contains(events[0], "does not point at this server yet") ||
		!strings.Contains(events[0], "Deployed at notes.example.com") {
		t.Fatalf("the settled changes did not wake Mayka once, with both outcomes: %+v", events)
	}
}

func TestAnAskedChangeThatWentThroughWakesMayka(t *testing.T) {
	service, worker := newTestService(t)
	if _, err := service.Send(t.Context(), "prj_test", "Add notes.example.com as well", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Deploying.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
			{Type: featureartifact.AssistantSetAppAccess, Reason: "Her idea", App: "notes.example.com", How: "public"},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil || len(conversation.Actions) != 2 {
		t.Fatalf("after the turn = %+v err=%v", conversation, err)
	}
	// A card the user approves by hand needs no word from Mayka.
	if _, err := service.Resolve(t.Context(), "prj_test", conversation.Actions[1].ID, ActionApplied,
		"notes.example.com is now open to anyone.", Created{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Resolve(t.Context(), "prj_test", conversation.Actions[0].ID, ActionApplied,
		"Deploying the latest version for visitors. Deployed at notes.example.com.", Created{}); err != nil {
		t.Fatal(err)
	}
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if len(stored.PendingEvents) != 1 || !strings.Contains(stored.PendingEvents[0], "went through") ||
		strings.Contains(stored.PendingEvents[0], "open to anyone") {
		t.Fatalf("the asked change did not wake Mayka alone: %+v", stored.PendingEvents)
	}
}
