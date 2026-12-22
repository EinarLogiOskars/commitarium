package conversations

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Events (ASSISTANT_PLAN.md phase 3): the coordinator watches the work in
// each project whose conversation the user has started, notes what happened
// in a chat, and wakes the assistant there for what matters, one turn at a
// time per chat. An event goes to the chat whose action created or started
// its work order, autopilot's to the chat that started the goal, and the
// rest to the most recently used chat (ADR-038). Events that arrive while a
// chat's turn runs wait for its next turn.

type RunReader interface {
	RunsForFeature(ctx context.Context, featureID string) ([]execution.Run, error)
}

type LimitWaitReader interface {
	LimitWaitForRun(ctx context.Context, runID string) (execution.LimitWait, error)
}

type RetryWaitReader interface {
	RetryWaitForRun(ctx context.Context, runID string) (execution.RetryWait, error)
}

// RecoveryReader reads the recoveries tried on a run (ADR-032).
type RecoveryReader interface {
	RunRecoveries(ctx context.Context, runID string) ([]execution.Recovery, error)
}

// Event is something that happened in a project. Wake asks for the
// assistant's turn; otherwise it is only noted in the conversation, where
// the drawer's dot shows it, and the assistant reads the project's current
// state on its next turn anyway. News wakes it only where it drives the work
// (an autopilot goal, or building everything): there it moves on from it;
// elsewhere it would only repeat it.
type Event struct {
	Text string
	// Driven is the line the chat shows instead of Text where the assistant
	// drives the work: it handles the step itself, so the user is not
	// told they are waited for. The assistant still hears Text.
	Driven string
	Wake   bool
	News   bool
	// WorkOrderID is the work order it is about, which decides its chat.
	WorkOrderID string
}

// Watcher turns changes in the projects' work into events.
type Watcher struct {
	Service  *Service
	Features FeatureLister
	Runs     RunReader
	// Visions lets the watcher follow an autopilot goal, and Apply runs the
	// actions autopilot takes over, as the user's approval would.
	Visions VisionReader
	Apply   func(ctx context.Context, scope, actionID string) error
	// SetUp sets a new app up on the stack its vision recommends, as the
	// project's own setup does (launch.go).
	SetUp func(ctx context.Context, projectID string, presets []string, frameworks string) error
	// LimitWaits, when set, tells a usage-limit wait from a blocker: it
	// resumes on its own, so it does not wake the assistant.
	LimitWaits LimitWaitReader
	// RetryWaits, when set, tells an interrupted turn that retries on its own
	// from a blocker, so it neither wakes the assistant nor spends
	// autopilot's continues.
	RetryWaits RetryWaitReader
	// Recoveries, when set, tells a work order's first round limit, which
	// the assistant handles, from one after it did, which is the user's.
	Recoveries RecoveryReader
	// Toolchains and VisionSessions let the facts and the idle look see a
	// project's stack and a vision being written; VisionSessions also lets
	// each look store a vision the assistant has finished writing.
	// AgentLimited, when set, tells the idle look the assistant's agent is at
	// its usage limit (idle.go).
	Toolchains     ToolchainReader
	VisionSessions VisionSessions
	AgentLimited   func(ctx context.Context, agentID string) bool
	// Helpers, when set, reads the helpers the assistant started, so their
	// questions and results come back to it (helpers.go).
	Helpers HelperReader
	// ReleaseImplementation, when set, has a run that planned early look
	// again at whether it may implement (ADR-037).
	ReleaseImplementation func(ctx context.Context, runID string) error
}

// watchEvery is how often the watcher looks at the projects' work.
const watchEvery = 20 * time.Second

// Run watches until ctx ends.
func (watcher Watcher) Run(ctx context.Context) {
	ticker := time.NewTicker(watchEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			watcher.Tick(ctx)
		case <-watcher.Service.nudge:
			watcher.Tick(ctx)
		}
	}
}

// Tick looks once at every watched project.
func (watcher Watcher) Tick(ctx context.Context) {
	watcher.Service.RetryDueSignIns(ctx)
	// No projects at all means records that are missing, as during a failed
	// restore, not that every project was deleted: their chats must survive.
	projects, err := watcher.Service.config.Projects.List(ctx)
	if err != nil || len(projects) == 0 {
		return
	}
	groups := watcher.Service.groupScopes()
	scopes := watcher.Service.projectScopes()
	// A workspace's project with no chats of its own is watched too: its
	// events go to the workspace's chats (W3).
	for _, member := range projects {
		if member.GroupID != "" && slices.Contains(groups, member.GroupID) && !slices.Contains(scopes, member.ID) {
			scopes = append(scopes, member.ID)
		}
	}
	// So is a project Mayka's own chat acted in: work she started there
	// reports to her own chat, whether or not the project has chats.
	reached := watcher.Service.ownChatProjects()
	for _, each := range projects {
		if slices.Contains(reached, each.ID) && !slices.Contains(scopes, each.ID) {
			scopes = append(scopes, each.ID)
		}
	}
	for _, scope := range scopes {
		if watcher.Service.forgetIfDeleted(ctx, scope) {
			continue
		}
		watcher.settleVision(ctx, scope)
		watcher.followHelpers(ctx, scope)
		if err := watcher.Service.observe(ctx, scope, watcher.snapshot); err != nil {
			log.Printf("assistant events for %s: %v", scope, err)
		}
		watcher.launch(ctx, scope)
		watcher.releaseHeld(ctx, scope)
		watcher.autopilot(ctx, scope)
		watcher.idleLook(ctx, scope)
		watcher.Service.tendLibrary(ctx, scope)
	}
	// A workspace's chats have no project's work of their own, but like the
	// top level's they hear their helpers and queued messages, and what they
	// take on their projects applies in those projects' looks.
	for _, scope := range groups {
		if watcher.Service.forgetIfDeleted(ctx, scope) {
			continue
		}
		watcher.followHelpers(ctx, scope)
		watcher.autopilot(ctx, scope)
		// A project with no chats of its own has no look above.
		for _, target := range watcher.Service.groupTargets(ctx, scope) {
			watcher.autopilot(ctx, target)
		}
		if err := watcher.Service.wakeChats(ctx, scope); err != nil {
			log.Printf("assistant events for %s: %v", scope, err)
		}
		watcher.Service.tendLibrary(ctx, scope)
	}
	// The top level has no project's work, but research it started comes
	// back to it, and is sent without a card (research.go). What Mayka's
	// own chat takes on a project applies in that project's look.
	watcher.followHelpers(ctx, TopLevel)
	watcher.autopilot(ctx, TopLevel)
	for _, target := range watcher.Service.groupTargets(ctx, TopLevel) {
		watcher.autopilot(ctx, target)
	}
	if err := watcher.Service.wakeChats(ctx, TopLevel); err != nil {
		log.Printf("assistant events for %s: %v", TopLevel, err)
	}
	watcher.Service.tendLibrary(ctx, TopLevel)
}

// wakeChats folds in each of a scope's chats' finished turns, and starts
// the turn for what waits in each: events, and the user's messages queued
// while the assistant answered.
func (service *Service) wakeChats(ctx context.Context, scope string) error {
	chats, err := service.chatsOf(scope)
	if err != nil {
		return err
	}
	for _, chat := range chats {
		if err := service.wakeIfWaiting(ctx, scope, chat.ID); err != nil {
			return err
		}
	}
	return nil
}

// wakeIfWaiting folds in a chat's finished turn and starts the turn for what
// waits in it.
func (service *Service) wakeIfWaiting(ctx context.Context, scope, chat string) error {
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return err
	}
	defer done()
	if stored.Status == StatusRunning {
		// refresh writes what it folds in.
		if stored, err = service.refresh(ctx, stored); err != nil || stored.Status == StatusRunning {
			return err
		}
	}
	if (len(stored.PendingEvents) == 0 && len(stored.Queued) == 0) || stored.SignIn != nil {
		return nil
	}
	settings, err := service.Readiness(ctx)
	if err != nil || settings.Agent == "" || settings.Model == "" {
		return err
	}
	return service.startWaitingTurn(ctx, stored, settings)
}

// settleVision stores a vision the assistant has finished writing: the
// vision service stores it only when its conversation is read, and nothing
// else here reads it while the Vision page is closed. A new app's launch,
// autopilot and the assistant's turns then see the vision once it is written.
func (watcher Watcher) settleVision(ctx context.Context, scope string) {
	if watcher.VisionSessions != nil {
		_, _ = watcher.VisionSessions.OpenSession(ctx, scope)
	}
}

// releaseHeld has each run that planned early and waits to implement look
// again once what held it changed: the work it follows merged, or a slot
// freed (ADR-037). The wait is the run's own, so this picks it up after a
// restart too.
func (watcher Watcher) releaseHeld(ctx context.Context, scope string) {
	if watcher.ReleaseImplementation == nil || watcher.Runs == nil {
		return
	}
	stored, err := watcher.Service.readProject(ctx, scope)
	if err != nil {
		return
	}
	_, _, states := watcher.Service.workOrders(ctx, scope)
	for workOrderID := range stored.earlyPlanners() {
		if states[workOrderID] != feature.StatePlanning {
			continue
		}
		runs, err := watcher.Runs.RunsForFeature(ctx, workOrderID)
		if err != nil {
			continue
		}
		run, ok := newest(runs)
		if !ok || run.Paused || run.Status != execution.RunStatusWaitingForUser ||
			run.WaitKind != execution.RunWaitKindPhaseCheckpoint || !execution.HeldBeforeImplementation(run.Reason) {
			continue
		}
		if reason, _ := watcher.Service.ImplementationHold(ctx, scope, workOrderID); reason == run.Reason {
			continue
		}
		if err := watcher.ReleaseImplementation(ctx, run.ID); err != nil {
			log.Printf("release %s to implement: %v", workOrderID, err)
		}
	}
}

// ApplyTaken applies at once what a watcher look would: an action Mayka took
// with her tool during her turn (act.go).
func (watcher Watcher) ApplyTaken(ctx context.Context, scope string) {
	watcher.autopilot(ctx, scope)
}

// autopilot applies the actions autopilot takes over. One that fails stays
// a card for the user, with a note saying why, unless it failed because it
// was no longer needed.
func (watcher Watcher) autopilot(ctx context.Context, scope string) {
	if watcher.Apply == nil {
		return
	}
	lock := watcher.Service.autopilotLock(scope)
	lock.Lock()
	defer lock.Unlock()
	actions, err := watcher.Service.autopilotActions(ctx, scope)
	if err != nil {
		log.Printf("autopilot for %s: %v", scope, err)
		return
	}
	for _, action := range actions {
		// The chat that holds it: the project's, or its workspace's.
		where := action.scope
		if where == "" {
			where = scope
		}
		err := watcher.Apply(ctx, where, action.ID)
		if err != nil && watcher.Service.settleIfStale(ctx, where, scope, action) {
			// Refused only because its work order got there first: nothing
			// waits for the user.
			continue
		}
		if err := watcher.Service.autopilotOutcome(where, action, err); err != nil {
			log.Printf("autopilot outcome for %s: %v", where, err)
		}
	}
}

// maxRefusals bounds how often in a row the assistant hears that autopilot
// could not apply its action, so a choice it cannot fix comes back to the
// user instead of spending turns.
const maxRefusals = 2

// autopilotOutcome records what became of an action autopilot applied. A
// refused one stays a card for the user, with a note saying why, and wakes
// the assistant with the reason so it can choose again (ADR-027: the
// coordinator refuses agents that cannot run, but never picks others).
func (service *Service) autopilotOutcome(scope string, action Action, applyErr error) error {
	// The chat that proposed it hears what became of it.
	chat, err := service.chatOfAction(context.Background(), scope, action.ID)
	if errors.Is(err, ErrNotFound) {
		chat = ""
	} else if err != nil {
		return err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return err
	}
	defer done()
	now := service.now()
	if applyErr == nil {
		changed := stored.Refusals != 0
		stored.Refusals = 0
		if action.HoldStart {
			// The work order exists as a draft; queue its start behind the
			// work it follows.
			for _, applied := range stored.Actions {
				if applied.ID != action.ID || applied.WorkOrderID == "" {
					continue
				}
				start := applied.AssistantAction
				start.Type = featureartifact.AssistantStartWorkOrder
				stored.Actions = append(stored.Actions, Action{
					ID: action.ID + "_start", MessageID: action.MessageID, AssistantAction: start,
					Status: ActionProposed, Queued: true, Waits: applied.Waits, UpdatedAt: now,
				})
				changed = true
				break
			}
		}
		if !changed {
			return nil
		}
		stored.UpdatedAt = now
		return service.write(stored)
	}
	// A card the user approves later starts what it creates; until then it
	// is left for them.
	for index := range stored.Actions {
		if stored.Actions[index].ID == action.ID {
			stored.Actions[index].HoldStart = false
			stored.Actions[index].PlansEarly = false
			stored.Actions[index].LeftForUser = true
			stored.Actions[index].LeftReason = "Commitarium could not apply it: " + strings.TrimSuffix(applyErr.Error(), ".") + "."
		}
	}
	name := actionName(action.AssistantAction)
	stored.addEvent(fmt.Sprintf("Autopilot could not apply %s: %v. It waits for your approval.", name, applyErr), now)
	stored.Refusals++
	if stored.Refusals <= maxRefusals {
		stored.PendingEvents = append(stored.PendingEvents, fmt.Sprintf(
			"Commitarium could not apply your action %s: %v. It waits for the user as a card.", name, applyErr))
		service.nudgeWatcher()
	}
	stored.UpdatedAt = now
	return service.write(stored)
}

// work is a work order or session as the watcher sees it.
type work struct {
	Title, Reason, LimitAgent string
	Session                   bool
	AutoMerge                 bool
	Retrying                  bool
	// RoundCapHandled says the assistant already handled a round limit of
	// the work order.
	RoundCapHandled bool
	State           feature.State
	RunID           string
	RunStatus       execution.RunStatus
	WaitKind        execution.RunWaitKind
}

func (item work) signature() string {
	if item.State.IsTerminal() || item.RunID == "" {
		return string(item.State)
	}
	signature := strings.Join([]string{
		string(item.State), item.RunID, string(item.RunStatus), string(item.WaitKind), item.LimitAgent,
	}, "|")
	// Only when retrying, so the signatures already stored stay the same.
	if item.Retrying {
		signature += "|retrying"
	}
	if item.RoundCapHandled {
		signature += "|round-cap-handled"
	}
	return signature
}

// view is a project as the watcher sees it: its work by work order, and
// its vision plan when it has one.
type view struct {
	Work map[string]work
	Plan *featureartifact.VisionPlan
}

func (watcher Watcher) snapshot(ctx context.Context, projectID string) (view, error) {
	seen := view{}
	if watcher.Visions != nil {
		if current, err := watcher.Visions.Get(ctx, projectID); err == nil {
			seen.Plan = &current.Plan
		}
	}
	if watcher.Features == nil {
		// A watcher that cannot read work orders sees none.
		seen.Work = map[string]work{}
		return seen, nil
	}
	features, err := watcher.Features.List(ctx, projectID)
	if err != nil {
		return view{}, err
	}
	seen.Work = make(map[string]work, len(features))
	for _, item := range features {
		// Background work is Commitarium's own, except setting the preview
		// up, which the assistant can start and must hear about (ADR-028).
		if item.Background && !item.PreviewCheck {
			continue
		}
		current := work{Title: item.Title, Session: item.Kind == feature.KindSession, State: item.State}
		if !item.State.IsTerminal() {
			runs, err := watcher.Runs.RunsForFeature(ctx, item.ID)
			if err != nil {
				return view{}, err
			}
			if run, ok := newest(runs); ok {
				current.RunID, current.RunStatus, current.WaitKind, current.Reason = run.ID, run.Status, run.WaitKind, run.Reason
				current.AutoMerge = run.MergePolicy == project.MergePolicyAutoAfterGates
				if watcher.LimitWaits != nil && run.Status == execution.RunStatusWaitingForUser &&
					run.WaitKind == execution.RunWaitKindBlocker {
					if wait, err := watcher.LimitWaits.LimitWaitForRun(ctx, run.ID); err == nil {
						current.LimitAgent = wait.AgentID
					}
				}
				if watcher.Recoveries != nil && run.Status == execution.RunStatusWaitingForUser &&
					run.WaitKind == execution.RunWaitKindRoundCap {
					for _, earlier := range runs {
						if recoveries, err := watcher.Recoveries.RunRecoveries(ctx, earlier.ID); err == nil &&
							execution.RoundCapHandled(recoveries) {
							current.RoundCapHandled = true
						}
					}
				}
				if watcher.RetryWaits != nil && run.Status == execution.RunStatusWaitingForUser &&
					run.WaitKind == execution.RunWaitKindBlocker && !run.Paused {
					if wait, err := watcher.RetryWaits.RetryWaitForRun(ctx, run.ID); err == nil {
						current.Retrying = wait.DueAt != nil
					}
				}
			}
		}
		seen.Work[item.ID] = current
	}
	return seen, nil
}

func newest(runs []execution.Run) (execution.Run, bool) {
	if len(runs) == 0 {
		return execution.Run{}, false
	}
	latest := runs[0]
	for _, run := range runs[1:] {
		if run.StartedAt.After(latest.StartedAt) {
			latest = run
		}
	}
	return latest, true
}

// changes are the events between what was seen before and now. The first
// look at a project only records it.
func changes(previous map[string]string, current map[string]work) []Event {
	if previous == nil {
		return nil
	}
	ids := make([]string, 0, len(current))
	for id := range current {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	events := make([]Event, 0)
	for _, id := range ids {
		item := current[id]
		// A new work order counts too: one that blocked before the first look
		// (a lead can give up in seconds) would otherwise never be heard of.
		if before, seen := previous[id]; seen && before == item.signature() {
			continue
		}
		if event, ok := item.event(); ok {
			event.WorkOrderID = id
			events = append(events, event)
		}
	}
	return events
}

func (item work) event() (Event, bool) {
	name := fmt.Sprintf("%q", item.Title)
	if item.Session {
		name = "The session " + name
	}
	reason := firstLine(item.Reason)
	with := func(text string) string {
		if reason == "" {
			return text + "."
		}
		return text + ": " + reason
	}
	switch {
	case item.State == feature.StateCompleted:
		return Event{Text: name + " merged.", Wake: true, News: true}, true
	case item.State.IsTerminal():
		return Event{}, false
	case item.State == feature.StateReady && item.RunStatus == execution.RunStatusStopped:
		// Returned to Ready to start over: under autopilot it starts again.
		return Event{Text: name + " is back in Ready to start over.", Wake: true, News: true}, true
	case item.RunStatus == execution.RunStatusFailed:
		return Event{Text: with(name + " failed"), Wake: true}, true
	case item.RunStatus != execution.RunStatusWaitingForUser:
		return Event{}, false
	case item.LimitAgent != "":
		return Event{Text: name + " is waiting for " + item.LimitAgent + "'s usage limit to reset."}, true
	case item.Retrying:
		return Event{Text: name + " was interrupted and is retrying automatically."}, true
	}
	switch item.WaitKind {
	case execution.RunWaitKindPaused:
		return Event{}, false
	case execution.RunWaitKindClarification:
		if item.Session {
			return Event{}, false
		}
		return Event{Text: name + " is waiting for the user's answer.", Wake: true}, true
	case execution.RunWaitKindMergeGate:
		if item.AutoMerge {
			// Its gates run and it merges on its own, when its turn in the
			// merge queue comes (ADR-036).
			if place, found := execution.MergeQueuePlace(item.Reason); found {
				return Event{Text: name + " is waiting to merge, " + place + "."}, true
			}
			return Event{}, false
		}
		return Event{Text: name + " is ready to merge and waits for the user's approval.", Wake: true}, true
	case execution.RunWaitKindBlocker:
		return Event{Text: with(name + " is blocked"), Wake: true}, true
	case execution.RunWaitKindRoundCap:
		if item.RoundCapHandled {
			return Event{Text: name + " reached its round limit again, after you handled it once: its agents " +
				"still could not agree.", Wake: true}, true
		}
		return Event{Text: name + " reached its round limit for the first time: its agents could not agree.",
			Wake: true}, true
	case execution.RunWaitKindPhaseCheckpoint:
		// Planned early, it implements on its own once nothing holds it
		// (ADR-037).
		if what, held := execution.ImplementationHoldWhat(item.Reason); held {
			return Event{Text: name + " is planned and implements " + what}, true
		}
		return Event{Text: with(name + " is waiting for the user"), Driven: name + " has its plan ready.",
			Wake: true}, true
	default:
		return Event{Text: with(name + " is waiting for the user"), Wake: true}, true
	}
}

// Nudge asks the watcher to look now: the work changed somewhere.
func (service *Service) Nudge() { service.nudgeWatcher() }

// nudgeWatcher asks the watcher to look now rather than at its next tick.
func (service *Service) nudgeWatcher() {
	select {
	case service.nudge <- struct{}{}:
	default:
	}
}

// projectScopes are the projects whose conversation exists: a folder of
// chats, or a single conversation stored before chats.
func (service *Service) projectScopes() []string {
	return service.storedScopes(inProject)
}

// groupScopes are the workspaces whose chats exist.
func (service *Service) groupScopes() []string {
	return service.storedScopes(IsGroup)
}

// everyScope is every scope with chats: the projects', the workspaces', and
// the top level.
func (service *Service) everyScope() []string {
	return append(append(service.projectScopes(), service.groupScopes()...), TopLevel)
}

// storedScopes are the stored scopes that match.
func (service *Service) storedScopes(match func(string) bool) []string {
	entries, err := os.ReadDir(filepath.Join(service.config.Root, "conversations"))
	if err != nil {
		return nil
	}
	scopes := make([]string, 0, len(entries))
	for _, entry := range entries {
		scope, ok := entry.Name(), entry.IsDir()
		if !ok {
			scope, ok = strings.CutSuffix(entry.Name(), ".json")
		}
		if ok && match(scope) && !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

// forgetIfDeleted removes the chats of a project or workspace that no
// longer exists and says so. A write in flight while it was deleted can
// bring its folder back after DeleteProject, and nothing else would remove
// it.
func (service *Service) forgetIfDeleted(ctx context.Context, scope string) bool {
	err := service.checkScope(ctx, scope)
	if !errors.Is(err, project.ErrNotFound) && !errors.Is(err, group.ErrNotFound) {
		return false
	}
	if IsGroup(scope) && service.config.Groups == nil {
		// Without a way to look workspaces up, none can be told deleted.
		return false
	}
	if err := service.DeleteProject(ctx, scope); err != nil {
		log.Printf("forget the chats of deleted %s: %v", scope, err)
	}
	return true
}

// observe records a project's work, notes what changed in the chat each
// change goes to, and wakes the assistant there when it is free.
func (service *Service) observe(
	ctx context.Context, scope string, snapshot func(context.Context, string) (view, error),
) error {
	seen, err := snapshot(ctx, scope)
	if err != nil {
		return err
	}
	current := seen.Work
	driving := service.buildsEverything(ctx, scope)
	// Its workspace's chats are read first: the service lock below is not
	// taken twice.
	at := service.eventsOf(ctx, scope)
	routed := map[route][]Event{}
	// before keeps the signatures the events replaced, so a chat that could
	// not be told hears of them on the next look instead of never.
	before := map[string]string{}
	closed := map[string]bool{}
	err = service.updateShared(scope, func(shared *sharedState) bool {
		events := changes(shared.Watched, current)
		for _, event := range events {
			before[event.WorkOrderID] = shared.Watched[event.WorkOrderID]
		}
		watched := make(map[string]string, len(current))
		for id, item := range current {
			watched[id] = item.signature()
		}
		changed := !sameSignatures(shared.Watched, watched)
		changed = noteMerged(shared, events, current, service.now()) || changed
		for _, event := range events {
			if state := current[event.WorkOrderID].State; state == feature.StateCompleted || state == feature.StateCancelled {
				closed[event.WorkOrderID] = true
			}
		}
		shared.Watched = watched
		chats, err := service.chatsLocked(scope)
		if err != nil {
			return changed
		}
		at.chats, at.goal = chats, shared.Goal
		for _, event := range events {
			where := routeWorkOrder(at, event.WorkOrderID)
			routed[where] = append(routed[where], event)
		}
		driving = driving || shared.Goal.active()
		if shared.Goal.active() && seen.Plan != nil {
			before := fmt.Sprint(shared.Goal.Items)
			if shared.Goal.progress(*seen.Plan, current) {
				now := service.now()
				shared.Goal.Status, shared.Goal.EndedAt = GoalDone, &now
				chat := ""
				if shared.Goal.Chat != "" && slices.ContainsFunc(chats, func(state chatState) bool {
					return state.ID == shared.Goal.Chat && !state.Archived
				}) {
					chat = shared.Goal.Chat
				}
				where := route{scope, chat}
				routed[where] = append(routed[where], Event{Text: "Autopilot finished: " + shared.Goal.Title + " is done.", Wake: true})
			}
			changed = changed || before != fmt.Sprint(shared.Goal.Items) || !shared.Goal.active()
		}
		return changed
	})
	if err != nil {
		return err
	}
	// Memories about closed work are marked to review (memory.go).
	for _, memoryScope := range service.memoryScopes(ctx, scope) {
		service.reviewClosed(memoryScope, closed)
	}
	wheres := make([]route, 0, len(routed))
	for where := range routed {
		wheres = append(wheres, where)
	}
	slices.SortFunc(wheres, func(a, b route) int {
		return strings.Compare(a.scope+"/"+a.chat, b.scope+"/"+b.chat)
	})
	outside := make([]string, 0)
	for _, where := range wheres {
		events := routed[where]
		if where.scope != scope {
			// A workspace's chat, like Mayka's own, hears of many projects:
			// each line names its own.
			if !slices.Contains(outside, where.scope) {
				outside = append(outside, where.scope)
			}
			events = slices.Clone(events)
			for index := range events {
				events[index].Text = service.aboutProject(ctx, scope, events[index].Text)
				if events[index].Driven != "" {
					events[index].Driven = service.aboutProject(ctx, scope, events[index].Driven)
				}
			}
		}
		if err := service.tell(where.scope, where.chat, events, driving); err != nil {
			service.forgetSeen(scope, routed[where], before)
			return err
		}
	}
	for _, told := range outside {
		if err := service.wakeChats(ctx, told); err != nil {
			return err
		}
	}
	service.deployIfSettled(ctx, scope, current)
	return service.wakeChats(ctx, scope)
}

// aboutProject has a line told in a workspace's chat name the project it is
// about (W3).
func (service *Service) aboutProject(ctx context.Context, projectID, text string) string {
	name := projectID
	if stored, err := service.config.Projects.GetByID(ctx, projectID); err == nil {
		name = fmt.Sprintf("“%s” (%s)", stored.Name, projectID)
	}
	return "In " + name + ": " + text
}

// forgetSeen puts back what the watcher saw of work orders whose events a
// chat was not told, so the next look reports them again.
func (service *Service) forgetSeen(scope string, events []Event, before map[string]string) {
	err := service.updateShared(scope, func(shared *sharedState) bool {
		for _, event := range events {
			if previous := before[event.WorkOrderID]; previous != "" {
				shared.Watched[event.WorkOrderID] = previous
			} else {
				delete(shared.Watched, event.WorkOrderID)
			}
		}
		return len(events) > 0
	})
	if err != nil {
		log.Printf("forget the unsent events of %s: %v", scope, err)
	}
}

// tell notes events in a chat ("" for the most recently used one), and has
// those that need the assistant wait for its next turn there.
func (service *Service) tell(scope, chat string, events []Event, driving bool) error {
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return err
	}
	defer done()
	now := service.now()
	for _, event := range events {
		shown := event.Text
		if driving && event.Driven != "" {
			shown = event.Driven
		}
		stored.addEvent(shown, now)
		if event.Wake && (!event.News || driving) {
			stored.PendingEvents = append(stored.PendingEvents, event.Text)
		}
	}
	stored.UpdatedAt = now
	return service.write(stored)
}

// startWaitingTurn starts the turn for what waited while the assistant was
// busy: the user's queued messages, and the events it has yet to hear.
func (service *Service) startWaitingTurn(ctx context.Context, stored record, settings Settings) error {
	key := fmt.Sprintf("events:%d", stored.Turn+1)
	if len(stored.Queued) == 0 {
		// What happened and how things stand, never what to do: her rules
		// and her say decide that (ADR-041).
		prompt := service.hearEvents(ctx, &stored)
		_, err := service.startTurn(ctx, stored, settings, key, "event", prompt)
		return err
	}
	texts := make([]string, 0, len(stored.Queued))
	now := service.now()
	spoken, viewing := false, ""
	for _, queued := range stored.Queued {
		texts = append(texts, withAttachments(queued.Text, queued.Attachments))
		stored.Messages = append(stored.Messages, Message{
			ID: messageID(stored, len(stored.Messages)), Role: "user", Text: queued.Text,
			Attachments: queued.Attachments, Spoken: queued.Spoken, OccurredAt: now,
		})
		// The last word decides how she answers: aloud if it was said,
		// and about the project the user was then looking at.
		spoken, viewing = queued.Spoken, queued.Viewing
	}
	stored.Queued = nil
	ctx = Viewing(ctx, viewing)
	prompt := userSays(spoken) + strings.Join(texts, "\n\n")
	if len(stored.PendingEvents) > 0 {
		prompt = service.hearEvents(ctx, &stored) + "\n\n" + prompt
	}
	_, err := service.startTurn(ctx, stored, settings, "queued:"+key, "user", prompt)
	return err
}

func sameSignatures(a, b map[string]string) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

// Report tells a project's assistant about something Commitarium saw outside
// the project's work, such as an app that failed to start, and wakes it. A
// project whose conversation was never started has nobody to tell, unless
// it is in a workspace, whose chat hears it, naming the project (W3).
func (service *Service) Report(ctx context.Context, scope, text string) error {
	text = strings.TrimSpace(text)
	if !inProject(scope) || text == "" {
		return ErrNotFound
	}
	at, err := service.eventsAt(ctx, scope)
	if err != nil || (len(at.chats) == 0 && at.group == "") {
		return err
	}
	// A new app's preview fails until its setup creates the stack; the launch
	// moves along by itself, so the assistant is not woken over it.
	if shared, err := service.sharedOf(scope); err != nil {
		return err
	} else if strings.HasPrefix(text, PreviewFailure) && shared.Launch != nil && shared.Launch.Stage != LaunchBuilding {
		return nil
	}
	where, heard := at.recent(), text
	if where.scope != scope {
		heard = service.aboutProject(ctx, scope, text)
	}
	stored, done, err := service.open(where.scope, where.chat)
	if err != nil {
		return err
	}
	// The same report from two windows is told once.
	if count := len(stored.Messages); count > 0 && stored.Messages[count-1].Role == "event" &&
		stored.Messages[count-1].Text == heard {
		done()
		return nil
	}
	now := service.now()
	stored.addEvent(heard, now)
	stored.PendingEvents = append(stored.PendingEvents, heard)
	failed := strings.HasPrefix(text, PreviewFailure)
	if failed && where.scope == scope {
		stored.PreviewFailedAt = &now
	}
	stored.UpdatedAt = now
	err = service.write(stored)
	done()
	if err == nil && failed && where.scope != scope {
		// The project's facts read it from its own state.
		err = service.updateShared(scope, func(shared *sharedState) bool {
			shared.PreviewFailedAt = &now
			return true
		})
	}
	if err == nil {
		service.nudgeWatcher()
	}
	return err
}

// PreviewFailure starts what the assistant hears when the app's preview
// failed to start, so the facts say it fails until a fix merges.
const PreviewFailure = "The app's preview failed to start"

// Wake tells a project's assistant about something the user did, such as a
// work order they created by hand where her say is Build everything
// (ADR-041), and wakes it for one turn. Unlike Report, it starts the
// project's conversation when there is none yet, since she may own the
// project whether or not the user opened it. note is the line the user
// sees; text what the assistant hears.
func (service *Service) Wake(ctx context.Context, scope, note, text string) error {
	return service.wake(ctx, scope, "", note, text, false)
}

// WakeChat wakes the assistant in one of the scope's chats, as Wake does
// in its most recently used one.
func (service *Service) WakeChat(ctx context.Context, scope, chat, note, text string) error {
	if chat == "" {
		return ErrNotFound
	}
	return service.wake(ctx, scope, chat, note, text, false)
}

// TellChat notes something in one of the scope's chats, as WakeChat does,
// for the assistant to hear with its next turn there, without starting one:
// the user's message that follows at once starts it (ADR-039: /plan and a
// message). If none comes, the watcher starts it at its next look.
func (service *Service) TellChat(ctx context.Context, scope, chat, note, text string) error {
	if chat == "" {
		return ErrNotFound
	}
	return service.wakeQuietly(ctx, scope, chat, note, text, false, false)
}

// HandOver records that Mayka's say became Build everything and wakes her
// to take the project over. Cards the user dismissed before no longer
// stand: raising her say hands that work back to her.
func (service *Service) HandOver(ctx context.Context, scope string) error {
	return service.wake(ctx, scope, "", "You handed the project to Mayka: she builds everything from here.",
		"Your say here became Build everything: you own the project now, though work orders the user created "+
			"by hand stay theirs. Cards the user dismissed before this switch no longer stand. Your state lists "+
			"what the project still lacks to run.", true)
}

func (service *Service) wake(ctx context.Context, scope, chat, note, text string, handOver bool) error {
	return service.wakeQuietly(ctx, scope, chat, note, text, handOver, true)
}

// wakeQuietly is wake, which looks for the turn at once only with nudge.
func (service *Service) wakeQuietly(ctx context.Context, scope, chat, note, text string, handOver, nudge bool) error {
	text = strings.TrimSpace(text)
	if scope == TopLevel || !scopePattern.MatchString(scope) || text == "" {
		return ErrNotFound
	}
	if err := service.checkScope(ctx, scope); err != nil {
		return err
	}
	if chat != "" {
		var err error
		if chat, err = service.chatFor(InChat(ctx, chat), scope); err != nil {
			return err
		}
	}
	where := route{scope, chat}
	if chat == "" && inProject(scope) {
		// A project with no chat of its own in a workspace is told in the
		// workspace's chat, which hears whose it is (W3).
		if at, err := service.eventsAt(ctx, scope); err == nil {
			where = at.recent()
		}
	}
	now := service.now()
	if where.scope != scope {
		note, text = service.aboutProject(ctx, scope, note), service.aboutProject(ctx, scope, text)
		if handOver {
			// Who owns the project is the project's own state.
			if err := service.updateShared(scope, func(shared *sharedState) bool {
				shared.BuildEverythingSince, shared.IdleLook = &now, ""
				return true
			}); err != nil {
				return err
			}
			handOver = false
		}
	}
	stored, done, err := service.open(where.scope, where.chat)
	if err != nil {
		return err
	}
	if handOver {
		stored.BuildEverythingSince = &now
		// What is open is told afresh to the new owner.
		stored.IdleLook = ""
	}
	stored.addEvent(note, now)
	stored.PendingEvents = append(stored.PendingEvents, text)
	stored.UpdatedAt = now
	err = service.write(stored)
	done()
	if err == nil && nudge {
		service.nudgeWatcher()
	}
	return err
}

// hearEvents takes the chat's waiting events into a turn's prompt. In
// Mayka's own chat it notes the projects they are about, by the words
// Commitarium itself opens each line with (aboutProject): on a turn nobody
// asked for, she deploys only those (admit).
func (service *Service) hearEvents(ctx context.Context, stored *record) string {
	prompt := eventsPrompt(stored.Scope, stored.Chat, stored.PendingEvents)
	if isOwnChat(stored.Scope, stored.Chat) {
		if projects, err := service.config.Projects.List(ctx); err == nil {
			for _, each := range projects {
				about := service.aboutProject(ctx, each.ID, "")
				if !slices.Contains(stored.eventsAbout, each.ID) && slices.ContainsFunc(stored.PendingEvents, func(event string) bool {
					return strings.HasPrefix(event, about)
				}) {
					stored.eventsAbout = append(stored.eventsAbout, each.ID)
				}
			}
		}
	}
	stored.PendingEvents = nil
	return prompt
}

func eventsPrompt(scope, chat string, events []string) string {
	where := "the project"
	switch {
	case IsGroup(scope):
		// Each line names its project (aboutProject).
		where = "the workspace's projects"
	case isOwnChat(scope, chat):
		where = "the user's projects"
	}
	return "Commitarium reports what happened in " + where + " since your last turn:\n- " + strings.Join(events, "\n- ")
}
