package conversations

import (
	"context"
	"fmt"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Stale cards: a proposed action whose work order already got where the
// action leads (started, closed, or no longer blocked, by the user or by the
// work itself) is not needed any more. It settles itself, in every mode,
// rather than wait for an approval that would only fail.

// StaleResult says why an action on a work order in state is no longer
// needed, or "" while it still is. blocked reports whether the work order's
// run waits on a blocker, when canTell; create_work_order and create_app
// never go stale.
func StaleResult(action featureartifact.AssistantAction, state feature.State, blocked, canTell bool) string {
	switch action.Type {
	case featureartifact.AssistantStartWorkOrder:
		if state != feature.StateDraft && state != feature.StateReady {
			return "Already started."
		}
	case featureartifact.AssistantCloseWorkOrder:
		if state.IsTerminal() {
			return "Already closed."
		}
	case featureartifact.AssistantMergeWorkOrder:
		if state == feature.StateCompleted {
			return "Already merged."
		}
		if state == feature.StateCancelled {
			return "No longer needed: the work order was closed."
		}
	case featureartifact.AssistantContinueWorkOrder, featureartifact.AssistantRecoverWorkOrder,
		featureartifact.AssistantApprovePackages, featureartifact.AssistantDeclinePackages:
		// A message to the lead may be sent while it works.
		if action.How != "message" && canTell && !blocked {
			return "No longer needed: the work order is not waiting on that blocker any more."
		}
	}
	return ""
}

// AlreadyBuilt is the result of a Build it card whose plan was built
// another way, from the plan page or another chat's card, and PlanGone of
// one whose plan the user deleted.
const (
	AlreadyBuilt = "Already built from the plan."
	PlanGone     = "That plan was deleted."
)

// PlanSettled says why a Build it card is no longer needed, or "" while it
// is: plans says of each plan the project keeps whether it is built. A card
// that names no plan yet is for the plan its own reply writes.
func PlanSettled(action featureartifact.AssistantAction, plans map[string]bool) string {
	if action.Type != featureartifact.AssistantBuildPlan || action.PlanID == "" || plans == nil {
		return ""
	}
	built, kept := plans[action.PlanID]
	switch {
	case !kept:
		return PlanGone
	case built:
		return AlreadyBuilt
	}
	return ""
}

// settleStale settles each proposed action that is no longer needed, and
// reports whether it settled any. A queued start the user did themselves is
// noted, since autopilot told the user it waited. plans settles a Build it
// card whose plan was already built, or deleted (PlanSettled). Only the actions mine accepts are
// settled: a workspace's chat holds actions on several projects.
func (stored *record) settleStale(
	mine func(Action) bool, titles map[string]string, states map[string]feature.State, blocked func(string) bool, canTell bool, plans map[string]bool,
	items map[string]string, at time.Time,
) bool {
	// A Build it card that names no plan, with none coming, goes.
	settled := stored.dropUnboundOffers(at)
	delivered := stored.itemOrders(mine, states, items)
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if !mine(*action) || stored.beingApproved(action.ID) {
			// One the user is approving this moment is theirs to finish.
			continue
		}
		if order := delivered[action.VisionItemID]; order != "" && action.Type == featureartifact.AssistantCreateWorkOrder &&
			action.Status == ActionProposed && action.VisionItemID != "" && !action.LeftForUser && notWaiting(*action) == "" {
			// Its plan item got a work order by another route: the card
			// would only make a second one.
			name := "a work order"
			if title := titles[order]; title != "" {
				name = "“" + title + "”"
			}
			action.LeftForUser, action.LeftReason = false, ""
			action.Status, action.Settled, action.Result, action.UpdatedAt = ActionApplied, true,
				"No longer needed: its plan item already has "+name+".", at
			settled = true
			continue
		}
		if result := PlanSettled(action.AssistantAction, plans); action.Status == ActionProposed && result != "" {
			action.LeftForUser, action.LeftReason = false, ""
			action.Status, action.Settled, action.Result, action.UpdatedAt = ActionApplied, true, result, at
			settled = true
			continue
		}
		if action.Status == ActionProposed && stored.Goal.covers(*action) {
			action.LeftForUser, action.LeftReason = false, ""
			action.Status, action.Settled, action.Result, action.UpdatedAt = ActionApplied, true,
				"No longer needed: autopilot is on it.", at
			settled = true
			continue
		}
		if action.Status != ActionProposed || action.WorkOrderID == "" {
			continue
		}
		state, known := states[action.WorkOrderID]
		if !known {
			continue
		}
		isBlocked := false
		if canTell && answersBlocker(action.Type) {
			isBlocked = blocked(action.WorkOrderID)
		}
		result := StaleResult(action.AssistantAction, state, isBlocked, canTell)
		if result == "" {
			continue
		}
		if action.Queued {
			stored.addEvent(fmt.Sprintf("You started “%s”, so it no longer waits for “%s”.",
				titles[action.WorkOrderID], action.followsTitle(titles)), at)
		}
		action.LeftForUser, action.LeftReason = false, ""
		action.Status, action.Settled, action.Queued, action.Result, action.UpdatedAt = ActionApplied, true, false, result, at
		settled = true
	}
	return settled
}

// Settle records that a proposed action was no longer needed, with why: the
// user pressed its button, or autopilot tried it, after its work order got
// there anyway.
func (service *Service) Settle(ctx context.Context, scope, actionID, result string) (Conversation, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	chat, err := service.chatOfAction(ctx, scope, actionID)
	if err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != actionID {
			continue
		}
		if action.Status != ActionProposed {
			return Conversation{}, ErrNotPending
		}
		now := service.now()
		action.LeftForUser, action.LeftReason = false, ""
		action.Status, action.Settled, action.Queued, action.Result, action.UpdatedAt = ActionApplied, true, false, result, now
		stored.UpdatedAt = now
		return stored.Conversation, service.write(stored)
	}
	return Conversation{}, ErrNotFound
}

// plansBuilt says of each plan the project keeps whether it is built; nil
// where plans cannot be read.
func (service *Service) plansBuilt(ctx context.Context, scope string) map[string]bool {
	keeper, ok := service.config.Visions.(PlanKeeper)
	if !ok || !inProject(scope) {
		return nil
	}
	kept, err := keeper.Kept(ctx, scope)
	if err != nil {
		return nil
	}
	plans := map[string]bool{}
	for _, plan := range kept.Plans {
		plans[plan.ID] = plan.Built()
	}
	return plans
}

// settleIfStale settles an action that is no longer needed, as its work
// order in project is now, and reports whether it did; scope holds the
// action.
func (service *Service) settleIfStale(ctx context.Context, scope, project string, action Action) bool {
	_, _, states := service.workOrders(ctx, project)
	state, known := states[action.WorkOrderID]
	if action.WorkOrderID == "" || !known {
		return false
	}
	canTell := service.config.Blocked != nil
	blocked := canTell && service.config.Blocked(ctx, action.WorkOrderID)
	result := StaleResult(action.AssistantAction, state, blocked, canTell)
	if result == "" {
		return false
	}
	_, err := service.Settle(ctx, scope, action.ID, result)
	return err == nil
}

// covers reports whether a start_autopilot card is no longer needed: a goal
// for the same priorities, or for the whole vision, is running, started after
// it was proposed, or finished them after it, so it waits on the user for
// nothing. A goal the user stopped leaves the card to start it again.
func (goal *Goal) covers(action Action) bool {
	if goal == nil || action.Type != featureartifact.AssistantStartAutopilot ||
		(goal.Level != AllPriorities && goal.Level != action.Priority) {
		return false
	}
	finished := goal.Status == GoalDone && goal.EndedAt != nil && goal.EndedAt.After(action.UpdatedAt)
	return goal.active() || finished || goal.StartedAt.After(action.UpdatedAt)
}

// itemOrders names, for each plan item that has a work order, that work
// order still in the making: the one the plan itself links (items), or one
// a create card of the scope made for it. A finished work order, merged or
// closed, frees its item for a follow-up, and so does one a waiting card is
// about to close, which a replacement comes with. Nothing else counts: no
// titles are compared.
func (stored record) itemOrders(mine func(Action) bool, states map[string]feature.State, items map[string]string) map[string]string {
	closing := map[string]bool{}
	for _, action := range stored.everyAction() {
		if action.Type == featureartifact.AssistantCloseWorkOrder && action.Status == ActionProposed {
			closing[action.WorkOrderID] = true
		}
	}
	live := func(workOrderID string) bool {
		state, known := states[workOrderID]
		return workOrderID != "" && known && !state.IsTerminal() && !closing[workOrderID]
	}
	delivered := map[string]string{}
	for item, workOrderID := range items {
		if live(workOrderID) {
			delivered[item] = workOrderID
		}
	}
	for _, action := range stored.everyAction() {
		if action.Type == featureartifact.AssistantCreateWorkOrder && action.Status == ActionApplied &&
			action.VisionItemID != "" && mine(action) && live(action.WorkOrderID) {
			delivered[action.VisionItemID] = action.WorkOrderID
		}
	}
	return delivered
}

// planItemOrders reads, from the project's plan, the work order each of
// its items is linked to; nil where there is no plan to read.
func (service *Service) planItemOrders(ctx context.Context, scope string) map[string]string {
	if service.config.Visions == nil || !inProject(scope) {
		return nil
	}
	current, err := service.config.Visions.Get(ctx, scope)
	if err != nil {
		return nil
	}
	orders := map[string]string{}
	var walk func(items []featureartifact.VisionItem)
	walk = func(items []featureartifact.VisionItem) {
		for _, item := range items {
			if item.FeatureID != "" {
				orders[item.ID] = item.FeatureID
			}
			walk(item.Items)
		}
	}
	for _, priority := range current.Plan.Priorities {
		walk(priority.Items)
	}
	return orders
}

// answersBlocker reports an action that answers a run's blocker: a
// recovery, or an answer to the packages its lead asked for.
func answersBlocker(kind featureartifact.AssistantActionType) bool {
	switch kind {
	case featureartifact.AssistantContinueWorkOrder, featureartifact.AssistantRecoverWorkOrder,
		featureartifact.AssistantApprovePackages, featureartifact.AssistantDeclinePackages:
		return true
	}
	return false
}
