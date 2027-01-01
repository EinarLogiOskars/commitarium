package conversations

import "time"

// Withdrawn cards: a card Mayka made is hers to take back while it waits.
// The user said no, the work was done another way, or the need has gone, and
// the card would otherwise stay pinned until the user dismissed it for her.
// Her withdraw_card action does it at once, on the card itself, with her
// reason; nothing is matched or expired for her.

// withdraw takes back the card with this ID in the chat, with her reason,
// and answers why it could not, or "". Only a card of this chat that waits
// for the user goes: a chat's cards are the only ones its turn shows her,
// so her own chat does not reach into a project's chats. One being applied
// or queued is the watcher's to finish, not waiting on the user.
func (stored *record) withdraw(cardID, reason string, at time.Time) string {
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != cardID {
			continue
		}
		switch {
		case action.Status == ActionDismissed && action.Withdrawn:
			return "you already withdrew that card"
		case action.Status != ActionProposed:
			return "that card is already settled (" + string(action.Status) + "); only a card that still waits can be withdrawn"
		case action.Queued:
			return "that action is queued behind other work, not waiting for the user"
		case taken(*action) && !action.LeftForUser:
			return "that action is being applied, not waiting for the user"
		}
		action.Status, action.Withdrawn, action.Result, action.UpdatedAt = ActionDismissed, true, reason, at
		action.LeftForUser, action.LeftReason = false, ""
		return ""
	}
	return "no card with that ID waits in this chat; card_id is the ID your turn shows after \"card\""
}
