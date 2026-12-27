package conversations

import (
	"strings"
	"testing"
)

// One brief, with no modes: it carries the settings and tells her to close
// by letting the user choose what to start, or tell her to just build the
// list (ADR-044).
func TestTheFirstLookBriefCarriesTheSettingsAndHerSay(t *testing.T) {
	brief := firstLookBrief([]string{"Nothing merges into main until you approve it."})
	for _, want := range []string{"design_stack", "Do not propose set_up_preview",
		"     - Nothing merges into main until you approve it.", "Close by letting them choose",
		"proposing none now", "they can also tell you to just build the list, and you then finish it yourself"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "Assists me") || strings.Contains(brief, "Build for me") ||
		strings.Contains(brief, "Build everything") || strings.Contains(brief, "Ask first") {
		t.Errorf("brief still names the old modes:\n%s", brief)
	}
}
