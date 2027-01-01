package conversations

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// waitingCard is a create_work_order card that waits for the user.
func waitingCard(id, title string, at time.Time) Action {
	return Action{ID: id, MessageID: "msg_old", Status: ActionProposed, UpdatedAt: at,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: title}}
}

func withdrawal(cardID string) featureartifact.AssistantAction {
	return featureartifact.AssistantAction{Type: featureartifact.AssistantWithdrawCard, CardID: cardID,
		Reason: "The button is already blue: it merged another way."}
}

// Mayka takes back a card of hers that still waits: it is settled at once,
// on the card itself, with her reason, and is no card of its own.
func TestMaykaWithdrawsAWaitingCard(t *testing.T) {
	service, _ := newTestService(t)
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	weeksAgo := service.now().Add(-21 * 24 * time.Hour)
	stored.Actions = []Action{waitingCard("act_old", "Make the Download button blue", weeksAgo)}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	runningTurn(t, service, "prj_test", "att_1")

	result, err := service.Act(t.Context(), "att_1", withdrawal("act_old"))
	if err != nil || !strings.HasPrefix(result, "Withdrawn:") {
		t.Fatalf("act = %q, %v", result, err)
	}
	// A provider's retry of the same call answers the same, and changes nothing.
	if again, err := service.Act(t.Context(), "att_1", withdrawal("act_old")); err != nil || again != result {
		t.Fatalf("repeat = %q, %v", again, err)
	}
	after, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Actions) != 1 {
		t.Fatalf("the withdrawal became a card of its own: %+v", after.Actions)
	}
	card := after.Actions[0]
	if card.Status != ActionDismissed || !card.Withdrawn || card.Result != withdrawal("").Reason || !card.UpdatedAt.After(weeksAgo) {
		t.Fatalf("card = %+v", card)
	}
	if text := recentActions(after.Actions, nil); !strings.Contains(text, "withdrawn by you") {
		t.Fatalf("her turn does not say she withdrew it:\n%s", text)
	}
	// The user can no longer answer it.
	if _, err := service.Resolve(t.Context(), "prj_test", "act_old", ActionDismissed, "", Created{}); !errors.Is(err, ErrNotPending) {
		t.Fatalf("the withdrawn card could still be dismissed: %v", err)
	}
}

// Only a card that waits for the user, in the chat she is in, can be
// withdrawn; she hears why another cannot.
func TestOnlyAWaitingCardOfTheChatIsWithdrawn(t *testing.T) {
	service, _ := newTestService(t)
	now := service.now()
	applied := waitingCard("act_applied", "Applied", now)
	applied.Status = ActionApplied
	dismissed := waitingCard("act_dismissed", "Dismissed", now)
	dismissed.Status = ActionDismissed
	queued := waitingCard("act_queued", "Queued", now)
	queued.Queued = true
	applying := waitingCard("act_taken", "Being applied", now)
	applying.Take = true
	left := waitingCard("act_left", "Left for the user", now)
	left.Take, left.LeftForUser, left.LeftReason = true, true, "a premium model needs your approval."

	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = []Action{applied, dismissed, queued, applying, left}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	// A card that waits in another project's chat.
	other, done, err := service.open("prj_other", "")
	if err != nil {
		t.Fatal(err)
	}
	other.Actions = []Action{waitingCard("act_elsewhere", "Elsewhere", now)}
	if err := service.write(other); err != nil {
		t.Fatal(err)
	}
	done()
	runningTurn(t, service, "prj_test", "att_1")

	for id, why := range map[string]string{
		"act_applied":   "already settled",
		"act_dismissed": "already settled",
		"act_queued":    "queued",
		"act_taken":     "being applied",
		"act_elsewhere": "no card with that ID waits in this chat",
		"act_nowhere":   "no card with that ID waits in this chat",
	} {
		if _, err := service.Act(t.Context(), "att_1", withdrawal(id)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), why) {
			t.Fatalf("withdrawing %s = %v, want %q", id, err, why)
		}
	}
	// One she took that a hard limit left for the user is a waiting card.
	if result, err := service.Act(t.Context(), "att_1", withdrawal("act_left")); err != nil || !strings.HasPrefix(result, "Withdrawn:") {
		t.Fatalf("withdrawing the card left for the user = %q, %v", result, err)
	}
	if _, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
		Type: featureartifact.AssistantWithdrawCard, CardID: "act_left", Reason: "Once more, in other words."}); err != nil {
		// The same card again is the same act, whatever the reason.
		t.Fatalf("repeat = %v", err)
	}

	after, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range after.Actions {
		if withdrawn := action.ID == "act_left"; action.Withdrawn != withdrawn || (withdrawn && action.LeftForUser) {
			t.Fatalf("action %s = %+v", action.ID, action)
		}
	}
	elsewhere, err := service.read("prj_other")
	if err != nil {
		t.Fatal(err)
	}
	if elsewhere.Actions[0].Status != ActionProposed {
		t.Fatalf("another chat's card was touched: %+v", elsewhere.Actions[0])
	}
}

// A withdrawal listed at the end of her turn is applied as her tool's is,
// in a turn events woke too, and one that cannot be is told to her.
func TestAWithdrawalListedAtTheEndOfHerTurn(t *testing.T) {
	service, _ := newTestService(t)
	now := service.now()
	stored := record{Conversation: Conversation{Scope: "prj_test", Actions: []Action{waitingCard("act_old", "Old", now)}}}
	stored.LastTurn = &turnInput{Role: "event"}
	if refused := service.admit(t.Context(), &stored, withdrawal("act_old"), "act_new", "msg_reply", now); refused != "" {
		t.Fatalf("refused: %s", refused)
	}
	if len(stored.Actions) != 1 || !stored.Actions[0].Withdrawn || stored.Actions[0].Status != ActionDismissed {
		t.Fatalf("actions = %+v", stored.Actions)
	}
	if refused := service.admit(t.Context(), &stored, withdrawal("act_old"), "act_new", "msg_reply", now); !strings.Contains(refused, "already withdrew") {
		t.Fatalf("a second withdrawal = %q", refused)
	}
}

// A card she withdrew is not the user turning work down: its work order's
// events still reach her.
func TestAWithdrawnCardDoesNotSilenceItsWorkOrder(t *testing.T) {
	card := waitingCard("act_1", "Continue it", time.Now())
	card.WorkOrderID, card.Status = "fea_1", ActionDismissed
	if !(record{Conversation: Conversation{Actions: []Action{card}}}).handles("fea_1") {
		t.Fatal("a card the user dismissed no longer counts as handled")
	}
	card.Withdrawn = true
	if (record{Conversation: Conversation{Actions: []Action{card}}}).handles("fea_1") {
		t.Fatal("a card she withdrew counts as the user turning it down")
	}
}

// A card that still waits is told to her with its ID however many actions
// came after it; settled ones that old are not.
func TestOldWaitingCardsAreToldToHer(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	actions := []Action{waitingCard("act_old", "Make the Download button blue", start)}
	gone := waitingCard("act_gone", "Long settled", start)
	gone.Status = ActionApplied
	actions = append(actions, gone)
	for index := range recentActionLimit + 2 {
		later := waitingCard(fmt.Sprintf("act_later_%d", index), fmt.Sprintf("Later %d", index), start.Add(30*24*time.Hour))
		later.Status = ActionApplied
		actions = append(actions, later)
	}
	text := recentActions(actions, nil)
	for _, want := range []string{
		`- "Make the Download button blue" at 1 Dec 2026 09:30 UTC: waiting for the user's approval (card act_old)`,
		"older cards of yours that still wait",
		"withdraw_card with its card_id", "Never ask the user to dismiss a card for you.",
		`"Later 9"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"Long settled", `"Later 1"`} {
		if strings.Contains(text, not) {
			t.Fatalf("%q is told though it is old and settled:\n%s", not, text)
		}
	}
	if strings.Index(text, "act_old") > strings.Index(text, "Later 9") {
		t.Fatalf("the old card is not first:\n%s", text)
	}
	// Nothing old waits: the list reads as it always did.
	// Nor is she told of withdrawing while no card waits.
	if text := recentActions(actions[1:], nil); strings.Contains(text, "older cards") || strings.Contains(text, "Dec 2026") ||
		strings.Contains(text, "withdraw_card") {
		t.Fatalf("no old card waits, yet:\n%s", text)
	}
}

// In a workspace's chat and her own, a withdrawal names no project: the
// card is the chat's, whatever project it acts on.
func TestAWithdrawalNeedsNoProject(t *testing.T) {
	action := withdrawal("act_1")
	if may, needs := InGroup(action); !may || needs {
		t.Fatalf("a workspace's chat: may %v, needs a project %v", may, needs)
	}
	if may, needs := Carries(TopLevel, action); !may || needs {
		t.Fatalf("her own chat: may %v, needs a project %v", may, needs)
	}
}
