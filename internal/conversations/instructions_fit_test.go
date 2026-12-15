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
	text := turnInstructions("prj_test", record{}, Settings{}, state, "", "user", "Link the work orders.", true, none, 50_000)
	if len(text) > 50_000 || !utf8.ValidString(text) {
		t.Fatalf("len = %d, valid = %v", len(text), utf8.ValidString(text))
	}
	if !strings.HasSuffix(text, "Link the work orders.") || !strings.Contains(text, "the rest of the state is left out") {
		t.Fatalf("tail = %q", text[len(text)-200:])
	}
}
