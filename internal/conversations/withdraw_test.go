package conversations

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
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

// Only a card that waits for the user, where her chat reaches, can be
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
	// With a goal on, the watcher applies a card she did not mark take: it
	// is tried, and not left for the user, while its apply runs.
	tried := waitingCard("act_tried", "The goal's, being applied", now)
	tried.AutoTried = true
	left := waitingCard("act_left", "Left for the user", now)
	left.Take, left.LeftForUser, left.LeftReason = true, true, "a premium model needs your approval."

	stored, done, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	stored.Actions = []Action{applied, dismissed, queued, applying, tried, left}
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
		"act_tried":     "being applied",
		"act_elsewhere": "no card with that ID waits where this chat reaches",
		"act_nowhere":   "no card with that ID waits where this chat reaches",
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
	// Again is the same act: nothing changes, and nothing is refused.
	later := now.Add(time.Minute)
	if refused := service.admit(t.Context(), &stored, withdrawal("act_old"), "act_new", "msg_reply", later); refused != "" ||
		!stored.Actions[0].UpdatedAt.Equal(now) {
		t.Fatalf("a second withdrawal = %q, card %+v", refused, stored.Actions[0])
	}
	// One she cannot reach is told to her by what it was.
	refused := service.admit(t.Context(), &stored, withdrawal("act_gone"), "act_new", "msg_reply", now)
	if !strings.Contains(refused, "no card with that ID") || actionName(withdrawal("act_gone")) != "your withdrawal of card act_gone" {
		t.Fatalf("a card that is not there = %q, named %q", refused, actionName(withdrawal("act_gone")))
	}
}

// A card she withdrew because the work went another way is not the user
// turning work down: its work order is hers to look at again. One she
// withdrew on the user's no keeps that no.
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
	card.OnUsersNo = true
	if !(record{Conversation: Conversation{Actions: []Action{card}}}).handles("fea_1") {
		t.Fatal("a card she withdrew on the user's no is offered again")
	}
	// The no is kept from her action onto the card.
	waits := waitingCard("act_2", "Start it", time.Now())
	stored := record{Conversation: Conversation{Actions: []Action{waits}}}
	if refused := stored.withdraw("act_2", "They do not want it.", true, time.Now()); refused != "" || !stored.Actions[0].OnUsersNo {
		t.Fatalf("withdrawn on the user's no: %q, %+v", refused, stored.Actions[0])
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
		"older cards of yours that still wait", "set user_said_no when the user turned its work down",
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
	// An old card among the latest says its day too.
	recent := waitingCard("act_recent", "Old but among the latest", start)
	if text := recentActions([]Action{recent}, nil); !strings.Contains(text, "at 1 Dec 2026 09:30 UTC") {
		t.Fatalf("no day on an old card among the latest:\n%s", text)
	}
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

// seedIn adds actions to one chat of a scope.
func seedIn(t *testing.T, service *Service, scope, chat string, actions ...Action) {
	t.Helper()
	stored, done, err := service.open(scope, chat)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	stored.Actions = append(stored.Actions, actions...)
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
}

// statusOf reads a card's status from its chat.
func statusOf(t *testing.T, service *Service, scope, chat, cardID string) Action {
	t.Helper()
	stored, err := service.readChat(scope, chat)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range stored.Actions {
		if action.ID == cardID {
			return action
		}
	}
	t.Fatalf("no card %s in %s/%s", cardID, scope, chat)
	return Action{}
}

// Her turn is told the cards that wait in the other chats it reaches, and
// withdraws them from where she is: a project's chat the project's other
// chats, a workspace's chat its projects' too, her own chat every chat. A
// chat she does not act in from there stays out of both.
func TestSheReachesTheWaitingCardsOfHerScope(t *testing.T) {
	service, _ := shopService(t)
	ctx, now := t.Context(), service.now()
	seedIn(t, service, "prj_api", MainChat, waitingCard("act_api_main", "Rate limits", now))
	second, err := service.CreateChat(ctx, "prj_api", "Pricing")
	if err != nil {
		t.Fatal(err)
	}
	loose, err := service.CreateChat(ctx, TopLevel, "An idea")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.chatFor(inOwnChat(ctx), TopLevel); err != nil {
		t.Fatal(err)
	}
	seedIn(t, service, "prj_api", second.Chat, waitingCard("act_api_second", "Price tiers", now),
		func() Action {
			settled := waitingCard("act_api_done", "Long done", now)
			settled.Status = ActionApplied
			return settled
		}())
	seedIn(t, service, "prj_ui", MainChat, waitingCard("act_ui", "Dark mode", now))
	seedIn(t, service, "prj_out", MainChat, waitingCard("act_out", "Elsewhere", now))
	seedIn(t, service, "grp_shop", MainChat, waitingCard("act_shop", "Shared sign-in", now))
	seedIn(t, service, TopLevel, loose.Chat, waitingCard("act_loose", "A new app", now))

	for _, from := range []struct {
		name, scope, chat string
		sees, misses      []string
	}{
		{"a project's chat", "prj_api", MainChat,
			[]string{"act_api_second"}, []string{"act_api_main", "act_api_done", "act_ui", "act_out", "act_shop", "act_loose"}},
		{"a workspace's chat", "grp_shop", MainChat,
			[]string{"act_api_main", "act_api_second", "act_ui"}, []string{"act_shop", "act_out", "act_loose", "act_api_done"}},
		{"her own chat", TopLevel, OwnChat,
			[]string{"act_api_main", "act_api_second", "act_ui", "act_out", "act_shop", "act_loose"}, []string{"act_api_done"}},
		{"a loose chat", TopLevel, loose.Chat, nil,
			[]string{"act_api_main", "act_ui", "act_out", "act_shop", "act_loose"}},
	} {
		stored, err := service.readChat(from.scope, from.chat)
		if err != nil {
			t.Fatal(err)
		}
		text := service.waitingElsewhere(ctx, stored)
		for _, id := range from.sees {
			if !strings.Contains(text, "card "+id+",") {
				t.Fatalf("%s is not told of %s:\n%s", from.name, id, text)
			}
		}
		for _, id := range from.misses {
			if strings.Contains(text, id) {
				t.Fatalf("%s is told of %s:\n%s", from.name, id, text)
			}
			// What it is not told of, it cannot withdraw either, unless
			// the card is its own chat's.
			if stored.holds(id) {
				continue
			}
			if refused := service.withdrawCard(ctx, &stored, withdrawal(id), now); !strings.Contains(refused, "no card with that ID") &&
				!strings.Contains(refused, "already settled") {
				t.Fatalf("%s withdrew %s: %q", from.name, id, refused)
			}
		}
	}
	if text := service.waitingElsewhere(ctx, record{Conversation: Conversation{Scope: "prj_api", Chat: MainChat}}); !strings.Contains(text,
		"in the chat “Pricing”") || !strings.Contains(text, "withdraw_card") {
		t.Fatalf("the card's chat is not named:\n%s", text)
	}
	for id, at := range map[string]string{"act_out": "prj_out", "act_ui": "prj_ui", "act_loose": TopLevel} {
		chat := MainChat
		if at == TopLevel {
			chat = loose.Chat
		}
		if card := statusOf(t, service, at, chat, id); card.Status != ActionProposed {
			t.Fatalf("%s was touched by a chat that does not reach it: %+v", id, card)
		}
	}

	// From the workspace's chat she withdraws a card of one of its
	// projects: it is settled in that project's chat, where the user's
	// buttons then find it no longer pending.
	shopChat, err := service.readChat("grp_shop", MainChat)
	if err != nil {
		t.Fatal(err)
	}
	if refused := service.withdrawCard(ctx, &shopChat, withdrawal("act_ui"), now); refused != "" {
		t.Fatalf("withdrawing a project's card from its workspace: %q", refused)
	}
	if card := statusOf(t, service, "prj_ui", MainChat, "act_ui"); card.Status != ActionDismissed || !card.Withdrawn ||
		card.Result != withdrawal("").Reason {
		t.Fatalf("card = %+v", card)
	}
	if _, err := service.Resolve(ctx, "prj_ui", "act_ui", ActionApplied, "", Created{}); !errors.Is(err, ErrNotPending) {
		t.Fatalf("the user's approval of the withdrawn card: %v", err)
	}
	// A chat that is busy is not waited on for ever.
	busy := service.chatLock("prj_api", second.Chat)
	busy.Lock()
	refused := service.withdrawCard(ctx, &shopChat, withdrawal("act_api_second"), now)
	busy.Unlock()
	if !strings.Contains(refused, "busy right now") {
		t.Fatalf("withdrawing from a chat that is held: %q", refused)
	}
	if card := statusOf(t, service, "prj_api", second.Chat, "act_api_second"); card.Status != ActionProposed {
		t.Fatalf("card = %+v", card)
	}
}

// Through her tool, a card of another chat of the project is withdrawn
// from the chat her turn runs in.
func TestHerToolWithdrawsACardOfAnotherChat(t *testing.T) {
	service, _ := newTestService(t)
	now := service.now()
	seedIn(t, service, "prj_test", MainChat, waitingCard("act_main", "In the first chat", now))
	second, err := service.CreateChat(t.Context(), "prj_test", "Pricing")
	if err != nil {
		t.Fatal(err)
	}
	stored, done, err := service.open("prj_test", second.Chat)
	if err != nil {
		t.Fatal(err)
	}
	stored.Status, stored.AttemptID = StatusRunning, "att_2"
	stored.LastTurn = &turnInput{Role: "user", Prompt: "We are going another way."}
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	done()
	for range 2 {
		// The second call is a provider's retry: the same answer.
		if result, err := service.Act(t.Context(), "att_2", withdrawal("act_main")); err != nil || result != withdrawnOutcome {
			t.Fatalf("act = %q, %v", result, err)
		}
	}
	if card := statusOf(t, service, "prj_test", MainChat, "act_main"); !card.Withdrawn {
		t.Fatalf("card = %+v", card)
	}
	if after, err := service.readChat("prj_test", second.Chat); err != nil || len(after.Actions) != 0 {
		t.Fatalf("the withdrawal became a card where she was: %+v, %v", after.Actions, err)
	}
}

// The one thing the server settles by itself: a waiting card to create the
// work order of a plan item that got one by another route. Nothing else
// about a card is compared.
func TestACardForAPlanItemThatHasAWorkOrderSettles(t *testing.T) {
	service, _ := newTestService(t)
	service.config.Projects = gapProjects{}
	service.config.Visions = &visionStub{plan: featureartifact.VisionPlan{Priorities: []featureartifact.VisionPriority{{
		Level: 0, Items: []featureartifact.VisionItem{
			{ID: "blue", Title: "Blue button", FeatureID: "fea_blue"},
			{ID: "closed", Title: "Closed", FeatureID: "fea_closed"},
			{ID: "merged", Title: "Merged", FeatureID: "fea_merged"},
			{ID: "open", Title: "Open"},
		},
	}}}}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_blue", Title: "Make the button blue", State: feature.StateImplementing},
		{ID: "fea_merged", Title: "Sign in", State: feature.StateCompleted},
		{ID: "fea_closed", Title: "Given up", State: feature.StateCancelled},
		{ID: "fea_card", Title: "Made by a card", State: feature.StateImplementing},
		{ID: "fea_replaced", Title: "Stuck", State: feature.StateImplementing},
	}}
	create := func(id, title, item string) Action {
		return Action{ID: id, Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCreateWorkOrder, Reason: "Next", Title: title, VisionItemID: item}}
	}
	applied := create("act_made", "Made by a card", "carded")
	applied.Status, applied.WorkOrderID = ActionApplied, "fea_card"
	replaced := create("act_stuck", "Stuck", "redo")
	replaced.Status, replaced.WorkOrderID = ActionApplied, "fea_replaced"
	inFlight := create("act_flight", "Being applied", "blue")
	inFlight.AutoTried = true
	// One autopilot tried and left for the user is theirs to decide.
	left := create("act_left", "Left for the user", "blue")
	left.AutoTried, left.LeftForUser, left.LeftReason = true, true, "a premium model needs your approval."
	seedIn(t, service, "prj_test", "",
		create("act_blue", "Make the Download button blue", "blue"),
		create("act_closed", "Try it again", "closed"),
		// A merged work order leaves its item free for a follow-up.
		create("act_follow_up", "Sign in still is not right", "merged"),
		create("act_open", "Nothing there yet", "open"),
		create("act_same_title", "Make the button blue", ""),
		applied, create("act_second", "The same item again", "carded"),
		replaced, create("act_redo", "Its replacement", "redo"),
		Action{ID: "act_close", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantCloseWorkOrder, Reason: "Stuck", WorkOrderID: "fea_replaced"}},
		inFlight, left,
		create("act_approving", "The user is approving it", "blue"),
	)
	// A card the user is approving this moment is left to their approval.
	done, err := service.BeginApproval(t.Context(), "prj_test", "act_approving")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.autopilotActions(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	stored, unlock, err := service.open("prj_test", "")
	if err != nil {
		t.Fatal(err)
	}
	refused := stored.withdraw("act_approving", "Not needed.", false, time.Now())
	unlock()
	if !strings.Contains(refused, "approving that card") {
		t.Fatalf("withdrawing a card under approval = %q", refused)
	}
	done()
	if _, err := service.autopilotActions(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"act_blue":   "No longer needed: its plan item already has “Make the button blue”.",
		"act_second": "No longer needed: its plan item already has “Made by a card”.",
		// Once the approval ended without applying it, it settles as any.
		"act_approving": "No longer needed: its plan item already has “Make the button blue”.",
	}
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range conversation.Actions {
		result, settles := want[action.ID]
		switch {
		case settles && (action.Status != ActionApplied || !action.Settled || action.Result != result):
			t.Errorf("%s did not settle: %+v", action.ID, action)
		case !settles && action.Settled:
			t.Errorf("%s settled: %q", action.ID, action.Result)
		}
	}
}

// Only the user's own message carries their no: a withdrawal in a turn an
// event woke frees the card's work, whatever it claims.
func TestAnEventTurnCannotSpeakTheUsersNo(t *testing.T) {
	service, _ := newTestService(t)
	now := time.Now()
	for _, test := range []struct {
		role string
		want bool
	}{{"user", true}, {"event", false}} {
		stored := record{Conversation: Conversation{Actions: []Action{waitingCard("act_1", "Start it", now)}},
			LastTurn: &turnInput{Role: test.role}}
		refused := service.admit(t.Context(), &stored, featureartifact.AssistantAction{
			Type: featureartifact.AssistantWithdrawCard, CardID: "act_1", Reason: "They said no.", UserSaidNo: true,
		}, "act_new", "msg_reply", now)
		if refused != "" || !stored.Actions[0].Withdrawn || stored.Actions[0].OnUsersNo != test.want {
			t.Errorf("in a %s turn: %q, %+v", test.role, refused, stored.Actions[0])
		}
	}
}
