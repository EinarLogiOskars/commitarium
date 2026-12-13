package conversations

import (
	"errors"
	"strings"
	"testing"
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
