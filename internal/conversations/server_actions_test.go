package conversations

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// proposeCards ends a turn on the user's message with these cards.
func proposeCards(t *testing.T, service *Service, worker *workerStub, actions ...featureartifact.AssistantAction) Conversation {
	t.Helper()
	if _, err := service.Send(t.Context(), "prj_test", "Please do it", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Cards.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: actions},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil || len(conversation.Actions) != len(actions) {
		t.Fatalf("after the turn = %+v err=%v", conversation, err)
	}
	return conversation
}

// hostApplies has a host run claim a waiting card and report how it went.
func hostApplies(t *testing.T, service *Service, hostRun, id string, result serveractions.Result) {
	t.Helper()
	if _, err := service.ClaimServerAction(t.Context(), id, hostRun); err != nil {
		t.Fatal(err)
	}
	if err := service.FinishServerAction(t.Context(), id, hostRun, result); err != nil {
		t.Fatal(err)
	}
}

func pendingEvents(t *testing.T, service *Service) []string {
	t.Helper()
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	return stored.PendingEvents
}

func actionOf(t *testing.T, service *Service, id string) Action {
	t.Helper()
	action, err := service.Action(t.Context(), "prj_test", id)
	if err != nil {
		t.Fatal(err)
	}
	return action
}

// The cards the user asked for go to the host at once, and Mayka hears
// once the last of the reply's has settled; one the server refused says why.
func TestAFailedServerCardWakesMayka(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantAddDomain, Reason: "Asked", Domain: "example.com", How: "wildcard", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	jobs, err := service.PendingServerActions(t.Context(), "run-1", 0)
	if err != nil || len(jobs) != 2 || conversation.Actions[0].Status != ActionApplying ||
		conversation.Actions[1].Status != ActionApplying || jobs[1].ProjectID != "prj_test" {
		t.Fatalf("queued = %+v, %v; actions %+v", jobs, err, conversation.Actions)
	}
	hostApplies(t, service, "run-1", conversation.Actions[1].ID, serveractions.Result{Outcome: "Deployed at notes.example.com."})
	if events := pendingEvents(t, service); len(events) != 0 {
		t.Fatalf("Mayka was woken while the reply's other change was still being applied: %+v", events)
	}
	hostApplies(t, service, "run-1", conversation.Actions[0].ID, serveractions.Result{
		Outcome: "*.example.com does not point at this server yet.", Failed: true,
	})
	if action := actionOf(t, service, conversation.Actions[0].ID); action.Status != ActionFailed ||
		action.Result != "Adding example.com. The server refused: *.example.com does not point at this server yet." {
		t.Fatalf("the failed card = %+v", action)
	}
	events := pendingEvents(t, service)
	if len(events) != 1 || !strings.Contains(events[0], "does not point at this server yet") ||
		!strings.Contains(events[0], "Deployed at notes.example.com") {
		t.Fatalf("the settled changes did not wake Mayka once, with both outcomes: %+v", events)
	}
	if jobs, err := service.PendingServerActions(t.Context(), "run-1", 0); err != nil || len(jobs) != 0 {
		t.Fatalf("jobs left = %+v, %v", jobs, err)
	}
}

// A card the user approves by hand goes to the host too, once, and needs
// no word from Mayka when it goes through.
func TestAnAskedChangeThatWentThroughWakesMayka(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantSetAppAccess, Reason: "Her idea", App: "notes.example.com", How: "public"},
	)
	access := conversation.Actions[1].ID
	if conversation.Actions[1].Status != ActionProposed {
		t.Fatalf("her own idea was applied: %+v", conversation.Actions[1])
	}
	if _, err := service.ApplyOnHost(t.Context(), "prj_test", access); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyOnHost(t.Context(), "prj_test", access); !errors.Is(err, ErrNotPending) {
		t.Fatalf("approved twice: %v", err)
	}
	if _, err := service.Resolve(t.Context(), "prj_test", access, ActionDismissed, "", Created{}); !errors.Is(err, ErrNotPending) {
		t.Fatalf("a card being applied was dismissed: %v", err)
	}
	hostApplies(t, service, "run-1", access, serveractions.Result{Outcome: "notes.example.com is now open to anyone."})
	hostApplies(t, service, "run-1", conversation.Actions[0].ID, serveractions.Result{Outcome: "Deployed at notes.example.com."})
	events := pendingEvents(t, service)
	if len(events) != 1 || !strings.Contains(events[0], "went through") || strings.Contains(events[0], "open to anyone") {
		t.Fatalf("the asked change did not wake Mayka alone: %+v", events)
	}
}

// What removes, stops or hides something, or turns Homelab, waits for the
// user even when asked; an asked deploy to an address may not move one.
func TestOnlySafeAskedCardsApplyAtOnce(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantSetHomelab, Reason: "Asked", How: "on", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantSetAppsPage, Reason: "Asked", How: "off", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantListOnAppsPage, Reason: "Asked", How: "hide", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Domain: "example.com", Name: "notes", Asked: true},
	)
	for _, action := range conversation.Actions[:3] {
		if action.Status != ActionProposed {
			t.Fatalf("%s applied at once", action.Type)
		}
	}
	jobs, err := service.PendingServerActions(t.Context(), "run-1", 0)
	if err != nil || len(jobs) != 1 || !jobs[0].KeepAddress || jobs[0].Domain != "example.com" || jobs[0].Name != "notes" {
		t.Fatalf("queued = %+v, %v", jobs, err)
	}
	// It would move the app: back to the user, and Mayka hears it waits.
	hostApplies(t, service, "run-1", jobs[0].ID, serveractions.Result{
		NeedsApproval: true, Outcome: "It moves the app from old.example.com; it waits for your approval.",
	})
	action := actionOf(t, service, jobs[0].ID)
	if action.Status != ActionProposed || !action.LeftForUser || !strings.Contains(action.LeftReason, "old.example.com") {
		t.Fatalf("the deploy = %+v", action)
	}
	if events := pendingEvents(t, service); len(events) != 1 || !strings.Contains(events[0], "waits for the user's approval") {
		t.Fatalf("events = %+v", events)
	}
	// Approved by hand, it may move the app.
	if _, err := service.ApplyOnHost(t.Context(), "prj_test", jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if jobs, err := service.PendingServerActions(t.Context(), "run-1", 0); err != nil || len(jobs) != 1 || jobs[0].KeepAddress {
		t.Fatalf("approved = %+v, %v", jobs, err)
	}
}

// A card held by a host run that restarted fails, and is never applied
// again; one that waited an hour for a host that never came fails too.
func TestServerCardsApplyAtMostOnce(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantInstallAuthentik, Reason: "Asked", Domain: "example.com", Asked: true},
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	authentik, deploy := conversation.Actions[0].ID, conversation.Actions[1].ID
	if _, err := service.ClaimServerAction(t.Context(), authentik, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ClaimServerAction(t.Context(), authentik, "run-2"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("claimed twice: %v", err)
	}
	jobs, err := service.PendingServerActions(t.Context(), "run-2", 0)
	if err != nil || len(jobs) != 1 || jobs[0].ID != deploy {
		t.Fatalf("after a restart = %+v, %v", jobs, err)
	}
	if action := actionOf(t, service, authentik); action.Status != ActionFailed ||
		!strings.Contains(action.Result, "The server restarted while applying this") {
		t.Fatalf("the card held by the earlier run = %+v", action)
	}
	if err := service.FinishServerAction(t.Context(), authentik, "run-1", serveractions.Result{Outcome: "late"}); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNotPending) {
		t.Fatalf("the earlier run reported it: %v", err)
	}

	later := time.Now().UTC().Add(serverWaitLimit + time.Minute)
	service.now = func() time.Time { return later }
	if jobs, err := service.PendingServerActions(t.Context(), "run-2", 0); err != nil || len(jobs) != 0 {
		t.Fatalf("an hour later = %+v, %v", jobs, err)
	}
	if action := actionOf(t, service, deploy); action.Status != ActionFailed ||
		action.Result != "Deploying the latest version for visitors. "+hostNotRunning {
		t.Fatalf("the card nobody applied = %+v", action)
	}
}

// A result the coordinator stopped before showing is shown once it
// starts again, and a host waiting for cards hears of a new one at once.
func TestServerCardsSurviveTheCoordinator(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	id := conversation.Actions[0].ID
	if _, err := service.ClaimServerAction(t.Context(), id, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.serverActions.Finish(id, "run-1", serveractions.Result{Outcome: "Deployed."}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := service.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, service, id); action.Status != ActionApplied || action.Result != "Deploying the latest version for visitors. Deployed." {
		t.Fatalf("the card = %+v", action)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waited := make(chan []serveractions.Job, 1)
	go func() {
		jobs, _ := service.PendingServerActions(ctx, "run-1", 5*time.Second)
		waited <- jobs
	}()
	time.Sleep(50 * time.Millisecond)
	hand := proposeCardsAgain(t, service, worker)
	select {
	case jobs := <-waited:
		if len(jobs) != 1 || jobs[0].ID != hand {
			t.Fatalf("the waiting host got %+v", jobs)
		}
	case <-ctx.Done():
		t.Fatal("the waiting host did not hear of the new card")
	}
}

// proposeCardsAgain has Mayka propose a card on the user's next message,
// and approves it, answering its ID.
func proposeCardsAgain(t *testing.T, service *Service, worker *workerStub) string {
	t.Helper()
	if _, err := service.Send(t.Context(), "prj_test", "Turn Homelab on", "msg-2"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "A card.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantSetHomelab, Reason: "Asked", How: "on", Asked: true},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil {
		t.Fatal(err)
	}
	id := conversation.Actions[len(conversation.Actions)-1].ID
	if _, err := service.ApplyOnHost(t.Context(), "prj_test", id); err != nil {
		t.Fatal(err)
	}
	return id
}
