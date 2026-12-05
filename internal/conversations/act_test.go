package conversations

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// runningTurn makes the scope's chat run a turn with this attempt, started
// by the user's message.
func runningTurn(t *testing.T, service *Service, scope, attemptID string) {
	t.Helper()
	stored, done, err := service.open(scope, "")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	stored.Status, stored.AttemptID = StatusRunning, attemptID
	stored.LastTurn = &turnInput{Role: "user", Prompt: "Add dark mode and start it."}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
}

// applyAs stands in for the watcher's apply: it applies every taken action
// of the scope's chat, as a work order.
func applyAs(t *testing.T, service *Service, applied *int) func(context.Context, string) {
	return func(_ context.Context, scope string) {
		*applied++
		stored, done, err := service.open(scope, "")
		if err != nil {
			t.Error(err)
			return
		}
		defer done()
		for index := range stored.Actions {
			if taken(stored.Actions[index]) && stored.Actions[index].Status == ActionProposed {
				stored.Actions[index].Status, stored.Actions[index].WorkOrderID = ActionApplied, "fea_9"
			}
		}
		if err := service.write(stored); err != nil {
			t.Error(err)
		}
	}
}

func TestMaykasToolActsAtOnceAndOnce(t *testing.T) {
	service, _ := newTestService(t)
	runningTurn(t, service, "prj_test", "att_1")
	applied := 0
	service.SetApplyNow(applyAs(t, service, &applied))
	create := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Dark mode",
		Steps: "quick", Take: true}

	result, err := service.Act(t.Context(), "att_1", create)
	if err != nil || !strings.HasPrefix(result, "Applied:") || !strings.Contains(result, "fea_9") || applied != 1 {
		t.Fatalf("act = %q, %v (applied %d)", result, err, applied)
	}
	// The same call again, as a provider retry would send it: the same
	// answer, nothing applied twice.
	create.Reason = "said again"
	again, err := service.Act(t.Context(), "att_1", create)
	if err != nil || again != result || applied != 1 {
		t.Fatalf("repeat = %q, %v (applied %d)", again, err, applied)
	}
	asked, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
		Type: featureartifact.AssistantCloseWorkOrder, WorkOrderID: "fea_2"})
	if err != nil || !strings.HasPrefix(asked, "Waiting for the user's approval") {
		t.Fatalf("asked = %q, %v", asked, err)
	}
	if _, err := service.Act(t.Context(), "att_other", create); !errors.Is(err, ErrNotHerTurn) {
		t.Fatalf("another attempt acted: %v", err)
	}

	stored, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Actions) != 2 || !stored.actedOn(create) {
		t.Fatalf("actions = %+v acted = %+v", stored.Actions, stored.Acted)
	}
	stored.linkActed("msg_reply")
	for _, action := range stored.Actions {
		if action.MessageID != "msg_reply" {
			t.Fatalf("action %s is not under the turn's reply: %q", action.ID, action.MessageID)
		}
	}
	if stored.Acted != nil {
		t.Fatal("the turn's keys outlived it")
	}
}

func TestMaykasToolStopsWhenTheTurnEnds(t *testing.T) {
	service, _ := newTestService(t)
	runningTurn(t, service, "prj_test", "att_1")
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Status = StatusIdle
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Late", Take: true}); !errors.Is(err, ErrNotHerTurn) {
		t.Fatalf("a finished turn acted: %v", err)
	}
}

func TestMaykasToolHasACapPerTurn(t *testing.T) {
	service, _ := newTestService(t)
	runningTurn(t, service, "prj_test", "att_1")
	for index := 0; index < maxActsPerTurn; index++ {
		if _, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Title: "Item " + string(rune('a'+index))}); err != nil {
			t.Fatalf("call %d: %v", index, err)
		}
	}
	if _, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "One too many"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("past the cap: %v", err)
	}
}
