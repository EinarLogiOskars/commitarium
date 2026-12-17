package conversations

import (
	"context"
	"errors"
	"log"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
	"github.com/EinarLogiOskars/commitarium/internal/testaccounts"
)

// Server cards run on the host (THIN_CLIENT_PLAN.md, T1). Approving one, or
// Mayka proposing one the user asked for outright, marks it applying; once
// that is written, it is queued for the host (write). The host claims it,
// applies it, and reports how it went, which is the card's result. No app
// needs to be open.

const (
	// serverWaitLimit is how long a card waits for a host that is not
	// running before it fails.
	serverWaitLimit = time.Hour
	// heartbeatLimit is how long a host may go without saying it still
	// applies a card it claimed.
	heartbeatLimit = 5 * time.Minute
	// lostGrace is how long a card may be applying with no job before it
	// fails: a job is queued right after the card is written.
	lostGrace = 2 * time.Minute
	// sweepServerActionsEvery is how often the coordinator looks at the
	// cards waiting for the host when the host does not ask.
	sweepServerActionsEvery = time.Minute
	// maxOutcomeBytes bounds what a server card's result keeps of the
	// host's answer.
	maxOutcomeBytes = 2000
	// maxCardlessAttempts bounds the tries of a job with no card, such as
	// forgetting a deleted project, which is safe to run again.
	maxCardlessAttempts = 5
)

// hostTexts are why the coordinator ended a card, in words for where the
// host runs.
type hostTexts struct {
	notRunning, restarted, stopped, refused string
}

var (
	serverTexts = hostTexts{
		notRunning: "The server's host was not running, so this was not done. Ask again.",
		restarted:  "The server restarted while applying this. Check whether it took effect before asking again.",
		stopped:    "The server stopped answering while applying this. Check whether it took effect before asking again.",
		refused:    "The server refused",
	}
	computerTexts = hostTexts{
		notRunning: "The Commitarium app was closed, so this was not done. Ask again.",
		restarted:  "The Commitarium app was closed while applying this. Check whether it took effect before asking again.",
		stopped:    "The Commitarium app was closed while applying this. Check whether it took effect before asking again.",
		refused:    "It could not be done",
	}
)

// lostText is why a card that was never queued failed.
const lostText = "It was not applied: Commitarium lost track of it. Ask again."

// texts are the words for where the host runs, as it last reported.
func (service *Service) texts() hostTexts {
	if facts := service.serverFacts.Load(); facts != nil && facts.Place == PlaceComputer {
		return computerTexts
	}
	return serverTexts
}

// hostProject is the project a server card acts on: the one it names, as a
// workspace's chat's cards do, else the project whose chat it is in; none
// outside any.
func hostProject(scope string, action featureartifact.AssistantAction) string {
	if action.ProjectID != "" {
		return action.ProjectID
	}
	if inProject(scope) {
		return scope
	}
	return ""
}

// appliesAtOnce says whether a card the user asked for outright is applied
// without asking again: never one that removes, stops or hides something,
// or turns Homelab. A deploy that would move or drop an address comes back
// from the host for approval (KeepAddress).
func appliesAtOnce(action featureartifact.AssistantAction) bool {
	if !action.Asked || !featureartifact.AppliedOnHost(action.Type) {
		return false
	}
	switch action.Type {
	case featureartifact.AssistantSetHomelab:
		return false
	case featureartifact.AssistantSetAppsPage:
		return action.How != "off"
	case featureartifact.AssistantListOnAppsPage:
		return action.How != "hide"
	}
	return true
}

// markApplying hands a card to the host once it is written. byHand says the
// user approved it themselves, so a deploy may move its app.
func (service *Service) markApplying(action *Action, byHand bool) {
	action.Status, action.UpdatedAt = ActionApplying, service.now()
	action.KeepAddress = !byHand && action.Type == featureartifact.AssistantDeployApp && action.Domain != ""
}

// queueApplying queues the written chat's applying cards that have no job
// yet. A card whose job finished is never queued again (serveractions).
func (service *Service) queueApplying(scope, chat string, actions []Action) {
	for _, action := range actions {
		if action.Status != ActionApplying {
			continue
		}
		job := serveractions.Job{
			ID: action.ID, Scope: scope, Chat: chat, Type: string(action.Type),
			ProjectID: hostProject(scope, action.AssistantAction),
			How:       action.How, Domain: action.Domain, Name: action.Name, App: action.App, Groups: action.Groups,
			KeepAddress: action.KeepAddress,
		}
		for _, alias := range action.Aliases {
			job.Aliases = append(job.Aliases, serveractions.Address{Domain: alias.Domain, Name: alias.Name})
		}
		if job.Type == string(featureartifact.AssistantDeployApp) && job.Domain == "" && job.Name == "" {
			job.Name = service.addressName(job.ProjectID)
		}
		err := service.serverActions.Add(job, service.now())
		if err != nil && !errors.Is(err, serveractions.ErrConflict) {
			log.Printf("queue server card %s: %v", action.ID, err)
		}
	}
}

// addressName is the name a new app's address gets when its deploy card
// names none: the project's name, such as dinner-dice for "Dinner Dice".
// The host uses it only for an app that has no address yet.
func (service *Service) addressName(projectID string) string {
	if projectID == "" || service.config.Projects == nil {
		return ""
	}
	stored, err := service.config.Projects.GetByID(context.Background(), projectID)
	if err != nil {
		return ""
	}
	return addressNameOf(stored.Name)
}

var notAddress = regexp.MustCompile(`[^a-z0-9]+`)

func addressNameOf(name string) string {
	slugged := strings.Trim(notAddress.ReplaceAllString(testaccounts.Plain(name), "-"), "-")
	if len(slugged) > 40 {
		slugged = strings.TrimRight(slugged[:40], "-")
	}
	return slugged
}

// ForgetProject is the host's job for a deleted project: its previews, its
// deployment, and their data go (THIN_CLIENT_PLAN.md, T2). It has no card.
const ForgetProject = "forget_project"

// ForgetProjectOnHost queues the host's part of deleting a project. A
// repeat of the same delete queues nothing more.
func (service *Service) ForgetProjectOnHost(_ context.Context, projectID string) error {
	err := service.serverActions.Add(serveractions.Job{
		ID: "forget:" + projectID, Type: ForgetProject, ProjectID: projectID,
	}, service.now())
	if err != nil && !errors.Is(err, serveractions.ErrConflict) {
		return ErrUnavailable
	}
	return nil
}

// ApplyOnHost hands a server card the user approved to the host. It waits,
// applying, until the host reports how it went.
func (service *Service) ApplyOnHost(ctx context.Context, scope, actionID string) (Conversation, error) {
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
		if action.Status != ActionProposed || !featureartifact.AppliedOnHost(action.Type) {
			return Conversation{}, ErrNotPending
		}
		service.markApplying(action, true)
		stored.UpdatedAt = action.UpdatedAt
		return stored.Conversation, service.write(stored)
	}
	return Conversation{}, ErrNotFound
}

// PendingServerActions answers the cards waiting for the host, first ending
// those it can no longer apply. A host run asking for the first time ends
// the cards an earlier run claimed: they are never applied twice. With none
// waiting, it waits up to wait for one.
func (service *Service) PendingServerActions(ctx context.Context, hostRun string, wait time.Duration) ([]serveractions.Job, error) {
	added := service.serverActions.Added()
	if err := service.sweepServerActions(ctx, hostRun); err != nil {
		return nil, err
	}
	pending, err := service.pendingServerActions()
	if err != nil || len(pending) > 0 || wait <= 0 {
		return pending, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-added:
	case <-timer.C:
	case <-ctx.Done():
		return []serveractions.Job{}, nil
	}
	return service.pendingServerActions()
}

func (service *Service) pendingServerActions() ([]serveractions.Job, error) {
	jobs, err := service.serverActions.List()
	if err != nil {
		return nil, ErrUnavailable
	}
	pending := []serveractions.Job{}
	now := service.now()
	for _, job := range jobs {
		if job.NotBefore != nil && now.Before(*job.NotBefore) {
			continue
		}
		if job.Status == serveractions.Pending {
			pending = append(pending, job)
		}
	}
	return pending, nil
}

// ClaimServerAction hands a waiting card to a host run, once.
func (service *Service) ClaimServerAction(_ context.Context, id, hostRun string) (serveractions.Job, error) {
	job, err := service.serverActions.Claim(id, hostRun, service.now())
	return job, serverActionError(err)
}

// BeatServerAction records that the host run still applies a card it
// claimed.
func (service *Service) BeatServerAction(_ context.Context, id, hostRun string) error {
	return serverActionError(service.serverActions.Beat(id, hostRun, service.now()))
}

// FinishServerAction records how the host applied a card it claimed.
func (service *Service) FinishServerAction(ctx context.Context, id, hostRun string, result serveractions.Result) error {
	if strings.TrimSpace(hostRun) == "" {
		return ErrInvalid
	}
	job, err := service.serverActions.Finish(id, hostRun, result, service.now())
	if err != nil {
		return serverActionError(err)
	}
	return service.recordServerAction(ctx, job)
}

func serverActionError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, serveractions.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, serveractions.ErrConflict):
		return ErrNotPending
	}
	return ErrUnavailable
}

// KeepServerActions ends the cards the host can no longer apply, shows any
// result not shown yet, and fails a card that was never queued, until ctx
// ends.
func (service *Service) KeepServerActions(ctx context.Context) {
	ticker := time.NewTicker(sweepServerActionsEvery)
	defer ticker.Stop()
	for {
		if err := service.sweepServerActions(ctx, ""); err != nil {
			log.Printf("look at the server's cards: %v", err)
		}
		service.failLostServerActions()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepServerActions ends what the host can no longer apply: cards that
// waited too long for it, that it stopped saying it applies, or held by an
// earlier run of it (when hostRun names the run asking). Then each card
// whose job is done shows its result.
func (service *Service) sweepServerActions(ctx context.Context, hostRun string) error {
	jobs, err := service.serverActions.List()
	if err != nil {
		return ErrUnavailable
	}
	now := service.now()
	texts := service.texts()
	for _, job := range jobs {
		reason := ""
		switch {
		case job.Status == serveractions.Claimed && hostRun != "" && job.HostRun != hostRun:
			reason = texts.restarted
		case job.Status == serveractions.Claimed && now.Sub(lastBeat(job, service.started)) > heartbeatLimit:
			reason = texts.stopped
		case job.Status == serveractions.Pending && job.Scope != "" && now.Sub(job.CreatedAt) > serverWaitLimit:
			// A job with no card waits for the host however long it takes.
			reason = texts.notRunning
		}
		if reason != "" {
			finished, err := service.serverActions.Finish(job.ID, "", serveractions.Result{Outcome: reason, Failed: true}, now)
			if err != nil {
				continue // the host finished it meanwhile
			}
			job = finished
		}
		if job.Status == serveractions.Done {
			if err := service.recordServerAction(ctx, job); err != nil {
				log.Printf("show the result of server card %s: %v", job.ID, err)
			}
		}
	}
	return nil
}

// lastBeat is when the host last said it applies a claimed job, counted
// from when the coordinator started at the earliest: while it was down, the
// host's heartbeats had nowhere to go.
func lastBeat(job serveractions.Job, started time.Time) time.Time {
	if job.UpdatedAt.Before(started) {
		return started
	}
	return job.UpdatedAt
}

// recordServerAction shows a done job's result on its card, wakes Mayka as
// a settled card does, and drops the job. It waits for the card's chat, so
// a card being written is seen once it is.
func (service *Service) recordServerAction(_ context.Context, job serveractions.Job) error {
	if job.Result == nil {
		return ErrInvalid
	}
	now := service.now()
	if job.Scope == "" {
		// A job with no card, such as forgetting a deleted project: nothing
		// shows how it went but the log. It is safe to run again, so one that
		// failed is queued again, a while later, a few times.
		if job.Result.Failed {
			log.Printf("server action %s (try %d): %s", job.ID, job.Attempts+1, job.Result.Outcome)
		}
		if !job.Result.Failed || job.Attempts+1 >= maxCardlessAttempts {
			if job.Result.Failed {
				service.deployLatestFailed(job)
			}
			return service.serverActions.Remove(job.ID, true, now)
		}
		due := now.Add(time.Duration(job.Attempts+1) * time.Minute)
		if _, err := service.serverActions.Requeue(job.ID, due, now); err != nil &&
			!errors.Is(err, serveractions.ErrConflict) && !errors.Is(err, serveractions.ErrNotFound) {
			return err
		}
		return nil
	}
	stored, done, err := service.open(job.Scope, job.Chat)
	if err != nil {
		return err
	}
	defer done()
	index := -1
	for at := range stored.Actions {
		if stored.Actions[at].ID == job.ID {
			index = at
		}
	}
	if index < 0 {
		if _, err := os.Stat(service.chatPath(job.Scope, job.Chat)); errors.Is(err, os.ErrNotExist) {
			// Its chat is gone: nothing shows it.
			return service.serverActions.Remove(job.ID, true, now)
		}
		// Not there yet: kept, and looked at again.
		return nil
	}
	action := &stored.Actions[index]
	if action.Status != ActionApplying && action.Status != ActionProposed {
		return service.serverActions.Remove(job.ID, true, now)
	}
	result := *job.Result
	action.UpdatedAt = now
	switch {
	case result.NeedsApproval:
		// A deploy that would move or drop an address: the user decides.
		action.Status, action.LeftForUser = ActionProposed, true
		action.LeftReason = strings.TrimSpace(result.Outcome)
	case result.Failed:
		action.Status, action.Result = ActionFailed, serverCardResult(action.AssistantAction, result, service.texts())
	default:
		action.Status, action.Result = ActionApplied, serverCardResult(action.AssistantAction, result, service.texts())
		action.LeftForUser, action.LeftReason = false, ""
	}
	woken := false
	if event := settledCardsEvent(stored.Actions, *action); event != "" {
		stored.PendingEvents = append(stored.PendingEvents, event)
		woken = true
	}
	stored.UpdatedAt = action.UpdatedAt
	if err := service.write(stored); err != nil {
		return err
	}
	if woken {
		service.nudgeWatcher()
	}
	return service.serverActions.Remove(job.ID, !result.NeedsApproval, now)
}

// failLostServerActions fails a card applying with no job past lostGrace:
// it was marked, but never queued, so it never ran.
func (service *Service) failLostServerActions() {
	now := service.now()
	for _, scope := range service.everyScope() {
		chats, err := service.chatsOf(scope)
		if err != nil {
			continue
		}
		for _, chat := range chats {
			for _, action := range chat.Actions {
				if action.Status != ActionApplying || now.Sub(action.UpdatedAt) <= lostGrace {
					continue
				}
				if known, err := service.serverActions.Known(action.ID); err != nil || known {
					continue
				}
				service.failLost(scope, chat.ID, action.ID)
			}
		}
	}
}

func (service *Service) failLost(scope, chat, actionID string) {
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return
	}
	defer done()
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != actionID || action.Status != ActionApplying {
			continue
		}
		if known, err := service.serverActions.Known(action.ID); err != nil || known {
			return
		}
		action.Status, action.UpdatedAt = ActionFailed, service.now()
		action.Result = serverCardResult(action.AssistantAction, serveractions.Result{Outcome: lostText, Failed: true}, service.texts())
		if event := settledCardsEvent(stored.Actions, *action); event != "" {
			stored.PendingEvents = append(stored.PendingEvents, event)
		}
		stored.UpdatedAt = action.UpdatedAt
		if err := service.write(stored); err != nil {
			log.Printf("fail server card %s: %v", actionID, err)
			return
		}
		service.nudgeWatcher()
		return
	}
}

// serverCardResult is a server card's result: what was asked, then what the
// host answered, or why it was not applied.
func serverCardResult(action featureartifact.AssistantAction, result serveractions.Result, texts hostTexts) string {
	asked := ""
	switch action.Type {
	case featureartifact.AssistantAddDomain:
		asked = "Adding " + action.Domain + "."
	case featureartifact.AssistantInstallAuthentik:
		asked = "Setting up authentik."
		if action.Domain != "" {
			asked = "Setting up authentik for " + action.Domain + "."
		}
	case featureartifact.AssistantSetAppAccess:
		asked = "Changing who may open the app."
	case featureartifact.AssistantSetHomelab:
		asked = "Turning Homelab " + action.How + "."
	case featureartifact.AssistantDeployApp:
		asked = "Deploying the latest version for visitors."
	case featureartifact.AssistantSetAppsPage:
		asked = appsPageResult(action.How)
	case featureartifact.AssistantListOnAppsPage:
		asked = "Listing this app on the apps page."
		if action.How == "hide" {
			asked = "Hiding this app on the apps page."
		}
	}
	outcome := strings.Join(strings.Fields(result.Outcome), " ")
	if len(outcome) > maxOutcomeBytes {
		cut := maxOutcomeBytes
		for cut > 0 && !utf8.RuneStart(outcome[cut]) {
			cut--
		}
		outcome = outcome[:cut] + "…"
	}
	switch {
	case result.Failed && result.FromHost && outcome != "":
		return asked + " " + texts.refused + ": " + outcome
	case result.Failed && result.FromHost:
		return asked + " " + texts.refused + "."
	case outcome != "":
		return asked + " " + outcome
	}
	return asked
}

func appsPageResult(how string) string {
	switch how {
	case "off":
		return "Turning the apps page off."
	case "public":
		return "Turning the apps page on, open to anyone."
	case "company":
		return "Turning the apps page on, behind company sign-in."
	default:
		return "Turning the apps page on, behind its password."
	}
}
