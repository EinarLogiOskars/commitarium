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
}

// A retry of the prompt keeps what her tool did: the same action again is a
// repeat, the retry's brief says what was done, and the cards show while the
// retry waits.
func TestMaykasToolActionsSurviveARetry(t *testing.T) {
	service, _ := newTestService(t)
	runningTurn(t, service, "prj_test", "att_1")
	applied := 0
	service.SetApplyNow(applyAs(t, service, &applied))
	create := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Title: "Dark mode", Take: true}
	if _, err := service.Act(t.Context(), "att_1", create); err != nil {
		t.Fatal(err)
	}

	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Messages = append(stored.Messages, Message{ID: "msg_user", Role: "user", Text: "Add dark mode."})
	service.failTurn(&stored, failureTransient, "the worker restarted", service.now())
	if stored.Status != StatusRunning || stored.Actions[0].MessageID != "msg_user" {
		t.Fatalf("status %s, card under %q", stored.Status, stored.Actions[0].MessageID)
	}
	if note := stored.alreadyActed(); !strings.Contains(note, "Applied:") {
		t.Fatalf("retry note = %q", note)
	}
	stored.AttemptID = "att_2"
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()

	create.Take = false
	if _, err := service.Act(t.Context(), "att_2", create); err != nil || applied != 1 {
		t.Fatalf("the retry acted again: %v (applied %d)", err, applied)
	}
	if stored, err = service.read("prj_test"); err != nil || len(stored.Actions) != 1 {
		t.Fatalf("actions = %+v, %v", stored.Actions, err)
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

// Her turns run with her act tool, and her brief says it is hers to use.
func TestMaykasTurnsCarryHerTool(t *testing.T) {
	service, worker := newTestService(t)
	if _, err := service.Send(t.Context(), "prj_test", "Add dark mode.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	put := worker.puts[len(worker.puts)-1]
	if !put.Tools || !strings.Contains(put.Instructions, "Your act tool") {
		t.Fatalf("tools = %v, brief has the tool: %v", put.Tools, strings.Contains(put.Instructions, "Your act tool"))
	}
}

// A card there is only one of at a time gives way to a newer one of its
// kind from a later reply: the older has no buttons in the chat, so it stops
// waiting. Cards of the same reply stand side by side.
func TestANewerCardReplacesTheOneBeforeIt(t *testing.T) {
	service, _ := newTestService(t)
	runningTurn(t, service, "prj_test", "att_1")
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{ID: "old", MessageID: "msg_before", Status: ActionProposed,
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantSetUpPreview, Reason: "It does not open"}})
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	for _, guidance := range []string{"Open the home page", "Open the sign-in page"} {
		result, err := service.Act(t.Context(), "att_1", featureartifact.AssistantAction{
			Type: featureartifact.AssistantSetUpPreview, Reason: "It does not open", Guidance: guidance})
		if err != nil || !strings.HasPrefix(result, "Waiting for the user's approval") {
			t.Fatalf("act = %q, %v", result, err)
		}
	}
	after, err := service.read("prj_test")
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Actions) != 3 || after.Actions[0].Status != ActionDismissed ||
		after.Actions[0].Result != "A newer proposal replaced it." ||
		after.Actions[1].Status != ActionProposed || after.Actions[2].Status != ActionProposed {
		t.Fatalf("actions = %+v", after.Actions)
	}
}
