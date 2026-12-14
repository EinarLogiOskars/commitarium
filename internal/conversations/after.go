package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// Work that follows other work (After) waits until that work has merged,
// or, with after_when deployed, until its merge is live on its project's
// deployment. In a workspace it may follow work in another of the
// workspace's projects, so a UI work order waits for the API it uses to be
// live (ONE_MAYKA_PLAN.md, Decision 3, W6). The wait is the queued action's,
// stored in its chat, so it holds across restarts; each watcher look checks
// it again and starts the work through the usual apply once it is met.
//
// A merge is deployed once the project's live deployment, as its host last
// reported it, is at a commit that holds the merge commit in its history.
//
// Moving the other project out of the workspace keeps the link: the chat is
// told once. Deleting the other project, or the work it follows there,
// leaves the waiting action for the user, with why.

// MergeReader reads a work order's merge into its project's default branch.
type MergeReader interface {
	GetByFeatureID(ctx context.Context, featureID string) (workspace.Workspace, error)
}

// Wait is what a queued action waits for.
type Wait struct {
	// Title is the work it follows.
	Title string `json:"title"`
	// ProjectID and Project name the other project that work is in; empty
	// for the action's own.
	ProjectID string `json:"project_id,omitempty"`
	Project   string `json:"project,omitempty"`
	// Deployed waits until that work is deployed, not only merged.
	Deployed bool `json:"deployed,omitempty"`
	// Apart marks that the chat was told the other project left the
	// workspace; the wait stays.
	Apart bool `json:"apart,omitempty"`
}

// Once says when the action goes, to follow "once" in a sentence: “Login
// API” in API is deployed.
func (wait Wait) Once() string {
	text := "“" + wait.Title + "”"
	if wait.Project != "" {
		text += " in " + wait.Project
	}
	if wait.Deployed {
		return text + " is deployed"
	}
	return text + " has merged"
}

// waiting is what waitsFor found an action waits for.
type waiting struct {
	Wait
	// workOrderID is the work order it follows in its own project, once
	// that has one: early planning watches its state.
	workOrderID string
	// gone says why the work it follows in another project can no longer be
	// found; the action is then left for the user.
	gone string
	// apart says the other project is not in the action's project's
	// workspace any more.
	apart bool
}

// waitsFor reports whether an action must wait for the work it follows
// (After): a work order, named by its ID or title, that has not merged or
// closed yet (or, for after_when deployed, whose merge is not deployed yet),
// or another of the assistant's actions not yet applied. others are the
// actions of the action's project (projectID), and titles and states its
// work orders. Work in its own project it cannot find does not hold it back;
// in another project it is gone, and the action is left for the user.
func (service *Service) waitsFor(
	ctx context.Context, projectID string, action Action, others []Action,
	titles map[string]string, states map[string]feature.State,
) (waiting, bool) {
	if found, waits := service.waitsForAfter(ctx, projectID, action, others, titles, states); waits {
		return found, true
	}
	return waitsForBuildsOn(action, others, titles, states)
}

// waitsForBuildsOn reports whether an action waits for work in its own
// project it builds on (TECH_TREE_PLAN.md, T1): one that is proposed, or a
// work order not merged or closed yet. Work it cannot find does not hold it
// back, as with After.
func waitsForBuildsOn(action Action, others []Action, titles map[string]string,
	states map[string]feature.State) (waiting, bool) {
	if action.Type != featureartifact.AssistantCreateWorkOrder && action.Type != featureartifact.AssistantStartWorkOrder {
		return waiting{}, false
	}
	// It plans early only while everything it waits on is being built: one
	// proposed or not started yet is what it waits on first.
	var building *waiting
	for _, entry := range action.BuildsOn {
		title, workOrderID, proposed, ok := follows(entry, action.ID, others, titles)
		if !ok || (workOrderID != "" && workOrderID == action.WorkOrderID) {
			// Nothing by that name, or the work order itself.
			continue
		}
		if title == "" {
			title = entry
		}
		found := waiting{Wait: Wait{Title: title}}
		if proposed {
			return found, true
		}
		state, known := states[workOrderID]
		if !known || state.IsTerminal() {
			continue
		}
		if !implementing(state) {
			return found, true
		}
		if building == nil {
			found.workOrderID = workOrderID
			building = &found
		}
	}
	if building != nil {
		return *building, true
	}
	return waiting{}, false
}

// waitsForAfter is waitsFor for After alone.
func (service *Service) waitsForAfter(
	ctx context.Context, projectID string, action Action, others []Action,
	titles map[string]string, states map[string]feature.State,
) (waiting, bool) {
	after := strings.TrimSpace(action.After)
	if after == "" || (action.Type != featureartifact.AssistantCreateWorkOrder &&
		action.Type != featureartifact.AssistantStartWorkOrder) {
		return waiting{}, false
	}
	found := waiting{Wait: Wait{Title: after, Deployed: action.AfterWhen == featureartifact.AfterDeployed}}
	where, self := projectID, action.ID
	if other := action.AfterProject; other != "" && other != projectID {
		stored, err := service.config.Projects.GetByID(ctx, other)
		if errors.Is(err, project.ErrNotFound) {
			found.gone = fmt.Sprintf("the project it waits for (%s) was deleted", other)
			return found, true
		} else if err != nil || service.config.Features == nil {
			// Not known now: it waits, and the next look tries again.
			return found, true
		}
		found.ProjectID, found.Project = other, stored.Name
		if own, err := service.config.Projects.GetByID(ctx, projectID); err == nil &&
			(stored.GroupID == "" || stored.GroupID != own.GroupID) {
			found.apart = true
		}
		items, err := service.config.Features.List(ctx, other)
		if err != nil {
			return found, true
		}
		titles, states = map[string]string{}, map[string]feature.State{}
		for _, item := range items {
			titles[item.ID], states[item.ID] = item.Title, item.State
		}
		others = nil
		if every, err := service.readProject(ctx, other); err == nil {
			others = every.everyAction()
		}
		// Action IDs are a chat's own; another project's never name this one.
		where, self = other, ""
	}
	cross := found.ProjectID != ""
	title, workOrderID, proposed, ok := follows(after, self, others, titles)
	if title != "" {
		found.Title = title
	}
	if !ok {
		if !cross {
			return waiting{}, false
		}
		found.gone = fmt.Sprintf("%s has no work “%s” any more", found.Project, after)
		return found, true
	}
	if proposed {
		return found, true
	}
	state, known := states[workOrderID]
	if !known {
		if !cross {
			return waiting{}, false
		}
		found.gone = fmt.Sprintf("“%s” in %s was deleted", found.Title, found.Project)
		return found, true
	}
	if !cross {
		found.workOrderID = workOrderID
	}
	switch {
	case !state.IsTerminal():
		return found, true
	case found.Deployed && state == feature.StateCompleted && !service.deployedWith(ctx, where, workOrderID):
		return found, true
	}
	return waiting{}, false
}

// waitFor keeps what a queued action waits for, and tells the chat once
// when the project it waits on has left the workspace: the wait stays. It
// reports whether the action changed.
func (action *Action) waitFor(stored *record, found waiting, now time.Time) bool {
	told := action.Waits != nil && action.Waits.Apart
	waits := found.Wait
	waits.Apart = found.apart
	if found.apart && !told {
		stored.addEvent(fmt.Sprintf("%s is no longer in this project's workspace; %s still waits for %s.",
			found.Project, actionName(action.AssistantAction), waits.Once()), now)
	}
	if same(action.Waits, &waits) {
		return false
	}
	action.Waits = &waits
	return true
}

// follows finds the work after names among a project's actions and work
// orders: a work order by its ID, an action by its title (its work order
// once applied, or the action itself while proposed), or a work order by
// its title. self is the action's own ID, which it never follows.
func follows(after, self string, others []Action, titles map[string]string) (string, string, bool, bool) {
	if _, known := titles[after]; known {
		return titles[after], after, false, true
	}
	for _, other := range others {
		if (self != "" && other.ID == self) || !strings.EqualFold(strings.TrimSpace(other.Title), after) {
			continue
		}
		switch {
		case other.Status == ActionApplied && other.WorkOrderID != "":
			return other.Title, other.WorkOrderID, false, true
		case other.Status == ActionProposed:
			return other.Title, "", true, true
		}
	}
	for id, title := range titles {
		if strings.EqualFold(title, after) {
			return title, id, false, true
		}
	}
	return "", "", false, false
}

// CommitAncestry tells whether one commit holds another in its history.
type CommitAncestry interface {
	CommitContains(ctx context.Context, owner, repository, commitID, ancestorID string) (bool, error)
}

// deployedWith reports whether a project's deployment is live with a work
// order's merge: the host reports each deployment that comes up or goes
// down with its commit (RecordDeployment), and that commit holds the merge
// commit in its history. When that cannot be told now, it is not deployed
// yet, and the next look asks again.
func (service *Service) deployedWith(ctx context.Context, projectID, workOrderID string) bool {
	deployed, ok := service.deploymentOf(projectID)
	if !ok || !deployed.Live || service.config.Merges == nil {
		return false
	}
	merged, err := service.config.Merges.GetByFeatureID(ctx, workOrderID)
	if err != nil || merged.MergeCommitID == "" {
		return false
	}
	if deployed.CommitID == merged.MergeCommitID {
		return true
	}
	// Whether a commit holds another never changes.
	key := merged.MergeCommitID + "..." + deployed.CommitID
	if known, ok := service.ancestry.Load(key); ok {
		return known.(bool)
	}
	if service.config.Commits == nil {
		return false
	}
	stored, err := service.config.Projects.GetByID(ctx, projectID)
	if err != nil || stored.ForgejoRepository == nil {
		return false
	}
	repository := stored.ForgejoRepository
	contains, err := service.config.Commits.CommitContains(ctx, repository.Owner, repository.Name,
		deployed.CommitID, merged.MergeCommitID)
	if err != nil {
		log.Printf("does %s's deployment hold %s: %v", projectID, workOrderID, err)
		return false
	}
	service.ancestry.Store(key, contains)
	return contains
}

// checkAfter checks the work an action follows in another project
// (after_project): only one of the same workspace's projects. It answers
// why the chat cannot carry it; "" when it can.
func (service *Service) checkAfter(ctx context.Context, scope string, action *featureartifact.AssistantAction) string {
	if action.AfterWhen == featureartifact.AfterMerged {
		action.AfterWhen = ""
	}
	if action.AfterProject == "" {
		return ""
	}
	where := projectOf(scope, *action)
	if action.AfterProject == where {
		action.AfterProject = ""
		return ""
	}
	if !inProject(where) {
		return "after_project is for work in a project; leave it empty"
	}
	group := scope
	if !IsGroup(scope) {
		stored, err := service.config.Projects.GetByID(ctx, where)
		if err != nil {
			return "Commitarium could not look this project up to check after_project; try again"
		}
		group = stored.GroupID
	}
	if group == "" {
		return "after_project names work in another project, which only a project in a workspace can wait for; leave it empty"
	}
	if err := Member(ctx, service.config.Projects, group, action.AfterProject); err != nil {
		if errors.Is(err, ErrNotMember) {
			return "after_project: " + err.Error() + "; work waits only for work in its own workspace"
		}
		return "Commitarium could not tell whether after_project is in this workspace; try again"
	}
	return ""
}

// Deployment is a project's deployment as its host last reported it.
type Deployment struct {
	CommitID string    `json:"commit_id"`
	Live     bool      `json:"live"`
	At       time.Time `json:"at"`
}

func (service *Service) deploymentsPath() string {
	return filepath.Join(service.config.Root, "deployments.json")
}

// RecordDeployment keeps what the host reported of a project's deployment:
// up at a commit (live), or failed or stopped. Work waiting for it looks
// again at once.
func (service *Service) RecordDeployment(projectID, commitID string, live bool) error {
	if !inProject(projectID) {
		return ErrNotFound
	}
	service.deploymentsMu.Lock()
	defer service.deploymentsMu.Unlock()
	all, err := service.readDeployments()
	if err != nil {
		return err
	}
	all[projectID] = Deployment{CommitID: commitID, Live: live, At: service.now()}
	if err := os.MkdirAll(service.config.Root, 0o700); err != nil {
		return ErrUnavailable
	}
	if err := writeJSON(service.deploymentsPath(), all); err != nil {
		return err
	}
	service.nudgeWatcher()
	return nil
}

// deploymentOf is a project's deployment as last reported, if ever.
func (service *Service) deploymentOf(projectID string) (Deployment, bool) {
	service.deploymentsMu.Lock()
	defer service.deploymentsMu.Unlock()
	all, err := service.readDeployments()
	if err != nil {
		return Deployment{}, false
	}
	deployed, ok := all[projectID]
	return deployed, ok
}

// readDeployments reads every project's reported deployment; the caller
// holds deploymentsMu.
func (service *Service) readDeployments() (map[string]Deployment, error) {
	all := map[string]Deployment{}
	contents, err := os.ReadFile(service.deploymentsPath())
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil || json.Unmarshal(contents, &all) != nil {
		return nil, ErrUnavailable
	}
	if all == nil {
		all = map[string]Deployment{}
	}
	return all, nil
}
