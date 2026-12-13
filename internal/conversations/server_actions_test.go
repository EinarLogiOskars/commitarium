package conversations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// Deleting a project queues one job for the host, with no card: a repeat
// of the delete queues none, and its result touches no chat.
func TestForgettingAProjectIsOneJobWithNoCard(t *testing.T) {
	service, _ := newTestService(t)
	for range 2 {
		if err := service.ForgetProjectOnHost(t.Context(), "prj_gone"); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := service.PendingServerActions(t.Context(), "run-1", 0)
	if err != nil || len(jobs) != 1 || jobs[0].ID != "forget:prj_gone" || jobs[0].Type != ForgetProject ||
		jobs[0].ProjectID != "prj_gone" || jobs[0].Scope != "" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	if _, err := service.ClaimServerAction(t.Context(), jobs[0].ID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if err := service.FinishServerAction(t.Context(), jobs[0].ID, "run-1", serveractions.Result{Outcome: "Removed."}); err != nil {
		t.Fatal(err)
	}
	if left, err := service.serverActions.List(); err != nil || len(left) != 0 {
		t.Fatalf("left = %+v, %v", left, err)
	}
	if err := service.ForgetProjectOnHost(t.Context(), "prj_gone"); err != nil {
		t.Fatal(err)
	}
	if left, _ := service.serverActions.List(); len(left) != 0 {
		t.Fatalf("queued again: %+v", left)
	}
}

// A forget job that failed, or was cut off by a restart, is queued again a
// while later, a few times; it never times out waiting for the host.
func TestAFailedForgetJobIsTriedAgain(t *testing.T) {
	service, _ := newTestService(t)
	now := time.Now().UTC()
	service.now = func() time.Time { return now }
	if err := service.ForgetProjectOnHost(t.Context(), "prj_gone"); err != nil {
		t.Fatal(err)
	}
	for attempt := range maxCardlessAttempts {
		jobs, err := service.PendingServerActions(t.Context(), "run-1", 0)
		if err != nil || len(jobs) != 1 || jobs[0].Attempts != attempt {
			t.Fatalf("try %d: jobs = %+v, %v", attempt, jobs, err)
		}
		if _, err := service.ClaimServerAction(t.Context(), jobs[0].ID, "run-1"); err != nil {
			t.Fatal(err)
		}
		if err := service.FinishServerAction(t.Context(), jobs[0].ID, "run-1", serveractions.Result{Outcome: "Docker is down.", Failed: true}); err != nil {
			t.Fatal(err)
		}
		if jobs, _ := service.PendingServerActions(t.Context(), "run-1", 0); len(jobs) != 0 {
			t.Fatalf("try %d: handed out again at once: %+v", attempt, jobs)
		}
		// Later than the wait, and than the hour a card waits.
		now = now.Add(2 * serverWaitLimit)
	}
	if jobs, err := service.serverActions.List(); err != nil || len(jobs) != 0 {
		t.Fatalf("after the last try = %+v, %v", jobs, err)
	}
}

// Recording the same failed forget job twice queues it again once.
func TestAFailedForgetJobRecordedTwiceIsQueuedOnce(t *testing.T) {
	service, _ := newTestService(t)
	if err := service.ForgetProjectOnHost(t.Context(), "prj_gone"); err != nil {
		t.Fatal(err)
	}
	now := service.now()
	if _, err := service.serverActions.Claim("forget:prj_gone", "run-1", now); err != nil {
		t.Fatal(err)
	}
	done, err := service.serverActions.Finish("forget:prj_gone", "run-1", serveractions.Result{Outcome: "Docker is down.", Failed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := service.recordServerAction(t.Context(), done); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := service.serverActions.List()
	if err != nil || len(jobs) != 1 || jobs[0].Status != serveractions.Pending || jobs[0].Attempts != 1 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
}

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
		action.Result != "Deploying the latest version for visitors. "+serverTexts.notRunning {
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
	// The coordinator stopped before showing it; a new one starts on the
	// same files.
	service, err := NewService(service.config)
	if err != nil {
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

// The host may finish a card before the chat that holds it is written: the
// result waits for the card instead of being dropped, and a card the host
// finished is never queued again, even if a turn writes it applying again.
func TestTheHostMayFinishBeforeTheCardIsWritten(t *testing.T) {
	service, _ := newTestService(t)
	if _, err := service.Send(t.Context(), "prj_test", "Deploy it", "msg-1"); err != nil {
		t.Fatal(err)
	}
	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := stored.Chat
	done()
	job := serveractions.Job{ID: "act_early", Scope: "prj_test", Chat: chat, Type: string(featureartifact.AssistantDeployApp)}
	if err := service.serverActions.Add(job, time.Now()); err != nil {
		t.Fatal(err)
	}
	hostApplies(t, service, "run-1", job.ID, serveractions.Result{Outcome: "Deployed."})
	if known, err := service.serverActions.Known(job.ID); err != nil || !known {
		t.Fatalf("the result was dropped before its card was written: %v, %v", known, err)
	}

	writeCard := func() {
		t.Helper()
		stored, done, err := service.open("prj_test", chat)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		stored.Actions = slices.DeleteFunc(stored.Actions, func(action Action) bool { return action.ID == job.ID })
		stored.Actions = append(stored.Actions, Action{
			ID: job.ID, Status: ActionApplying, UpdatedAt: service.now(),
			AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
		})
		if err := service.write(stored); err != nil {
			t.Fatal(err)
		}
	}
	writeCard()
	if err := service.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, service, job.ID); action.Status != ActionApplied || action.Result != "Deploying the latest version for visitors. Deployed." {
		t.Fatalf("the card = %+v", action)
	}

	// A turn written again (its first write failed) names the card again.
	writeCard()
	if jobs, err := service.PendingServerActions(t.Context(), "run-1", 0); err != nil || len(jobs) != 0 {
		t.Fatalf("a finished card was queued again: %+v, %v", jobs, err)
	}
}

// A card applying with no job, as after a crash between writing it and
// queueing it, fails after a short while instead of applying forever.
func TestALostServerCardFails(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	id := conversation.Actions[0].ID
	if err := service.serverActions.Remove(id, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	service.failLostServerActions()
	if action := actionOf(t, service, id); action.Status != ActionApplying {
		t.Fatalf("failed within the grace period: %+v", action)
	}
	later := time.Now().UTC().Add(lostGrace + time.Minute)
	service.now = func() time.Time { return later }
	service.failLostServerActions()
	if action := actionOf(t, service, id); action.Status != ActionFailed || !strings.Contains(action.Result, lostText) {
		t.Fatalf("the lost card = %+v", action)
	}
}

// A host that stops saying it applies a card fails it after five minutes;
// one that keeps saying so keeps it. On the user's computer, the words say
// the app was closed.
func TestAHostThatStopsBeatingFailsItsCard(t *testing.T) {
	service, worker := newTestService(t)
	if err := service.SetServerFacts(ServerFacts{Place: PlaceComputer, Text: "No server."}); err != nil {
		t.Fatal(err)
	}
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	id := conversation.Actions[0].ID
	if _, err := service.ClaimServerAction(t.Context(), id, "run-1"); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC()
	at := start.Add(4 * time.Minute)
	service.now = func() time.Time { return at }
	if err := service.BeatServerAction(t.Context(), id, "run-1"); err != nil {
		t.Fatal(err)
	}
	at = start.Add(8 * time.Minute)
	if err := service.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, service, id); action.Status != ActionApplying {
		t.Fatalf("a beating host lost its card: %+v", action)
	}
	at = start.Add(10 * time.Minute)
	if err := service.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, service, id); action.Status != ActionFailed || !strings.Contains(action.Result, "The Commitarium app was closed") {
		t.Fatalf("the card = %+v", action)
	}
}

// A deploy Mayka takes on her own, woken by an event, applies at once only
// to the address the app has: any address change waits for the user.
func TestADeployOnHerOwnKeepsTheAddress(t *testing.T) {
	service, worker := newTestService(t)
	if err := service.Wake(t.Context(), "prj_test", "Note", "Work merged."); err != nil {
		t.Fatal(err)
	}
	if err := service.wakeChats(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Deploying.",
		AssistantTurn: &featureartifact.AssistantTurn{Actions: []featureartifact.AssistantAction{
			{Type: featureartifact.AssistantDeployApp, Reason: "Merged", Asked: true},
			{Type: featureartifact.AssistantDeployApp, Reason: "Merged", Domain: "example.com", Name: "new", Asked: true},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil || len(conversation.Actions) != 2 {
		t.Fatalf("after the event = %+v, %v", conversation, err)
	}
	if conversation.Actions[0].Status != ActionApplying || conversation.Actions[1].Status != ActionProposed {
		t.Fatalf("cards = %+v", conversation.Actions)
	}
}

// A chat whose card is being applied does not move: its result comes back
// to the chat where the host was told it is.
func TestAChatApplyingACardDoesNotMove(t *testing.T) {
	service, _ := newTestService(t)
	loose, err := service.CreateChat(t.Context(), TopLevel, "")
	if err != nil {
		t.Fatal(err)
	}
	stored, done, err := service.open(TopLevel, loose.Chat)
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = append(stored.Actions, Action{
		ID: "act_moving", Status: ActionApplying, UpdatedAt: service.now(),
		AssistantAction: featureartifact.AssistantAction{Type: featureartifact.AssistantAddDomain, Reason: "Asked", Domain: "example.com", Asked: true},
	})
	err = service.write(stored)
	done()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.MoveChat(t.Context(), TopLevel, loose.Chat, "prj_test"); !errors.Is(err, ErrBusy) ||
		!strings.Contains(err.Error(), "still being applied") {
		t.Fatalf("a chat applying a card moved: %v", err)
	}
	hostApplies(t, service, "run-1", "act_moving", serveractions.Result{Outcome: "Added."})
	if _, err := service.MoveChat(t.Context(), TopLevel, loose.Chat, "prj_test"); err != nil {
		t.Fatalf("the chat did not move once its card was done: %v", err)
	}
}

// Heartbeats the host could not send while the coordinator was down do not
// fail its card: they count from when the coordinator started.
func TestACoordinatorOutageDoesNotFailACard(t *testing.T) {
	service, worker := newTestService(t)
	conversation := proposeCards(t, service, worker,
		featureartifact.AssistantAction{Type: featureartifact.AssistantDeployApp, Reason: "Asked", Asked: true},
	)
	id := conversation.Actions[0].ID
	start := time.Now().UTC()
	service.now = func() time.Time { return start.Add(-20 * time.Minute) }
	if _, err := service.ClaimServerAction(t.Context(), id, "run-1"); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewService(service.config)
	if err != nil {
		t.Fatal(err)
	}
	at := start.Add(time.Minute)
	restarted.now = func() time.Time { return at }
	if err := restarted.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, restarted, id); action.Status != ActionApplying {
		t.Fatalf("failed right after the coordinator started: %+v", action)
	}
	at = start.Add(heartbeatLimit + time.Minute)
	if err := restarted.sweepServerActions(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if action := actionOf(t, restarted, id); action.Status != ActionFailed {
		t.Fatalf("a silent host kept its card: %+v", action)
	}
}

// A new app's address is named after its project when the card names none.
func TestANewAppIsNamedAfterItsProject(t *testing.T) {
	for name, want := range map[string]string{
		"Dinner Dice":        "dinner-dice",
		"Vikan okkar!":       "vikan-okkar",
		"Þrautir og æfingar": "thrautir-og-aefingar",
		"***":                "",
	} {
		if got := addressNameOf(name); got != want {
			t.Errorf("addressNameOf(%q) = %q, want %q", name, got, want)
		}
	}
	if got := addressNameOf(strings.Repeat("ab ", 30)); len(got) > 40 || strings.HasSuffix(got, "-") {
		t.Errorf("long name = %q", got)
	}
}
