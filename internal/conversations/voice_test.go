package conversations

import (
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"strings"
	"testing"
)

// A message said on a call reaches her with how to answer aloud; a written
// one in the same chat does not.
func TestASpokenMessageBringsCallManners(t *testing.T) {
	service, worker := newTestService(t)
	conversation, err := service.Send(Spoken(t.Context()), TopLevel, "How is the build going?", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if !conversation.Messages[0].Spoken {
		t.Fatal("the message is not marked spoken")
	}
	if len(worker.puts) != 1 {
		t.Fatalf("puts = %d", len(worker.puts))
	}
	prompt := worker.puts[0].Instructions
	if !strings.Contains(prompt, "on a voice call") ||
		!strings.Contains(prompt, "The user says, aloud:\nHow is the build going?") {
		t.Fatalf("the prompt does not say it was spoken:\n%s", prompt)
	}
	if strings.Contains(worker.puts[0].SystemPrompt, "on a voice call") {
		t.Fatal("the call manners are in her standing instructions")
	}
}

func TestAWrittenMessageBringsNoCallManners(t *testing.T) {
	service, worker := newTestService(t)
	conversation, err := service.Send(t.Context(), TopLevel, "How is the build going?", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if conversation.Messages[0].Spoken || strings.Contains(worker.puts[0].Instructions, "on a voice call") {
		t.Fatal("a written message is treated as spoken")
	}
}

func TestOnlyWaitingCardsAreApprovedAloud(t *testing.T) {
	card := func(id string, kind featureartifact.AssistantActionType, status ActionStatus) Action {
		return Action{ID: id, Status: status, AssistantAction: featureartifact.AssistantAction{Type: kind}}
	}
	premium := card("premium", featureartifact.AssistantStartWorkOrder, ActionProposed)
	premium.Premium = []string{"a-model"}
	actions := []Action{
		card("start", featureartifact.AssistantStartWorkOrder, ActionProposed),
		card("done", featureartifact.AssistantStartWorkOrder, ActionApplied),
		card("close", featureartifact.AssistantCloseWorkOrder, ActionProposed),
		card("homelab", featureartifact.AssistantSetHomelab, ActionProposed),
		premium,
	}
	got := saidYesTo(actions, []string{"start", "start", "done", "close", "homelab", "premium", "unknown"})
	if len(got) != 1 || got[0] != "start" {
		t.Fatalf("approved aloud = %v, want only the waiting start", got)
	}
}

// A card left for the user though she took it (a Build it card, say) is
// named by its ID in her state like any waiting card, so she can pass on a
// spoken yes; one that needs a tap says so, and one still being applied or
// queued has no card to approve.
func TestACardLeftForTheUserCanBeApprovedAloud(t *testing.T) {
	left := func(id string, kind featureartifact.AssistantActionType) Action {
		return Action{ID: id, Status: ActionProposed, AutoTried: true, LeftForUser: true,
			LeftReason:      "building a plan is the user's decision",
			AssistantAction: featureartifact.AssistantAction{Type: kind, Take: true, Reason: "The user asked"}}
	}
	applying := Action{ID: "act_applying", Status: ActionProposed,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantResearch, Take: true}}
	queued := Action{ID: "act_queued", Status: ActionProposed, Queued: true,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantStartWorkOrder}}
	actions := []Action{left("act_build", featureartifact.AssistantBuildPlan), left("act_close", featureartifact.AssistantCloseWorkOrder), applying, queued}
	text := recentActions(actions, nil)
	for _, want := range []string{
		"it waits for the user's approval: building a plan is the user's decision (card act_build)",
		"(card act_close, by a tap on the screen only)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("state lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "card act_applying") || strings.Contains(text, "card act_queued") {
		t.Fatalf("a card that is not waiting is offered for a spoken yes:\n%s", text)
	}
	if got := saidYesTo(actions, []string{"act_build", "act_close"}); len(got) != 1 || got[0] != "act_build" {
		t.Fatalf("approved aloud = %v", got)
	}
}
