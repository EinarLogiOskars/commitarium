package conversations

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
)

// Deploying new work on a server. With the setting on (Settings.ManualDeploys
// off, the default), Mayka deploys each app once its work merged, a new app
// too, and times it: while more of the same feature is still to merge she
// holds, so a half-done feature never goes live. Should she not, Commitarium
// does: once a deployed app's project has no work under way and its latest
// merge is a while old, it hands the host a deploy with no card, to the
// address the app already has. On the user's computer the real app follows
// the default branch already (deployments.rs), so there is nothing to do.

// deployQuiet is how long after the latest merge, with no work under way,
// Commitarium deploys what Mayka left undeployed.
const deployQuiet = 10 * time.Minute

// deployLatestPrefix starts the ID of the host's job that deploys a project's latest merged
// version to the address its app has; it has no card.
const deployLatestPrefix = "deploy-latest:"

// deploysNewWork says whether new work is deployed on its own here: on a
// server, unless the user turned it off.
func (service *Service) deploysNewWork(ctx context.Context) bool {
	facts := service.serverFacts.Load()
	if facts == nil || facts.Place != PlaceServer {
		return false
	}
	settings, err := service.storedSettings(ctx)
	return err == nil && !settings.ManualDeploys
}

// deployInstructions tell Mayka, in a chat that acts on projects (a
// project's, a workspace's, or her own), that she deploys new work herself
// here. In a loose chat, where she only creates apps, she is told that
// their chats deploy them, so she never tells the user a new app waits for
// them.
func (service *Service) deployInstructions(ctx context.Context, scope, chat string) string {
	if !service.deploysNewWork(ctx) {
		return ""
	}
	if !inProject(scope) && !Across(scope, chat) {
		return "\n\nDeploying new work: the user turned on deploying new work automatically on this server. An app " +
			"you create is deployed from its own chat once its work merges, with no need for the user to ask: " +
			"say so, never that its deploy waits for them."
	}
	return "\n\nDeploying new work: the user turned on deploying new work automatically on this server, so it " +
		"stands as if they asked for it after every change. Once work merges, take deploy_app with asked true for " +
		"its app, a new app too (it gets its address by the rules for deploy_app), unless more work of the same " +
		"feature is still under way, queued, or about to be started by you: then hold, and deploy once the last of " +
		"it merges, so the live app never shows a feature half done. Say in a line that it is being deployed, or " +
		"why you hold. If you hold and nothing more is under way, Commitarium deploys an app that was deployed " +
		"before by itself a few minutes later. Never tell the user a deploy waits for them to ask."
}

// noteMerged keeps a project's latest merge, for deploying it later; the
// caller holds the service lock, inside updateShared.
func noteMerged(shared *sharedState, events []Event, current map[string]work, now time.Time) bool {
	noted := false
	for _, event := range events {
		if current[event.WorkOrderID].State == feature.StateCompleted {
			shared.Merged, shared.MergedAt = event.WorkOrderID, &now
			noted = true
		}
	}
	return noted
}

// underWay says whether any of a project's work is being planned, built,
// reviewed or merged.
func underWay(current map[string]work) bool {
	for _, item := range current {
		switch item.State {
		case feature.StatePlanning, feature.StateImplementing, feature.StateReviewing, feature.StateReadyToMerge:
			return true
		case feature.StateReady:
			if item.RunID != "" && item.RunStatus != execution.RunStatusStopped &&
				item.RunStatus != execution.RunStatusFailed {
				return true
			}
		}
	}
	return false
}

// deployIfSettled deploys a project's latest merge once nothing else is
// under way and it has waited deployQuiet, if Mayka did not: only an app
// that is deployed and live, to the address it has.
func (service *Service) deployIfSettled(ctx context.Context, scope string, current map[string]work) {
	shared, err := service.sharedOf(scope)
	if err != nil || shared.Merged == "" || shared.MergedAt == nil {
		return
	}
	forget := func() {
		err := service.updateShared(scope, func(shared *sharedState) bool {
			shared.Merged, shared.MergedAt = "", nil
			return true
		})
		if err != nil {
			log.Printf("forget %s's latest merge: %v", scope, err)
		}
	}
	deployed, ok := service.deploymentOf(scope)
	if !ok || service.deployedWith(ctx, scope, shared.Merged) {
		// Never deployed, or live with it already.
		forget()
		return
	}
	if !deployed.Live {
		// Down for now, as while its host restarts: the merge waits.
		return
	}
	if !service.deploysNewWork(ctx) || underWay(current) || service.now().Sub(*shared.MergedAt) < deployQuiet {
		return
	}
	if service.deploying(scope) {
		return
	}
	err = service.serverActions.Add(serveractions.Job{
		ID: deployLatestPrefix + scope + ":" + shared.Merged, Type: string(featureartifact.AssistantDeployApp),
		ProjectID: scope,
	}, service.now())
	if err != nil && !errors.Is(err, serveractions.ErrConflict) {
		log.Printf("deploy %s's latest work: %v", scope, err)
		return
	}
	forget()
}

// deploying says whether a deploy of the project waits for the host or is
// being applied.
func (service *Service) deploying(projectID string) bool {
	jobs, err := service.serverActions.List()
	if err != nil {
		return true
	}
	for _, job := range jobs {
		if job.ProjectID == projectID && job.Type == string(featureartifact.AssistantDeployApp) &&
			job.Status != serveractions.Done {
			return true
		}
	}
	return false
}

// deployLatestFailed tells the project's chat that deploying its latest
// work failed for good; the app keeps its earlier version.
func (service *Service) deployLatestFailed(job serveractions.Job) {
	if !strings.HasPrefix(job.ID, deployLatestPrefix) || job.ProjectID == "" {
		return
	}
	text := "Deploying the latest merged work failed, so the app keeps running its earlier version"
	if outcome := firstLine(job.Result.Outcome); outcome != "" {
		text += ": " + outcome
	} else {
		text += "."
	}
	ctx := context.Background()
	// It goes where the project's events go: its workspace's chat when it
	// has none open of its own.
	where := route{job.ProjectID, ""}
	if at, err := service.eventsAt(ctx, job.ProjectID); err == nil {
		where = at.recent()
	}
	if where.scope != job.ProjectID {
		text = service.aboutProject(ctx, job.ProjectID, text)
	}
	if err := service.tell(where.scope, where.chat, []Event{{Text: text, Wake: true}}, false); err != nil {
		log.Printf("tell %s its deploy failed: %v", job.ProjectID, err)
		return
	}
	if err := service.wakeChats(ctx, where.scope); err != nil {
		log.Printf("wake %s after its deploy failed: %v", job.ProjectID, err)
	}
}
