package conversations

import "context"

// Approvals in flight: the user's approval of a card does its work, such as
// making a work order, before the card is marked applied, outside the
// chat's lock. Until it ends, the card is neither withdrawn nor settled
// from under it: the user would be told of a failure for work that was
// done. Kept in memory only, so nothing is left to restore after a restart.

// BeginApproval marks a card as being approved, under its chat's lock, so a
// withdrawal or a look that holds the lock finishes first and the approval
// then finds the card as they left it. done ends it, applied or not.
func (service *Service) BeginApproval(ctx context.Context, scope, actionID string) (done func(), err error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return nil, err
	}
	chat, err := service.chatOfAction(ctx, scope, actionID)
	if err != nil {
		return nil, err
	}
	lock := service.chatLock(scope, chat)
	lock.Lock()
	defer lock.Unlock()
	key := scope + "/" + actionID
	service.locksMu.Lock()
	if service.approvals == nil {
		service.approvals = map[string]int{}
	}
	service.approvals[key]++
	service.locksMu.Unlock()
	return func() {
		service.locksMu.Lock()
		defer service.locksMu.Unlock()
		if service.approvals[key]--; service.approvals[key] <= 0 {
			delete(service.approvals, key)
		}
	}, nil
}

func (service *Service) isApproving(scope, actionID string) bool {
	service.locksMu.Lock()
	defer service.locksMu.Unlock()
	return service.approvals[scope+"/"+actionID] > 0
}

// beingApproved reports whether the user's approval of the chat's card
// runs this moment.
func (stored record) beingApproved(actionID string) bool {
	return stored.approving != nil && stored.approving(actionID)
}
