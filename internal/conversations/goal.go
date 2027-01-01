package conversations

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// Autopilot (ASSISTANT_PLAN.md phase 3): the user hands the assistant a
// goal, the open items of one vision priority. While it is on, the
// assistant's actions for those items run without approval cards, except
// those using a premium model; the coordinator closes the goal when its
// last item is done. A goal is how work is handed to her (ADR-044): Build
// it hands her a plan's slices, a new app its whole vision, and the user's
// word a priority or the rest of the vision. There is no level beside it.
//
// Either way the assistant acts on its own only on its own work: the work
// orders it created, and those the user handed it with a goal. One the user
// created by hand is the user's; an action on it waits for the user's
// approval as a card.

// ErrNothingLeft is a goal whose items are all done: there is nothing for
// autopilot to finish, so a card that would start it is no longer needed.
var ErrNothingLeft = fmt.Errorf("%w: nothing left to do", ErrInvalid)

// AllPriorities is the level of a goal that finishes the whole vision.
const AllPriorities = -1

// HandedItems is the level of a goal over items handed one hand-over at a
// time (a built plan, or more work joining a goal): it stands for no
// priority, so it makes no start_autopilot card needless (stale.go).
const HandedItems = -2

type GoalStatus string

const (
	GoalActive  GoalStatus = "active"
	GoalDone    GoalStatus = "done"
	GoalStopped GoalStatus = "stopped"
)

// GoalItem is a vision item the goal finishes.
type GoalItem struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Title       string `json:"title"`
	WorkOrderID string `json:"work_order_id,omitempty"`
	Done        bool   `json:"done"`
	// Reason is why Mayka dropped it from the goal, for a dropped item.
	Reason string `json:"reason,omitempty"`
}

type Goal struct {
	Title string     `json:"title"`
	Level int        `json:"level"`
	Items []GoalItem `json:"items"`
	// Dropped are the items Mayka dropped from the goal when the user said
	// to skip them (drop_goal_item): they no longer count toward it.
	Dropped []GoalItem `json:"dropped,omitempty"`
	Status  GoalStatus `json:"status"`
	// Handed are the work orders the goal's items had when it started: the
	// user handed them to the assistant with the goal, whoever created them.
	Handed    []string   `json:"handed,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// Chat is the chat that started it, where autopilot's events go
	// (ADR-038).
	Chat string `json:"chat,omitempty"`
}

// maxAutoContinues bounds how often autopilot recovers one work order across
// its blockers, so a failure it cannot fix comes back to the user; the
// coordinator also bounds recoveries of each failure (ADR-032).
const maxAutoContinues = 8

func (goal *Goal) active() bool {
	return goal != nil && goal.Status == GoalActive
}

// drives reports whether a work order is one of the goal's: an item's, or
// one the user handed it.
func (goal *Goal) drives(workOrderID string) bool {
	if goal == nil || workOrderID == "" {
		return false
	}
	return slices.Contains(goal.Handed, workOrderID) ||
		slices.ContainsFunc(goal.Items, func(item GoalItem) bool { return item.WorkOrderID == workOrderID })
}

// drivesItem reports whether an action works on one of an active goal's items:
// creating its work order, or starting, changing, or recovering it. Mayka
// takes those as if she marked them take.
func (goal *Goal) drivesItem(action featureartifact.AssistantAction) bool {
	if !goal.active() {
		return false
	}
	switch action.Type {
	case featureartifact.AssistantCreateWorkOrder:
		return action.VisionItemID != "" && slices.ContainsFunc(goal.Items, func(item GoalItem) bool {
			return item.ID == action.VisionItemID
		})
	case featureartifact.AssistantStartWorkOrder, featureartifact.AssistantChangeModels,
		featureartifact.AssistantContinueWorkOrder, featureartifact.AssistantRecoverWorkOrder:
		return action.WorkOrderID != "" && slices.ContainsFunc(goal.Items, func(item GoalItem) bool {
			return item.WorkOrderID == action.WorkOrderID
		})
	}
	return false
}

// dropped are the IDs of the items dropped from the goal, whatever its
// status: the user said to skip them.
func (goal *Goal) dropped() map[string]bool {
	dropped := map[string]bool{}
	if goal != nil {
		for _, item := range goal.Dropped {
			dropped[item.ID] = true
		}
	}
	return dropped
}

// DropGoalItem drops a vision item from the active goal, as the user asked,
// with why: the goal finishes once the rest is done. The chat that started
// the goal hears of it.
func (service *Service) DropGoalItem(ctx context.Context, scope, itemID, reason string) (string, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return "", err
	}
	itemID, reason = strings.TrimSpace(itemID), strings.TrimSpace(reason)
	stored, done, err := service.open(scope, service.goalChat(scope))
	if err != nil {
		return "", err
	}
	defer done()
	if !stored.Goal.active() {
		return "", fmt.Errorf("%w: no autopilot goal is on", ErrInvalid)
	}
	index := slices.IndexFunc(stored.Goal.Items, func(item GoalItem) bool { return item.ID == itemID })
	if index < 0 {
		if slices.ContainsFunc(stored.Goal.Dropped, func(item GoalItem) bool { return item.ID == itemID }) {
			return "Already dropped from the goal.", nil
		}
		return "", fmt.Errorf("%w: item %s is not one of the goal's", ErrInvalid, itemID)
	}
	item := stored.Goal.Items[index]
	item.Reason = reason
	stored.Goal.Items = slices.Delete(stored.Goal.Items, index, index+1)
	stored.Goal.Dropped = append(stored.Goal.Dropped, item)
	now := service.now()
	stored.UpdatedAt = now
	if err := service.write(stored); err != nil {
		return "", err
	}
	// The next look finishes a goal with nothing else left.
	service.nudgeWatcher()
	result := fmt.Sprintf("Dropped %s “%s” from the goal.", item.Label, item.Title)
	if reason != "" {
		result = fmt.Sprintf("Dropped %s “%s” from the goal: %s", item.Label, item.Title, strings.TrimSuffix(reason, ".")+".")
	}
	return result, nil
}

// Hands reports whether the goal, while it is on, hands the assistant a
// work order the user created.
func (goal *Goal) Hands(workOrderID string) bool {
	return goal.active() && workOrderID != "" && slices.Contains(goal.Handed, workOrderID)
}

// Holds reports whether the goal, while it is on, has a vision item among
// those handed to the assistant.
func (goal *Goal) Holds(itemID string) bool {
	return goal.active() && itemID != "" &&
		slices.ContainsFunc(goal.Items, func(item GoalItem) bool { return item.ID == itemID })
}

// StartGoal turns autopilot on for the open items of a vision priority, from
// ctx's chat or the scope's most recently used one: its events go there.
func (service *Service) StartGoal(ctx context.Context, scope string, level int) (Conversation, error) {
	name := fmt.Sprintf("P%d", level)
	if level == AllPriorities {
		name = "the vision"
	}
	return service.hand(ctx, scope, name, level, true, func(plan featureartifact.VisionPlan) []GoalItem {
		return priorityItems(plan, level)
	})
}

// HandItems hands Mayka the vision items a built plan became (itemIDs), as
// a goal named for the plan. A goal already on takes them in: she finishes
// them with what she holds. It wakes no one: a project still being set up
// has nothing to start yet, and the idle look tells her what is open once
// nothing runs.
func (service *Service) HandItems(ctx context.Context, scope, title string, itemIDs []string) (Conversation, error) {
	return service.hand(ctx, scope, "“"+title+"”", HandedItems, false, func(plan featureartifact.VisionPlan) []GoalItem {
		items := make([]GoalItem, 0, len(itemIDs))
		for _, item := range priorityItems(plan, AllPriorities) {
			if slices.Contains(itemIDs, item.ID) {
				items = append(items, item)
			}
		}
		return items
	})
}

// hand starts a goal over the open items pick chooses from the vision, or
// adds them to the goal that is on. wake has her hear of it at once.
func (service *Service) hand(
	ctx context.Context, scope, name string, level int, wake bool, pick func(featureartifact.VisionPlan) []GoalItem,
) (Conversation, error) {
	if !inProject(scope) {
		return Conversation{}, fmt.Errorf("%w: autopilot runs in a project", ErrInvalid)
	}
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	if service.config.Visions == nil || service.config.Features == nil {
		return Conversation{}, ErrUnavailable
	}
	current, err := service.config.Visions.Get(ctx, scope)
	if err != nil {
		return Conversation{}, fmt.Errorf("%w: the project has no vision yet", ErrInvalid)
	}
	features, err := service.config.Features.List(ctx, scope)
	if err != nil {
		return Conversation{}, err
	}
	completed := map[string]bool{}
	for _, item := range features {
		completed[item.ID] = item.State == feature.StateCompleted
	}
	items := make([]GoalItem, 0)
	for _, item := range pick(current.Plan) {
		if !item.Done && !completed[item.WorkOrderID] {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return Conversation{}, fmt.Errorf("%w in %s", ErrNothingLeft, name)
	}

	chat := service.goalChat(scope)
	if shared, err := service.sharedOf(scope); err != nil || !shared.Goal.active() {
		if chat, err = service.chatFor(ctx, scope); err != nil {
			return Conversation{}, err
		}
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	now := service.now()
	text := fmt.Sprintf("Autopilot is on: finish %s (%d %s).", name, len(items), plural(len(items), "item", "items"))
	if stored.Goal.active() {
		// One goal holds everything handed to her: more work joins it.
		added, changed := 0, false
		for _, item := range items {
			// Handed again, an item she had dropped counts once more.
			before := len(stored.Goal.Dropped)
			stored.Goal.Dropped = slices.DeleteFunc(stored.Goal.Dropped, func(dropped GoalItem) bool { return dropped.ID == item.ID })
			changed = changed || len(stored.Goal.Dropped) != before
			if !slices.ContainsFunc(stored.Goal.Items, func(held GoalItem) bool { return held.ID == item.ID }) {
				stored.Goal.Items = append(stored.Goal.Items, item)
				added++
			}
			if item.WorkOrderID != "" && !slices.Contains(stored.Goal.Handed, item.WorkOrderID) {
				stored.Goal.Handed = append(stored.Goal.Handed, item.WorkOrderID)
				changed = true
			}
		}
		if added == 0 {
			if changed {
				stored.UpdatedAt = now
				if err := service.write(stored); err != nil {
					return Conversation{}, err
				}
			}
			return stored.Conversation, nil
		}
		stored.Goal.Title, stored.Goal.Level = "Finish what you handed her", HandedItems
		text = fmt.Sprintf("Autopilot also takes %s (%d more %s).", name, added, plural(added, "item", "items"))
	} else {
		handed := make([]string, 0)
		for _, item := range items {
			if item.WorkOrderID != "" {
				handed = append(handed, item.WorkOrderID)
			}
		}
		stored.Goal = &Goal{
			Title: "Finish " + name, Level: level, Items: items, Status: GoalActive, Handed: handed, StartedAt: now,
			Chat: stored.Chat,
		}
		// Cards dismissed before no longer stand: she owns this work now.
		stored.BuildEverythingSince, stored.IdleLook = &now, ""
	}
	stored.addEvent(text, now)
	if wake {
		stored.PendingEvents = append(stored.PendingEvents, text+" The user handed you this work: it is yours to finish, its merges included.")
	}
	stored.UpdatedAt = now
	if err := service.write(stored); err != nil {
		return Conversation{}, err
	}
	service.nudgeWatcher()
	return stored.Conversation, nil
}

// ActiveGoals lists the autopilot goals that are on, by project.
func (service *Service) ActiveGoals(_ context.Context) (map[string]Goal, error) {
	goals := map[string]Goal{}
	for _, scope := range service.projectScopes() {
		stored, err := service.sharedOf(scope)
		if err != nil {
			return nil, err
		}
		if stored.Goal.active() {
			goals[scope] = *stored.Goal
		}
	}
	return goals, nil
}

// StopGoal turns autopilot off; the work it started carries on. The chat
// that started it hears so.
func (service *Service) StopGoal(ctx context.Context, scope string) (Conversation, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, service.goalChat(scope))
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	if !stored.Goal.active() {
		return stored.Conversation, nil
	}
	now := service.now()
	stored.Goal.Status, stored.Goal.EndedAt = GoalStopped, &now
	stored.addEvent("Autopilot stopped. Work orders it started carry on; actions wait for your approval again.", now)
	stored.UpdatedAt = now
	return stored.Conversation, service.write(stored)
}

// progress updates the goal's items from the vision and the work, and
// reports whether the goal is finished. An item gone from the vision counts
// as done.
func (goal *Goal) progress(plan featureartifact.VisionPlan, work map[string]work) bool {
	byID := map[string]GoalItem{}
	for _, item := range priorityItems(plan, -1) {
		byID[item.ID] = item
	}
	finished := true
	for index := range goal.Items {
		item := &goal.Items[index]
		current, found := byID[item.ID]
		if !found {
			item.Done = true
			continue
		}
		item.WorkOrderID = current.WorkOrderID
		item.Done = current.Done || work[current.WorkOrderID].State == feature.StateCompleted
		finished = finished && item.Done
	}
	return finished
}

// follow points a goal item at the work order created for it.
func (goal *Goal) follow(itemID, workOrderID string) {
	for index := range goal.Items {
		if itemID != "" && workOrderID != "" && goal.Items[index].ID == itemID {
			goal.Items[index].WorkOrderID = workOrderID
		}
	}
}

// priorityItems lists the leaf items of a priority (every priority for
// level -1), labelled like P0.2.1, with their linked work order and whether
// the vision marks them done.
func priorityItems(plan featureartifact.VisionPlan, level int) []GoalItem {
	items := make([]GoalItem, 0)
	var walk func([]featureartifact.VisionItem, string)
	walk = func(children []featureartifact.VisionItem, prefix string) {
		for index, item := range children {
			label := fmt.Sprintf("%s.%d", prefix, index+1)
			if len(item.Items) > 0 {
				walk(item.Items, label)
				continue
			}
			items = append(items, GoalItem{
				ID: item.ID, Label: label, Title: item.Title, WorkOrderID: item.FeatureID, Done: item.Done,
			})
		}
	}
	for _, priority := range plan.Priorities {
		if level < 0 || priority.Level == level {
			walk(priority.Items, fmt.Sprintf("P%d", priority.Level))
		}
	}
	return items
}

// autopilotActions marks the proposed actions the coordinator applies for
// Mayka and returns them: those she took (ADR-041), and the actions for an
// active goal's items, unless a hard limit stops them (HardLimit). One a
// hard limit stops is left for the user, with the reason on its card. Work
// that follows other work, or past the safety cap, waits. A project's look
// takes in the actions its workspace's chats and Mayka's own chat name it
// in too, as its own chats' (ONE_MAYKA_PLAN.md, W2); each returned action
// knows the scope of the chat that holds it.
func (service *Service) autopilotActions(ctx context.Context, scope string) ([]Action, error) {
	look := autopilotLook{scope: scope, handed: service.handedWork(ctx, scope), plans: service.plansBuilt(ctx, scope),
		items: service.planItemOrders(ctx, scope)}
	if shared, err := service.sharedOf(scope); err == nil {
		// The project's own goal, whichever chat the action came from.
		look.goal = shared.Goal
	}
	look.ours, look.titles, look.states = service.workOrders(ctx, scope)
	chats, err := service.chatsOf(scope)
	if err != nil {
		return nil, err
	}
	type place struct{ scope, chat string }
	places := make([]place, 0, len(chats))
	for _, chat := range chats {
		places = append(places, place{scope, chat.ID})
	}
	if group := service.groupOf(ctx, scope); group != "" {
		groupChats, err := service.chatsOf(group)
		if err != nil {
			return nil, err
		}
		for _, chat := range groupChats {
			places = append(places, place{group, chat.ID})
		}
	}
	if inProject(scope) {
		for _, chat := range service.ownChats() {
			places = append(places, place{TopLevel, chat.ID})
		}
	}
	apply := make([]Action, 0)
	for _, at := range places {
		found, err := service.autopilotChat(ctx, at.scope, at.chat, &look)
		if err != nil {
			return apply, err
		}
		for index := range found {
			found[index].scope = at.scope
		}
		apply = append(apply, found...)
	}
	return apply, nil
}

// continuedEnough reports whether autopilot already continued a project's
// work order maxAutoContinues times, and counts one more continue when it
// has not. The count is the project's wherever the continue came from: a
// workspace's chat (scope) acting on it (project) counts in the project's
// state, so the cap holds across its chats and its workspace's.
func (service *Service) continuedEnough(scope, projectID string, stored *record, workOrderID string) bool {
	if scope == projectID {
		if stored.AutoContinues[workOrderID] >= maxAutoContinues {
			return true
		}
		if stored.AutoContinues == nil {
			stored.AutoContinues = map[string]int{}
		}
		stored.AutoContinues[workOrderID]++
		return false
	}
	enough := false
	if err := service.updateShared(projectID, func(shared *sharedState) bool {
		if enough = shared.AutoContinues[workOrderID] >= maxAutoContinues; enough {
			return false
		}
		if shared.AutoContinues == nil {
			shared.AutoContinues = map[string]int{}
		}
		shared.AutoContinues[workOrderID]++
		return true
	}); err != nil {
		// Uncounted, it still applies: one continue past the cap at worst,
		// rather than a recovery wrongly left for the user.
		log.Printf("count a continue of %s in %s: %v", workOrderID, projectID, err)
		return false
	}
	return enough
}

// groupOf is the workspace a project is in whose chats exist, or "".
func (service *Service) groupOf(ctx context.Context, scope string) string {
	if !inProject(scope) {
		return ""
	}
	stored, err := service.config.Projects.GetByID(ctx, scope)
	if err != nil || stored.GroupID == "" || !slices.Contains(service.groupScopes(), stored.GroupID) {
		return ""
	}
	return stored.GroupID
}

// autopilotLook is one look at a scope's actions, across its chats: what
// one chat's actions claim, close, or start counts for the next. A
// project's look covers the actions its workspace's chats name it in.
type autopilotLook struct {
	scope string
	// handed are the work orders that are hers to finish (handedWork).
	handed map[string]bool
	goal   *Goal
	// plans says of each plan the project keeps whether it is built.
	plans map[string]bool
	// items names the work order each of the project's plan items is
	// linked to.
	items            map[string]string
	ours             map[string]bool
	titles           map[string]string
	states           map[string]feature.State
	started          bool
	claims           map[string][]string
	created, closing map[string]bool
	running, ceiling int
	steps            map[string]project.WorkSteps
}

// autopilotChat marks the actions of one chat autopilot takes over, and
// returns those it may apply.
func (service *Service) autopilotChat(ctx context.Context, scope, chat string, look *autopilotLook) ([]Action, error) {
	ours, titles, states := look.ours, look.titles, look.states
	// The look's own actions: in a workspace's chat, those on the look's
	// project, or those on none for the workspace's own look.
	mine := func(action Action) bool { return projectOf(scope, action.AssistantAction) == look.scope }
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return nil, err
	}
	defer done()
	stored.elsewhere = service.actionsElsewhere(stored)
	now := service.now()
	// A card whose work order already got where it leads settles itself, in
	// every mode.
	settled := stored.settleStale(mine, titles, states, func(workOrderID string) bool {
		return service.config.Blocked != nil && service.config.Blocked(ctx, workOrderID)
	}, service.config.Blocked != nil, look.plans, look.items, now)
	takes := slices.ContainsFunc(stored.Actions, func(action Action) bool {
		return mine(action) && taken(action) && action.Status == ActionProposed && !action.AutoTried
	})
	if !stored.Goal.active() && !takes {
		if settled {
			stored.UpdatedAt = now
			return nil, service.write(stored)
		}
		return nil, nil
	}
	var goalItems []GoalItem
	if stored.Goal.active() {
		goalItems = stored.Goal.Items
	}
	items, orders := map[string]bool{}, map[string]bool{}
	for _, item := range goalItems {
		items[item.ID] = true
		if item.WorkOrderID != "" {
			orders[item.WorkOrderID] = true
		}
	}
	// Every action of the look's scope, for claims and for what work
	// follows: a project's own chats' and those its workspace's chats name
	// it in, never another project's.
	scoped := service.lookActions(ctx, look.scope, stored, mine)
	if !look.started {
		// One work order per item: an item whose work order is still open, or
		// whose create autopilot already applied for one still open, takes no
		// other. A closed work order, or one this look closes, frees its item
		// for a replacement.
		look.started = true
		look.claims, look.created, look.closing = map[string][]string{}, map[string]bool{}, map[string]bool{}
		for _, item := range goalItems {
			if item.WorkOrderID != "" {
				look.claims[item.ID] = append(look.claims[item.ID], item.WorkOrderID)
			}
		}
		// Work orders autopilot created: those not delivering an item (a
		// duplicate) are its own to close.
		for _, action := range scoped {
			if action.Type == featureartifact.AssistantCreateWorkOrder && action.Status == ActionApplied {
				look.claims[action.VisionItemID] = append(look.claims[action.VisionItemID], action.WorkOrderID)
				if action.AutoTried && action.WorkOrderID != "" {
					look.created[action.WorkOrderID] = true
				}
			}
		}
		early := stored.earlyPlanners()
		if inProject(look.scope) {
			// Early planners started from the workspace's chats too.
			if every, err := service.readProject(ctx, look.scope); err == nil {
				early = every.earlyPlanners()
			}
		}
		look.running, look.ceiling = service.running(ctx, look.scope, early), SafetyCap
	}
	claims, created, closing := look.claims, look.created, look.closing
	claimed := func(itemID string) bool {
		return slices.ContainsFunc(claims[itemID], func(workOrderID string) bool {
			return workOrderID == "" || (!closing[workOrderID] && states[workOrderID] != feature.StateCancelled)
		})
	}
	exhausted := func(workOrderID string) bool {
		return service.config.RecoveryExhausted != nil && service.config.RecoveryExhausted(ctx, workOrderID)
	}
	// Closes go first, so a replacement proposed with one is not held back
	// by the work order it replaces. Then, when work competes for a slot,
	// the more pressing goes first: P0 before P1, work outside the plan last
	// (TECH_TREE_PLAN.md, T3); otherwise the oldest.
	levels := service.planLevels(ctx, look.scope)
	order := make([]int, len(stored.Actions))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int {
		isClose := func(index int) bool { return stored.Actions[index].Type == featureartifact.AssistantCloseWorkOrder }
		switch {
		case isClose(a) && !isClose(b):
			return -1
		case isClose(b) && !isClose(a):
			return 1
		}
		return cmp.Compare(actionLevel(stored.Actions[a], levels), actionLevel(stored.Actions[b], levels))
	})
	running, ceiling := &look.running, look.ceiling
	planned := func(action Action) bool {
		if look.steps == nil {
			look.steps = service.workSteps(ctx, look.scope)
		}
		return plansFirst(action, look.steps)
	}
	apply, noted := make([]Action, 0), settled
	for _, index := range order {
		action := &stored.Actions[index]
		if action.Status != ActionProposed || action.AutoTried || !mine(*action) {
			continue
		}
		// target is the existing work order the action acts on, if any.
		target := action.WorkOrderID
		if action.Type == featureartifact.AssistantCreateWorkOrder {
			target = ""
		}
		if featureartifact.AppliedOnHost(action.Type) {
			// The server's host applies the server's cards (the ones
			// the user asked for at once); they stay as they are here.
			continue
		}
		if action.Type == featureartifact.AssistantBuildPlan && action.PlanID == "" {
			// Its plan is still being written by the same reply: it takes
			// the plan's ID once that is done (dropUnboundOffers).
			continue
		}
		// An active goal's actions on its items apply as if she took
		// them; a goal item's work order closes only once its recovery
		// ran out, and the duplicates it created close as its own.
		inGoal := stored.Goal.drivesItem(action.AssistantAction)
		if action.Type == featureartifact.AssistantCloseWorkOrder {
			inGoal = (created[target] && !orders[target]) || (orders[target] && exhausted(target))
		}
		if !taken(*action) && !inGoal {
			continue
		}
		// The hard limits first, so an action they stop is neither queued
		// nor takes a slot. A work order the user made stays theirs to close
		// even when a goal handed it to her, unless its recovery ran out and
		// the goal replaces it: closing is a removal of work she did not
		// create (ADR-041).
		handedClose := action.Type == featureartifact.AssistantCloseWorkOrder && target != "" &&
			!stored.made(target, ours) && !(orders[target] && exhausted(target))
		theirs := ""
		if target != "" && (!stored.mayAct(target, ours) || handedClose) {
			if theirs = titles[target]; theirs == "" {
				theirs = target
			}
		}
		if reason := HardLimit(*action, Limits{Handed: look.handed[target] || look.goal.Hands(target), Theirs: theirs, Premium: action.Premium}); reason != "" {
			action.Queued, action.AutoTried = false, true
			action.LeftForUser, action.LeftReason = true, capitalized(reason)
			stored.addEvent(fmt.Sprintf("Mayka left %s for you: %s", actionName(action.AssistantAction), reason), now)
			noted = true
			continue
		}
		// Work that needs other work's code or result waits until that has
		// merged, or is deployed, in its project or another of the
		// workspace's (after.go). A new work order is created at once, so it
		// shows as a draft; only its start waits.
		holdStart := false
		released := action.Waits
		found, waits := service.waitsFor(ctx, look.scope, *action, scoped, titles, states)
		if waits && found.gone != "" {
			action.Queued, action.AutoTried, action.Waits = false, true, nil
			action.LeftForUser, action.LeftReason = true, capitalized(found.gone)+"."
			stored.addEvent(fmt.Sprintf("Mayka left %s for you: it waited for “%s”, but %s.",
				actionName(action.AssistantAction), found.Title, found.gone), now)
			noted = true
			continue
		}
		if waits {
			noted = action.waitFor(&stored, found, now) || noted
			if action.Type == featureartifact.AssistantCreateWorkOrder {
				holdStart = true
				stored.addEvent(fmt.Sprintf("Autopilot created %s and queued its start: it starts once %s.",
					actionName(action.AssistantAction), found.Once()), now)
				noted = true
			} else if found.workOrderID != "" && implementing(states[found.workOrderID]) && planned(*action) {
				// It plans while the work it follows is built, and
				// implements once that has merged (ADR-037).
				if !action.PlansEarly {
					action.PlansEarly = true
					stored.addEvent(fmt.Sprintf("Autopilot started %s to plan now: it implements once %s.",
						actionName(action.AssistantAction), found.Once()), now)
					noted = true
				}
			} else {
				if !action.Queued {
					action.Queued = true
					stored.addEvent(fmt.Sprintf("Autopilot queued %s: it starts once %s.",
						actionName(action.AssistantAction), found.Once()), now)
					noted = true
				}
				continue
			}
		}
		// Work orders run side by side up to the safety cap; a start beyond
		// it waits for a slot (ADR-036, revised).
		// Planning early takes no slot: it counts once it implements.
		if starts := (action.Type == featureartifact.AssistantStartWorkOrder && !action.PlansEarly) ||
			(action.Type == featureartifact.AssistantCreateWorkOrder && !holdStart && !action.Brief); starts {
			if *running >= ceiling {
				if action.Type == featureartifact.AssistantCreateWorkOrder {
					holdStart = true
					stored.addEvent(fmt.Sprintf("Autopilot created %s and queued its start: %s", actionName(action.AssistantAction),
						ceilingNote(*running)), now)
					noted = true
				} else {
					if !action.Queued {
						action.Queued = true
						stored.addEvent(fmt.Sprintf("Autopilot queued %s: %s", actionName(action.AssistantAction),
							ceilingNote(*running)), now)
						noted = true
					}
					continue
				}
			} else {
				*running++
			}
		}
		action.Queued = false
		action.AutoTried = true
		if action.Type == featureartifact.AssistantContinueWorkOrder || action.Type == featureartifact.AssistantRecoverWorkOrder {
			if service.continuedEnough(scope, look.scope, &stored, action.WorkOrderID) {
				action.LeftForUser = true
				action.LeftReason = fmt.Sprintf("It was continued %d times on its own; the next try is yours to approve.", maxAutoContinues)
				stored.addEvent(fmt.Sprintf("Autopilot has continued %s %d times; the next try is yours to approve.",
					action.WorkOrderID, maxAutoContinues), now)
				noted = true
				continue
			}
		}
		if action.Type == featureartifact.AssistantCreateWorkOrder && action.VisionItemID != "" && claimed(action.VisionItemID) {
			action.LeftForUser = true
			action.LeftReason = "Its vision item already has a work order."
			stored.addEvent(fmt.Sprintf("Autopilot left %s for you: its vision item already has a work order.",
				actionName(action.AssistantAction)), now)
			noted = true
			continue
		}
		switch action.Type {
		case featureartifact.AssistantCreateWorkOrder:
			claims[action.VisionItemID] = append(claims[action.VisionItemID], "")
		case featureartifact.AssistantCloseWorkOrder:
			closing[target] = true
		}
		action.HoldStart = holdStart
		if !waits && released != nil {
			// What it waited for is done. Elsewhere, or to go live, it is
			// said where it was queued, as the start alone would not.
			if released.ProjectID != "" || released.Deployed {
				stored.addEvent(fmt.Sprintf("%s: autopilot starts %s.", capitalized(released.Once()),
					actionName(action.AssistantAction)), now)
			}
			action.Waits = nil
		}
		apply = append(apply, *action)
	}
	if len(apply) == 0 && !noted {
		return nil, nil
	}
	stored.UpdatedAt = now
	return apply, service.write(stored)
}

// workOrders lists a project's work orders the assistant created, as stored
// with each (ADR-027), and every work order's title and state. Whatever her
// say, the user's own work orders stay theirs (ADR-041).
func (service *Service) workOrders(
	ctx context.Context, scope string,
) (map[string]bool, map[string]string, map[string]feature.State) {
	ours, titles, states := map[string]bool{}, map[string]string{}, map[string]feature.State{}
	if service.config.Features == nil || !inProject(scope) {
		return ours, titles, states
	}
	features, err := service.config.Features.List(ctx, scope)
	if err != nil {
		return ours, titles, states
	}
	for _, item := range features {
		titles[item.ID], states[item.ID] = item.Title, item.State
		if item.CreatedBy == feature.CreatedByAssistant {
			ours[item.ID] = true
		}
	}
	return ours, titles, states
}

// running counts a project's work orders that are being worked on: planned,
// implemented, or reviewed. Sessions are the user's, background work
// Commitarium's own, and work waiting to merge needs no agent. Work that
// plans early (early) counts only once it implements (ADR-037).
func (service *Service) running(ctx context.Context, scope string, early map[string]bool) int {
	if service.config.Features == nil || !inProject(scope) {
		return 0
	}
	features, err := service.config.Features.List(ctx, scope)
	if err != nil {
		return 0
	}
	running := 0
	for _, item := range features {
		if item.Background || item.Kind == feature.KindSession {
			continue
		}
		switch {
		case item.State == feature.StatePlanning && early[item.ID]:
		case item.State == feature.StatePlanning, item.State == feature.StateImplementing,
			item.State == feature.StateReviewing:
			running++
		}
	}
	return running
}

// earlyPlanners are the work orders autopilot started to plan early
// (ADR-037).
func (stored record) earlyPlanners() map[string]bool {
	early := map[string]bool{}
	for _, action := range stored.everyAction() {
		if action.PlansEarly && action.Status == ActionApplied && action.WorkOrderID != "" {
			early[action.WorkOrderID] = true
		}
	}
	return early
}

// implementing reports whether work is past its plan: it has a published,
// reviewed plan, and its code is being written, reviewed, or merged.
func implementing(state feature.State) bool {
	switch state {
	case feature.StateImplementing, feature.StateReviewing, feature.StateReadyToMerge:
		return true
	}
	return false
}

// plansFirst reports whether a start runs a documented plan before it
// implements, so it can plan early: its own steps, or else its work
// order's. Quick work has no plan to make early.
func plansFirst(action Action, steps map[string]project.WorkSteps) bool {
	chosen := action.Steps
	if chosen == "" {
		current, known := steps[action.WorkOrderID]
		if !known {
			return false
		}
		chosen = stepsName(current)
	}
	return chosen != "quick"
}

// workSteps are the steps of a project's work orders.
func (service *Service) workSteps(ctx context.Context, scope string) map[string]project.WorkSteps {
	steps := map[string]project.WorkSteps{}
	if service.config.Features == nil || !inProject(scope) {
		return steps
	}
	features, err := service.config.Features.List(ctx, scope)
	if err != nil {
		return steps
	}
	for _, item := range features {
		steps[item.ID] = item.Steps
	}
	return steps
}

// ImplementationHold says whether a work order autopilot started to plan
// early waits before it implements, and why in plain words: the work it
// follows has not merged, or as many work orders as may run at once already
// do (ADR-037). Any other work order is not held.
func (service *Service) ImplementationHold(ctx context.Context, scope, workOrderID string) (string, bool) {
	stored, err := service.readProject(ctx, scope)
	if err != nil {
		return "", false
	}
	var start *Action
	every := stored.everyAction()
	for index := range every {
		action := &every[index]
		if action.PlansEarly && action.Status == ActionApplied && action.WorkOrderID == workOrderID &&
			(start == nil || action.UpdatedAt.After(start.UpdatedAt)) {
			start = action
		}
	}
	if start == nil {
		return "", false
	}
	_, titles, states := service.workOrders(ctx, scope)
	if found, waits := service.waitsFor(ctx, scope, *start, stored.everyAction(), titles, states); waits && found.gone == "" {
		return execution.ImplementationWaitReason(found.Once()), true
	}
	if running := service.running(ctx, scope, stored.earlyPlanners()); running >= SafetyCap {
		return execution.ImplementationSlotReason(running), true
	}
	return "", false
}

func ceilingNote(running int) string {
	return fmt.Sprintf("%d work orders already run here, the most at once. It starts when one "+
		"of them is done or waits to merge.", running)
}

// QueuedStarts says, by work order, what each of a project's work orders
// waits for before autopilot starts it: a queued start action. The user may
// still start one; it then no longer waits.
func (service *Service) QueuedStarts(ctx context.Context, scope string) (map[string]Wait, error) {
	stored, err := service.readProject(ctx, scope)
	if err != nil {
		return nil, err
	}
	queued := map[string]Wait{}
	var titles map[string]string
	for _, action := range stored.everyAction() {
		if action.Type != featureartifact.AssistantStartWorkOrder || action.Status != ActionProposed ||
			!action.Queued || action.WorkOrderID == "" {
			continue
		}
		if action.Waits != nil {
			queued[action.WorkOrderID] = *action.Waits
			continue
		}
		if titles == nil {
			_, titles, _ = service.workOrders(ctx, scope)
		}
		queued[action.WorkOrderID] = Wait{Title: followsName(action.After, titles)}
	}
	return queued, nil
}

// followsTitle is the title of the work an action follows: as autopilot
// last found it, or as After names it by ID or title.
func (action Action) followsTitle(titles map[string]string) string {
	if action.Waits != nil && action.Waits.Title != "" {
		return action.Waits.Title
	}
	return followsName(action.After, titles)
}

// followsName is the title of the work an action follows, as After names
// it by ID or title.
func followsName(after string, titles map[string]string) string {
	if title := titles[strings.TrimSpace(after)]; title != "" {
		return title
	}
	return strings.TrimSpace(after)
}

// CreatorMarker records that the assistant created work orders.
type CreatorMarker interface {
	MarkCreatedByAssistant(ctx context.Context, projectID string, featureIDs []string) error
}

// MarkCreatedWork records as the assistant's the work orders its
// conversations show it created (applied create_work_order actions), for
// work orders from before their creator was stored (ADR-027). Everything
// else stays the user's. It is safe to repeat: it only ever marks the
// assistant's.
func (service *Service) MarkCreatedWork(ctx context.Context, marker CreatorMarker) error {
	created := map[string][]string{}
	for _, scope := range service.projectScopes() {
		stored, err := service.readEvery(scope)
		if err != nil {
			return err
		}
		for _, action := range stored.everyAction() {
			if action.Type == featureartifact.AssistantCreateWorkOrder && action.Status == ActionApplied &&
				action.WorkOrderID != "" {
				created[scope] = append(created[scope], action.WorkOrderID)
			}
		}
	}
	for scope, ids := range created {
		if err := marker.MarkCreatedByAssistant(ctx, scope, ids); err != nil {
			return err
		}
	}
	return nil
}

// mayAct reports whether the assistant may act on a work order without the
// user's approval (ADR-027): one it created, as stored with the work order
// (ours) or as its applied create shows, or one the user handed it with the
// goal. Every other work order is the user's.
func (stored record) mayAct(workOrderID string, ours map[string]bool) bool {
	return stored.Goal.Hands(workOrderID) || stored.made(workOrderID, ours)
}

// made reports whether the assistant created a work order, as stored with
// it (ours) or as its applied create shows.
func (stored record) made(workOrderID string, ours map[string]bool) bool {
	if ours[workOrderID] {
		return true
	}
	for _, action := range stored.everyAction() {
		if action.Type == featureartifact.AssistantCreateWorkOrder && action.Status == ActionApplied &&
			action.WorkOrderID == workOrderID {
			return true
		}
	}
	return false
}

// AutopilotHandles reports whether autopilot is still on a work order that
// blocked or failed at blockedAt, so it need not ask for the user yet. It is
// while the work order is autopilot's (a goal item, or any of the
// assistant's own work where it builds everything; never the user's own),
// has continues left, and the assistant has yet to answer the blocker or has
// proposed a continue that autopilot is about to apply. Once the assistant
// answered without one, or left one for the user, the work order needs the
// user. Her actions on the project from its workspace's chats count as its
// own chats' do, and the chat that hears of the blocker may be the
// workspace's (W3).
func (service *Service) AutopilotHandles(ctx context.Context, scope, workOrderID string, blockedAt time.Time) bool {
	ours, _, _ := service.workOrders(ctx, scope)
	if _, err := service.Readiness(ctx); err != nil {
		return false
	}
	at, err := service.eventsAt(ctx, scope)
	if err != nil {
		return false
	}
	stored, err := service.readProject(ctx, scope)
	if err != nil || stored.AutoContinues[workOrderID] >= maxAutoContinues {
		return false
	}
	if _, watched := stored.Watched[workOrderID]; !watched {
		return false
	}
	// Work that is hers to finish she recovers too, goal or not.
	inGoal := service.handedWork(ctx, scope)[workOrderID]
	if stored.Goal.active() {
		for _, item := range stored.Goal.Items {
			inGoal = inGoal || item.WorkOrderID == workOrderID
		}
	}
	if !stored.mayAct(workOrderID, ours) {
		return false
	}
	for _, action := range stored.everyAction() {
		if (action.Type == featureartifact.AssistantContinueWorkOrder || action.Type == featureartifact.AssistantRecoverWorkOrder) &&
			action.WorkOrderID == workOrderID &&
			action.Status == ActionProposed {
			// One she took, or the goal's, applies once tried; one she asks
			// about, or one tried already, waits for the user (ADR-041).
			return !action.AutoTried && (taken(action) || stored.Goal.drivesItem(action.AssistantAction))
		}
	}
	if !inGoal {
		return false
	}
	if service.busyOn(at, workOrderID) {
		return true
	}
	// The chat that hears of the blocker is the one that answers it: one
	// of the project's, of its workspace's, or Mayka's own.
	hears := routeWorkOrder(at, workOrderID)
	chats := at.chatsIn(hears.scope)
	if hears.chat == "" {
		// The most recently used open chat.
		if index := slices.IndexFunc(chats, func(chat chatState) bool { return !chat.Archived }); index >= 0 {
			hears.chat = chats[index].ID
		} else if hears.scope == scope {
			hears.chat = stored.Chat
		}
	}
	for _, chat := range chats {
		if chat.ID != hears.chat {
			continue
		}
		for _, message := range chat.Messages {
			if message.Role == "assistant" && !message.OccurredAt.Before(blockedAt) {
				return false
			}
		}
	}
	return true
}

// busy reports whether any of a scope's chats runs a turn or has events
// waiting for one.
func (service *Service) busy(scope string, chats []chatState) bool {
	shared, err := service.sharedOf(scope)
	if err != nil {
		return false
	}
	for _, chat := range chats {
		if chat.Status == StatusRunning || len(shared.PendingEvents[chat.ID]) > 0 {
			return true
		}
	}
	return false
}

// busyOn reports whether a turn runs or waits where a project's work order
// is acted on: the project's chats, its workspace's, and Mayka's own chat
// when the work order's news goes there. Her own chat talks of every
// project, so a turn there counts only for work it started.
func (service *Service) busyOn(at eventsFor, workOrderID string) bool {
	if service.busy(at.project, at.chats) || (at.group != "" && service.busy(at.group, at.groupChats)) {
		return true
	}
	return routeWorkOrder(at, workOrderID).scope == TopLevel && service.busy(TopLevel, at.own)
}

// readEvery reads the scope's most recently used chat with every other
// chat's actions, to read the whole project's.
func (service *Service) readEvery(scope string) (record, error) {
	stored, err := service.read(scope)
	if err != nil {
		return record{}, err
	}
	stored.elsewhere = service.actionsElsewhere(stored)
	return stored, nil
}

// AutopilotActiveAt is when autopilot last moved a work order on: the
// latest change to one of the assistant's actions on it, or now while the
// assistant is in a turn or one waits to start. A blocker autopilot keeps
// working on does not stall. Her actions on it from its workspace's chats
// count, and so does a turn there (W3).
func (service *Service) AutopilotActiveAt(ctx context.Context, scope, workOrderID string) time.Time {
	at, err := service.eventsAt(ctx, scope)
	if err != nil {
		return time.Time{}
	}
	if service.busyOn(at, workOrderID) {
		return service.now()
	}
	var latest time.Time
	stored, err := service.readProject(ctx, scope)
	if err != nil {
		return time.Time{}
	}
	for _, action := range stored.everyAction() {
		if action.WorkOrderID == workOrderID && action.UpdatedAt.After(latest) {
			latest = action.UpdatedAt
		}
	}
	return latest
}

// isApp reports whether a project is used as an app (APPS_PLAN.md): how the
// assistant speaks to its user, not how freely it acts.
func (service *Service) isApp(ctx context.Context, scope string) bool {
	if !inProject(scope) {
		return false
	}
	stored, err := service.config.Projects.GetByID(ctx, scope)
	return err == nil && stored.App
}

// Driving reports whether the user handed Mayka work in a project that she
// has not finished: a goal is on there (ADR-044). There is no level beside
// it, and a workspace holds none of its own.
func (service *Service) Driving(_ context.Context, scope string) bool {
	if !inProject(scope) {
		return false
	}
	shared, err := service.sharedOf(scope)
	return err == nil && shared.Goal.active()
}

// handedWork are a project's work orders that are Mayka's to finish, merge
// included: those that merge by themselves once their gates pass, as work
// created for a goal's item or on the user's word does (ADR-044).
func (service *Service) handedWork(ctx context.Context, scope string) map[string]bool {
	handed := map[string]bool{}
	if service.config.Features == nil || !inProject(scope) {
		return handed
	}
	features, err := service.config.Features.List(ctx, scope)
	if err != nil {
		return handed
	}
	for _, item := range features {
		if item.MergePolicy == project.MergePolicyAutoAfterGates {
			handed[item.ID] = true
		}
	}
	return handed
}

// note adds an event line to a scope's most recently used chat.
func (service *Service) note(scope, text string) error {
	stored, done, err := service.open(scope, "")
	if err != nil {
		return err
	}
	defer done()
	// A step the watcher retries each look (a launch whose setup is refused
	// until an agent has usage again, say) is noted once, not every time.
	if last := len(stored.Messages) - 1; last >= 0 && stored.Messages[last].Role == "event" && stored.Messages[last].Text == text {
		return nil
	}
	now := service.now()
	stored.addEvent(text, now)
	stored.UpdatedAt = now
	return service.write(stored)
}

func (stored *record) addEvent(text string, at time.Time) {
	stored.Messages = append(stored.Messages, Message{
		ID: messageID(*stored, len(stored.Messages)), Role: "event", Text: text, OccurredAt: at,
	})
}

// sentAtOnce reports whether an action is always taken, without a card: it
// only talks to a helper, writes a plan (her own writing: nothing is built
// from a plan until the user builds it), records her say, or drops an item
// the user said to skip from their goal.
func sentAtOnce(kind featureartifact.AssistantActionType) bool {
	return kind == featureartifact.AssistantAnswerHelper || kind == featureartifact.AssistantResearch ||
		kind == featureartifact.AssistantDelegate || kind == featureartifact.AssistantRevise ||
		kind == featureartifact.AssistantUpdatePlan ||
		kind == featureartifact.AssistantSetSay ||
		kind == featureartifact.AssistantDropGoalItem
}

func actionName(action featureartifact.AssistantAction) string {
	if action.Type == featureartifact.AssistantAnswerHelper {
		return "your answer to a helper's question"
	}
	if action.Type == featureartifact.AssistantRevise {
		return "your change for helper " + action.Helper
	}
	if action.Type == featureartifact.AssistantWithdrawCard {
		return "your withdrawal of card " + action.CardID
	}
	if action.Title != "" {
		return fmt.Sprintf("%q", action.Title)
	}
	return "the " + strings.ReplaceAll(string(action.Type), "_", " ") + " for " + action.WorkOrderID
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

// goalInstructions tell the assistant about an active goal.
func goalInstructions(goal *Goal) string {
	if !goal.active() {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n\nAutopilot is on. The user's goal: " + goal.Title + ". Its items:\n")
	for _, item := range goal.Items {
		state := "open"
		switch {
		case item.Done:
			state = "done"
		case item.WorkOrderID != "":
			state = "work order " + item.WorkOrderID
		}
		builder.WriteString(fmt.Sprintf("- %s %s (item %s): %s\n", item.Label, item.Title, item.ID, state))
	}
	for _, item := range goal.Dropped {
		builder.WriteString(fmt.Sprintf("- %s %s (item %s): dropped, %s\n", item.Label, item.Title, item.ID,
			orNothing(item.Reason)))
	}
	builder.WriteString("Dropped items no longer count toward the goal. When the user says to skip one of its " +
		"open items, take drop_goal_item for it with their reason, and record the skip in your say's words. ")
	builder.WriteString("Drive these items to merged. Propose create_work_order with the item's vision_item_id for " +
		"an item without a work order and without a create card already waiting (autopilot applies a waiting one; " +
		"never propose a second for the same item), start_work_order for one that is drafted, and change_models when a run " +
		"needs a different model. Commitarium applies your actions for these items at once, without the user's " +
		"approval, except those using a premium model. Start every item whose real dependencies have merged, " +
		"side by side like a team, as many as the agents' usage left can carry without running out mid-work (say " +
		"in a line what you hold back and why): work orders run side by side and merge one at a time, each lead bringing in " +
		"what merged before it and resolving any conflicts. Touching the same screens or files is fine. Set builds_on " +
		"only when an item needs another's code or result, or both rewrite the same thing wholesale: an item " +
		"waits on the plan's foundation, or on an item whose behaviour it truly uses (its description says " +
		"\"Needs: …\"), never on a sibling that only adds to the same page; put first the one it grows out of, which the Work graph draws it on. Work that waits still plans early, " +
		"once the work it follows is implementing. Where the " +
		"plan gives an order, plan in waves and start each wave together. Restart a goal item that is back in Ready. When one is blocked or failed, recover it " +
		"with recover_work_order the way its blocker calls for (see How you recover blocked work); one at its round " +
		"limit, as How you handle round limits says. When a work " +
		"order needs the user (a question about the product, a merge approval, a secret), tell the user exactly " +
		"what it needs. When autopilot made a duplicate work order for an item, propose close_work_order for the one that " +
		"does not deliver it; autopilot closes its own duplicates. When a goal item's work order has run out of " +
		"recovery, propose close_work_order for it together with create_work_order for the same vision_item_id; " +
		"autopilot replaces it. Outside the goal, take or ask as How you work here says. A work order the user created by " +
		"hand after the goal started is theirs, even on a goal item: actions on it wait for their approval unless " +
		"they ask you in the chat to act on it.")
	return builder.String()
}

// planLevels maps a project's work orders and vision items to their
// priority level; none outside a project or without a vision.
func (service *Service) planLevels(ctx context.Context, scope string) map[string]int {
	if service.config.Visions == nil || !inProject(scope) {
		return nil
	}
	stored, err := service.config.Visions.Get(ctx, scope)
	if err != nil {
		return nil
	}
	return vision.Levels(stored.Plan)
}

// actionLevel is the priority level of the work an action starts: its
// vision item's, or its work order's; work outside the plan goes last.
func actionLevel(action Action, levels map[string]int) int {
	if level, ok := levels[action.VisionItemID]; ok && action.VisionItemID != "" {
		return level
	}
	if level, ok := levels[action.WorkOrderID]; ok && action.WorkOrderID != "" {
		return level
	}
	return math.MaxInt
}
