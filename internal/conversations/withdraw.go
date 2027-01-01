package conversations

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Withdrawn cards: a card Mayka made is hers to take back while it waits.
// The user said no, the work was done another way, or the direction
// changed, and the card would otherwise stay pinned until the user
// dismissed it for her. Her withdraw_card action does it at once, on the
// card itself, with her reason. She reaches the cards her chat reaches:
// a project's chat the project's other chats, a workspace's chat its own
// and its projects', and her own chat every chat. The server settles by
// itself only what it knows for certain (stale.go).

// withdrawnOutcome is her tool's answer to a withdrawal.
const withdrawnOutcome = "Withdrawn: the card no longer waits for the user, and shows that you withdrew it and why."

// notWaiting says why a card is not one she can withdraw, or "". Only a
// card that waits for the user goes: one queued, taken, or being applied
// by the watcher (with a goal on, also one she did not mark take) is the
// watcher's to finish, outside the chat's lock.
func notWaiting(action Action) string {
	switch {
	case action.Status == ActionDismissed && action.Withdrawn:
		// Again is the same act: nothing more to do.
		return ""
	case action.Status != ActionProposed:
		return "that card is already settled (" + string(action.Status) + "); only a card that still waits can be withdrawn"
	case action.Queued:
		return "that action is queued behind other work, not waiting for the user"
	case (taken(action) || action.AutoTried) && !action.LeftForUser:
		return "that action is being applied, not waiting for the user"
	}
	return ""
}

// holds reports whether the chat holds a card with this ID.
func (stored record) holds(cardID string) bool {
	return holdsCard(stored.Actions, cardID)
}

// withdraw takes back the chat's card with this ID, with her reason, and
// answers why it could not, or "". onNo keeps the user's no: the card's
// work is not offered again (handles).
func (stored *record) withdraw(cardID, reason string, onNo bool, at time.Time) string {
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != cardID {
			continue
		}
		if why := notWaiting(*action); why != "" || action.Withdrawn {
			return why
		}
		if stored.beingApproved(cardID) {
			return "the user is approving that card right now; it is no longer yours to withdraw"
		}
		action.Status, action.Withdrawn, action.OnUsersNo = ActionDismissed, true, onNo
		action.Result, action.UpdatedAt = reason, at
		action.LeftForUser, action.LeftReason = false, ""
		return ""
	}
	return noSuchCard
}

const noSuchCard = "no card with that ID waits where this chat reaches; card_id is the ID your turn shows after \"card\""

// withdrawCard applies her withdraw_card: on a card of the chat her turn
// runs in, which the caller holds, or of another chat she reaches from it,
// under that chat's own lock, so the user's buttons there find it settled.
func (service *Service) withdrawCard(
	ctx context.Context, stored *record, proposed featureartifact.AssistantAction, now time.Time,
) string {
	if stored.holds(proposed.CardID) {
		return stored.withdraw(proposed.CardID, proposed.Reason, proposed.UserSaidNo, now)
	}
	for _, chat := range service.reached(ctx, stored.Scope, stored.Chat) {
		if !holdsCard(chat.Actions, proposed.CardID) {
			continue
		}
		// Her turn holds its own chat: the other is only taken when free,
		// so two turns reaching for each other's chats cannot wait on each
		// other for ever.
		lock := service.chatLock(chat.Scope, chat.ID)
		locked := false
		for try := 0; try < lockTries && !locked; try++ {
			if locked = lock.TryLock(); !locked {
				time.Sleep(lockPause)
			}
		}
		if !locked {
			return "that card's chat is busy right now; withdraw it again in a moment"
		}
		other, err := service.readChat(chat.Scope, chat.ID)
		if err != nil {
			lock.Unlock()
			return "that card's chat could not be read now; withdraw it again in a moment"
		}
		refusal := other.withdraw(proposed.CardID, proposed.Reason, proposed.UserSaidNo, now)
		if refusal == "" {
			other.UpdatedAt = now
			if err := service.write(other); err != nil {
				refusal = "that card's chat could not be written now; withdraw it again in a moment"
			}
		}
		lock.Unlock()
		return refusal
	}
	return noSuchCard
}

// How long a withdrawal waits for another chat's lock.
const (
	lockTries = 40
	lockPause = 25 * time.Millisecond
)

func holdsCard(actions []Action, id string) bool {
	for _, action := range actions {
		if action.ID == id {
			return true
		}
	}
	return false
}

// reached are the other open chats a chat's turn reaches: those she acts
// in from there anyway. A project's chat reaches the project's other chats;
// a workspace's chat its other chats and its projects' chats; her own chat
// every chat. A loose chat at the top level reaches none.
func (service *Service) reached(ctx context.Context, scope, chat string) []chatState {
	var scopes []string
	switch {
	case isOwnChat(scope, chat):
		scopes = service.everyScope()
	case IsGroup(scope):
		scopes = []string{scope}
		if service.config.Projects != nil {
			if projects, err := service.config.Projects.List(ctx); err == nil {
				for _, member := range projects {
					if member.GroupID == scope {
						scopes = append(scopes, member.ID)
					}
				}
			}
		}
	case inProject(scope):
		scopes = []string{scope}
	default:
		return nil
	}
	stored := map[string]bool{}
	for _, known := range service.everyScope() {
		stored[known] = true
	}
	var chats []chatState
	for _, reached := range scopes {
		if !stored[reached] {
			// A project nobody has talked in has no chats to read.
			continue
		}
		found, err := service.chatsOf(reached)
		if err != nil {
			continue
		}
		for _, other := range found {
			if other.Archived || (reached == scope && other.ID == chat) {
				continue
			}
			other.Scope = reached
			chats = append(chats, other)
		}
	}
	return chats
}

// maxWaitingElsewhere bounds the cards of other chats a turn is told of.
const maxWaitingElsewhere = 30

// waitingElsewhere tells a turn the cards that wait for the user in the
// other chats it reaches, with their IDs, so she can withdraw the ones
// that no longer hold from where she is.
func (service *Service) waitingElsewhere(ctx context.Context, stored record) string {
	lines, more := make([]string, 0), 0
	for _, chat := range service.reached(ctx, stored.Scope, stored.Chat) {
		for _, action := range chat.Actions {
			if action.Status != ActionProposed || notWaiting(action) != "" {
				continue
			}
			if len(lines) == maxWaitingElsewhere {
				more++
				continue
			}
			title := chat.Title
			if title == "" {
				title = "Untitled"
			}
			where := fmt.Sprintf("in the chat “%s”", bounded(title, 60))
			if chat.Scope != stored.Scope {
				where += " of " + chat.Scope
			}
			lines = append(lines, fmt.Sprintf("- %s, since %s (card %s, %s)", actionName(action.AssistantAction),
				action.UpdatedAt.UTC().Format("2 Jan 2006"), action.ID, where))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	text := "\n\nCards of yours that wait for the user in other chats you reach from here. One you no longer stand " +
		"behind (the user said no, the work was done another way, the direction changed) you take back from here " +
		"with withdraw_card and its card_id, as a card of this chat:\n" + strings.Join(lines, "\n")
	if more > 0 {
		text += fmt.Sprintf("\n- and %d more, told once these are settled", more)
	}
	return text
}
