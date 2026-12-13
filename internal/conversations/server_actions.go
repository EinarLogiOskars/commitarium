package conversations

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
)

// Server cards run on the host (THIN_CLIENT_PLAN.md, T1). Approving one, or
// Mayka proposing one the user asked for outright, queues it for the host
// and marks it applying; the host claims it, applies it, and reports how it
// went, which is the card's result. No app needs to be open.

const (
	// serverWaitLimit is how long a card waits for a host that is not
	// running before it fails.
	serverWaitLimit = time.Hour
	// serverClaimLimit is how long a host may hold a card it claimed: more
	// than setting up authentik takes.
	serverClaimLimit = 30 * time.Minute
	// sweepServerActionsEvery is how often the coordinator looks at the
	// cards waiting for the host when the host does not ask.
	sweepServerActionsEvery = time.Minute
	// maxOutcomeBytes bounds what a server card's result keeps of the
	// host's answer.
	maxOutcomeBytes = 2000

	hostNotRunning = "The server's host was not running, so this was not done. Ask again."
	hostRestarted  = "The server restarted while applying this. Check whether it took effect before " +
		"asking again."
	hostStopped = "The server stopped answering while applying this. Check whether it took effect before " +
		"asking again."
)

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

// queueOnHost hands a card to the host and marks it applying. byHand says
// the user approved it themselves, so a deploy may move its app.
func (service *Service) queueOnHost(scope, chat string, action *Action, byHand bool) error {
	job := serveractions.Job{
		ID: action.ID, Scope: scope, Chat: chat, Type: string(action.Type),
		ProjectID: hostProject(scope, action.AssistantAction),
		How:       action.How, Domain: action.Domain, Name: action.Name, App: action.App, Groups: action.Groups,
		KeepAddress: !byHand && action.Type == featureartifact.AssistantDeployApp && action.Domain != "",
	}
	for _, alias := range action.Aliases {
		job.Aliases = append(job.Aliases, serveractions.Address{Domain: alias.Domain, Name: alias.Name})
	}
	now := service.now()
	if err := service.serverActions.Add(job, now); err != nil {
		if errors.Is(err, serveractions.ErrConflict) {
			return ErrNotPending
		}
		return ErrUnavailable
	}
	action.Status, action.UpdatedAt = ActionApplying, now
	return nil
}

// ApplyOnHost queues a server card the user approved for the host. It
// waits, applying, until the host reports how it went.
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
		if err := service.queueOnHost(stored.Scope, stored.Chat, action, true); err != nil {
			return Conversation{}, err
		}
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
	for _, job := range jobs {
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

// KeepServerActions ends the cards the host can no longer apply, and shows
// any result not shown yet, until ctx ends.
func (service *Service) KeepServerActions(ctx context.Context) {
	ticker := time.NewTicker(sweepServerActionsEvery)
	defer ticker.Stop()
	for {
		if err := service.sweepServerActions(ctx, ""); err != nil {
			log.Printf("look at the server's cards: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepServerActions ends what the host can no longer apply: cards that
// waited too long for it, held too long by it, or held by an earlier run of
// it (when hostRun names the run asking). Then each card whose job is done
// shows its result.
func (service *Service) sweepServerActions(ctx context.Context, hostRun string) error {
	jobs, err := service.serverActions.List()
	if err != nil {
		return ErrUnavailable
	}
	now := service.now()
	for _, job := range jobs {
		reason := ""
		switch {
		case job.Status == serveractions.Claimed && hostRun != "" && job.HostRun != hostRun:
			reason = hostRestarted
		case job.Status == serveractions.Claimed && now.Sub(job.UpdatedAt) > serverClaimLimit:
			reason = hostStopped
		case job.Status == serveractions.Pending && now.Sub(job.CreatedAt) > serverWaitLimit:
			reason = hostNotRunning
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

// recordServerAction shows a done job's result on its card, wakes Mayka as
// a settled card does, and drops the job.
func (service *Service) recordServerAction(ctx context.Context, job serveractions.Job) error {
	if job.Result == nil {
		return ErrInvalid
	}
	chat, err := service.chatOfAction(InChat(ctx, ""), job.Scope, job.ID)
	if errors.Is(err, ErrNotFound) {
		// Its chat is gone: nothing shows it.
		return service.serverActions.Remove(job.ID)
	}
	if err != nil {
		return err
	}
	stored, done, err := service.open(job.Scope, chat)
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
	if index < 0 || (stored.Actions[index].Status != ActionApplying && stored.Actions[index].Status != ActionProposed) {
		return service.serverActions.Remove(job.ID)
	}
	action := &stored.Actions[index]
	result := *job.Result
	action.UpdatedAt = service.now()
	switch {
	case result.NeedsApproval:
		// A deploy that would move or drop an address: the user decides.
		action.Status, action.LeftForUser = ActionProposed, true
		action.LeftReason = strings.TrimSpace(result.Outcome)
	case result.Failed:
		action.Status, action.Result = ActionFailed, serverCardResult(action.AssistantAction, result)
	default:
		action.Status, action.Result = ActionApplied, serverCardResult(action.AssistantAction, result)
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
	return service.serverActions.Remove(job.ID)
}

// serverCardResult is a server card's result: what was asked, then what the
// host answered, or why it was not applied.
func serverCardResult(action featureartifact.AssistantAction, result serveractions.Result) string {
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
		return asked + " The server refused: " + outcome
	case result.Failed && result.FromHost:
		return asked + " The server refused."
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
