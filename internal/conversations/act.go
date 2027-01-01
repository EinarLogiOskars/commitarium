package conversations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Actions as tools (ONE_MAYKA_PLAN.md, Decision 2): during her turn Mayka
// acts with her tool, one action a call, and hears at once what became of
// it. The action is recorded exactly as a finished turn's action is
// (admit), and the same apply a watcher look runs (SetApplyNow) runs for
// it right away (SetApplyNow); nothing about what she may do changes, only when.

// maxActsPerTurn bounds the tool calls of one turn.
const maxActsPerTurn = 20

// ErrNotHerTurn is a tool call for an attempt that is not a chat's running
// turn: the turn ended, or the token is for another.
var ErrNotHerTurn = errors.New("this is not Mayka's running turn")

// actedTurn is what she did with her tool for the prompt being answered:
// each action's key and the ID it was recorded under, so a repeated call
// answers without acting again and her final list does not repeat it. It
// lasts across the prompt's retries and ends when a new prompt starts.
type actedTurn struct {
	Keys map[string]string `json:"keys,omitempty"`
}

// actionKey is an action's identity for repeats: what it does, without her
// reason or her choice to take or ask for it.
func actionKey(action featureartifact.AssistantAction) string {
	action.Reason, action.Take, action.Asked = "", false, false
	encoded, _ := json.Marshal(action)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// actedOn reports whether this turn already acted on the action with her
// tool.
func (stored record) actedOn(action featureartifact.AssistantAction) bool {
	if stored.Acted == nil {
		return false
	}
	_, found := stored.Acted.Keys[actionKey(action)]
	return found
}

// linkActed files the actions her tool recorded and no message holds yet
// under messageID, the turn's reply or what ended the turn, so their cards
// show.
func (stored *record) linkActed(messageID string) {
	if messageID == "" {
		return
	}
	for index := range stored.Actions {
		if stored.Actions[index].MessageID == "" && strings.HasPrefix(stored.Actions[index].ID, actIDPrefix) {
			stored.Actions[index].MessageID = messageID
		}
	}
}

// linkActedToLast files them under the chat's latest message, when a turn
// ends without a reply.
func (stored *record) linkActedToLast() {
	if len(stored.Messages) > 0 {
		stored.linkActed(stored.Messages[len(stored.Messages)-1].ID)
	}
}

// alreadyActed says, for a retry of the prompt, what she already did with
// her tool before the turn was cut off.
func (stored record) alreadyActed() string {
	if stored.Acted == nil || len(stored.Acted.Keys) == 0 {
		return ""
	}
	ids := map[string]bool{}
	for _, id := range stored.Acted.Keys {
		ids[id] = true
	}
	var lines []string
	for _, action := range stored.Actions {
		if ids[action.ID] {
			lines = append(lines, "- "+actOutcome(action))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Your last try at this was cut off. With your tool you already did this; do not do it again:\n" + strings.Join(lines, "\n")
}

const actIDPrefix = "tool_"

// Act records one action Mayka takes with her tool during the turn with this
// attempt, applies it as a watcher look would, and says in her words what
// became of it.
func (service *Service) Act(ctx context.Context, attemptID string, proposed featureartifact.AssistantAction) (string, error) {
	scope, chat, err := service.chatOfAttempt(attemptID)
	if err != nil {
		return "", err
	}
	actionID, repeat, err := service.recordAct(ctx, scope, chat, attemptID, proposed)
	if err != nil || actionID == "" {
		return "", err
	}
	if proposed.Type == featureartifact.AssistantWithdrawCard {
		// Done on the card itself, in this chat or another she reaches:
		// there is nothing to apply.
		return withdrawnOutcome, nil
	}
	stored, err := service.readChat(scope, chat)
	if err != nil {
		return "", err
	}
	if apply := service.applyNow.Load(); !repeat && apply != nil {
		// The apply finishes even if her tool stops waiting for it. An
		// action a workspace's chat takes on one of its projects is that
		// project's to apply, under its lock (projectOf).
		target := scope
		for _, action := range stored.Actions {
			if action.ID == actionID {
				target = projectOf(scope, action.AssistantAction)
			}
		}
		(*apply)(context.WithoutCancel(ctx), target)
		if stored, err = service.readChat(scope, chat); err != nil {
			return "", err
		}
	}
	for _, action := range stored.Actions {
		if action.ID == actionID {
			return actOutcome(action), nil
		}
	}
	return "", fmt.Errorf("%w: the action was not kept", ErrInvalid)
}

// recordAct admits the action into the turn's chat; a repeat answers the
// action already recorded. An action the rules drop records nothing and
// says why.
func (service *Service) recordAct(ctx context.Context, scope, chat, attemptID string,
	proposed featureartifact.AssistantAction) (string, bool, error) {
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return "", false, err
	}
	defer done()
	if stored.Status != StatusRunning || stored.AttemptID != attemptID {
		return "", false, ErrNotHerTurn
	}
	if stored.Acted == nil {
		stored.Acted = &actedTurn{}
	}
	// The key is taken once project_id is settled, so an action that needs
	// no project dedupes with or without one.
	if reason := service.checkProject(ctx, scope, chat, &proposed); reason != "" {
		return "", false, fmt.Errorf("%w: %s: %s", ErrInvalid, actionName(proposed), reason)
	}
	key := actionKey(proposed)
	if id, found := stored.Acted.Keys[key]; found {
		return id, true, nil
	}
	if len(stored.Acted.Keys) >= maxActsPerTurn {
		return "", false, fmt.Errorf("%w: at most %d actions a turn; list the rest at the end of your turn", ErrInvalid, maxActsPerTurn)
	}
	now := service.now()
	id := fmt.Sprintf("%s%s_%d", actIDPrefix, attemptID, len(stored.Acted.Keys)+1)
	if reason := service.admit(ctx, &stored, proposed, id, "", now); reason != "" {
		return "", false, fmt.Errorf("%w: %s: %s", ErrInvalid, actionName(proposed), reason)
	}
	if proposed.Type == featureartifact.AssistantWithdrawCard {
		// It is no card of its own: what became of it is on the card it
		// took back.
		id = proposed.CardID
	}
	if stored.Acted.Keys == nil {
		stored.Acted.Keys = map[string]string{}
	}
	stored.Acted.Keys[key] = id
	stored.UpdatedAt = now
	return id, false, service.write(stored)
}

// actOutcome says what became of an action, for her tool's answer.
func actOutcome(action Action) string {
	name := actionName(action.AssistantAction)
	switch {
	case action.Status == ActionApplied && action.Settled:
		return "Not needed: " + name + " was already done."
	case action.Status == ActionApplied:
		text := "Applied: " + name + "."
		if action.WorkOrderID != "" {
			text += " Work order " + action.WorkOrderID + "."
		}
		if action.Type == featureartifact.AssistantUpdatePlan && action.PlanID != "" {
			// What build_plan and a later update_plan name it by.
			text += " Its plan_id is " + action.PlanID + "."
		}
		if action.Result != "" {
			text += " " + action.Result
		}
		return text
	case action.Status == ActionFailed:
		return "Failed: " + name + ". " + action.Result
	case action.Status == ActionDismissed && action.Withdrawn:
		return withdrawnOutcome
	case action.Status == ActionDismissed:
		return "Dismissed: " + name + "."
	case action.Status == ActionApplying:
		return "Being applied: " + name + ". You hear how it went."
	case action.LeftForUser:
		return "Waiting for the user's approval: " + name + " is a card for them. " + action.LeftReason
	case action.Queued && action.Waits != nil:
		return "Queued: " + name + " starts once " + action.Waits.Once() + "."
	case action.Queued:
		return "Queued: " + name + " starts once the work it follows has merged or a slot frees."
	case taken(action):
		return "Taken: " + name + " is being applied."
	default:
		return "Waiting for the user's approval: " + name + " is a card for them."
	}
}

// chatOfAttempt finds the chat whose running turn has this attempt.
func (service *Service) chatOfAttempt(attemptID string) (string, string, error) {
	if strings.TrimSpace(attemptID) == "" {
		return "", "", ErrNotHerTurn
	}
	for _, scope := range service.everyScope() {
		chats, err := service.chatsOf(scope)
		if err != nil {
			return "", "", err
		}
		for _, chat := range chats {
			if chat.AttemptID == attemptID && chat.Status == StatusRunning {
				return scope, chat.ID, nil
			}
		}
	}
	return "", "", ErrNotHerTurn
}
