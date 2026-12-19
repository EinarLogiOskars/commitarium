package conversations

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// A large state gives way so the turn fits the worker's limit with the
// user's words kept (the instructions that follow have their own room).
func TestALargeStateGivesWayToFitTheTurn(t *testing.T) {
	state := strings.Repeat("- work order “Þú” (fea_x): ready\n", 4000)
	none := func(Action) *time.Time { return nil }
	text, _ := turnInstructions("prj_test", record{}, Settings{}, state, "", "user", "Link the work orders.", true, none, 50_000)
	if len(text) > 50_000 || !utf8.ValidString(text) {
		t.Fatalf("len = %d, valid = %v", len(text), utf8.ValidString(text))
	}
	if !strings.HasSuffix(text, "Link the work orders.") || !strings.Contains(text, "the rest of the state is left out") {
		t.Fatalf("tail = %q", text[len(text)-200:])
	}
}

// On a fresh session a long conversation gives way, oldest first, and the
// user's words are kept.
func TestALongConversationGivesWayOnAFreshTurn(t *testing.T) {
	stored := record{}
	for i := range 20 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		stored.Messages = append(stored.Messages, Message{Role: role, Text: strings.Repeat("x", 2000)})
	}
	none := func(Action) *time.Time { return nil }
	text, _ := turnInstructions("prj_test", stored, Settings{}, strings.Repeat("s", 10_000), "", "user",
		"Link the work orders.", true, none, 64*1024-15_000)
	if len(text) > 64*1024-15_000 || !strings.HasSuffix(text, "Link the work orders.") {
		t.Fatalf("len = %d, tail = %q", len(text), text[len(text)-100:])
	}
}
