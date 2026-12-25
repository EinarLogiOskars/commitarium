package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
)

// attentionItem is the coordinator-owned projection used by the global review
// inbox. It deliberately carries navigation identifiers instead of URLs so the
// desktop app remains responsible for its own routing. Notify is the
// notification category every client uses for the item ("attention",
// "failure" or "auto_merge", which also carries work_done; empty is quiet),
// set with the kind, so the
// coordinator alone decides what interrupts the user.
type attentionItem struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Severity     string `json:"severity"`
	Actionable   bool   `json:"actionable"`
	Notify       string `json:"notify,omitempty"`
	ProjectID    string `json:"project_id"`
	ProjectName  string `json:"project_name"`
	FeatureID    string `json:"feature_id"`
	FeatureTitle string `json:"feature_title"`
	// ChatScope and ChatID name the chat the work came from, which a tapped
	// notification opens; an empty ChatID is the scope's most recent chat.
	ChatScope            string    `json:"chat_scope,omitempty"`
	ChatID               string    `json:"chat_id,omitempty"`
	RunID                string    `json:"run_id,omitempty"`
	EnvironmentRequestID string    `json:"environment_request_id,omitempty"`
	ValidationJobID      string    `json:"validation_job_id,omitempty"`
	Title                string    `json:"title"`
	Detail               string    `json:"detail"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// workOrderChats says which chat a project's work orders came from.
type workOrderChats interface {
	WorkOrderChats(ctx context.Context, project string) func(workOrderID string) (scope, chat string)
}

type attentionResponse struct {
	GeneratedAt time.Time          `json:"generated_at"`
	Items       []attentionItem    `json:"items"`
	Running     []runningWorkOrder `json:"running"`
}

type runningWorkOrder struct {
	ProjectID    string    `json:"project_id"`
	ProjectName  string    `json:"project_name"`
	FeatureID    string    `json:"feature_id"`
	FeatureTitle string    `json:"feature_title"`
	RunID        string    `json:"run_id"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (api *API) listAttentionHandler(w http.ResponseWriter, r *http.Request) {
	items, running, err := api.collectAttention(r.Context())
	if err != nil {
		log.Printf("attention API: %v", err)
		writeError(w, http.StatusInternalServerError, "attention_unavailable", "the attention inbox could not be assembled")
		return
	}
	writeJSON(w, http.StatusOK, attentionResponse{
		GeneratedAt: time.Now().UTC(),
		Items:       items,
		Running:     running,
	}, "attention inbox")
}

func (api *API) collectAttention(ctx context.Context) ([]attentionItem, []runningWorkOrder, error) {
	projects, err := api.projects.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	items := make([]attentionItem, 0)
	running := make([]runningWorkOrder, 0)
	for _, currentProject := range projects {
		features, err := api.features.List(ctx, currentProject.ID)
		if err != nil {
			return nil, nil, err
		}
		environmentsByRun, err := api.activeEnvironmentsByRun(ctx, currentProject.ID)
		if err != nil {
			return nil, nil, err
		}
		// Read once for the project, and only when something in it shows.
		var chatOf func(string) (string, string)
		for _, currentFeature := range features {
			featureItems, runningWork, err := api.attentionForFeature(ctx, currentProject, currentFeature, environmentsByRun)
			if err != nil {
				return nil, nil, err
			}
			// Only for what notifies: a tapped notification is what opens it.
			for index := range featureItems {
				chats, ok := api.conversations.(workOrderChats)
				if !ok || featureItems[index].Notify == notifyQuiet {
					continue
				}
				if chatOf == nil {
					chatOf = chats.WorkOrderChats(ctx, currentProject.ID)
				}
				featureItems[index].ChatScope, featureItems[index].ChatID = chatOf(currentFeature.ID)
			}
			items = append(items, featureItems...)
			if runningWork != nil {
				running = append(running, *runningWork)
			}
		}
		if done, ok := api.workDone(ctx, currentProject, features); ok {
			if chats, isChats := api.conversations.(workOrderChats); isChats {
				if chatOf == nil {
					chatOf = chats.WorkOrderChats(ctx, currentProject.ID)
				}
				done.ChatScope, done.ChatID = chatOf(done.FeatureID)
			}
			items = append(items, done)
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Actionable != items[j].Actionable {
			return items[i].Actionable
		}
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID < items[j].ID
	})
	sort.SliceStable(running, func(i, j int) bool {
		if !running[i].UpdatedAt.Equal(running[j].UpdatedAt) {
			return running[i].UpdatedAt.After(running[j].UpdatedAt)
		}
		return running[i].RunID < running[j].RunID
	})
	return capCompletedItems(items, 25), running, nil
}

func (api *API) activeEnvironmentsByRun(ctx context.Context, projectID string) (map[string]projectenvironment.Request, error) {
	active := make(map[string]projectenvironment.Request)
	if api.environments == nil {
		return active, nil
	}
	requests, err := api.environments.ListByProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, request := range requests {
		if !environmentNeedsAttention(request.Status) {
			continue
		}
		prior, exists := active[request.RunID]
		if !exists || request.UpdatedAt.After(prior.UpdatedAt) {
			active[request.RunID] = request
		}
	}
	return active, nil
}

func (api *API) attentionForFeature(
	ctx context.Context,
	currentProject project.Project,
	currentFeature feature.Feature,
	environmentsByRun map[string]projectenvironment.Request,
) ([]attentionItem, *runningWorkOrder, error) {
	if currentFeature.State == feature.StateCompleted && currentFeature.MergePolicy == project.MergePolicyAutoAfterGates {
		// Mayka's own work order merging is one step of what she builds: it
		// shows, quietly, and the project notifies once when all of it is
		// done (workDone). A work order the user made is done when it merges.
		notify := notifyAutoMerge
		if currentFeature.CreatedBy == feature.CreatedByAssistant {
			notify = notifyQuiet
		}
		return []attentionItem{{
			ID: "auto_merge_completed:" + currentFeature.ID, Kind: "auto_merge_completed", Notify: notify,
			Severity: "info", Actionable: false, ProjectID: currentProject.ID,
			ProjectName: currentProject.Name, FeatureID: currentFeature.ID, FeatureTitle: currentFeature.Title,
			Title: mergedTitle(currentFeature), Detail: "Automatic merge completed after all gates passed.",
			UpdatedAt: currentFeature.UpdatedAt,
		}}, nil, nil
	}
	if currentFeature.State.IsTerminal() {
		return nil, nil, nil
	}

	runs, err := api.execution.RunsForFeature(ctx, currentFeature.ID)
	if err != nil {
		return nil, nil, err
	}
	if len(runs) == 0 {
		return nil, nil, nil
	}
	currentRun := execution.NewestRun(runs)
	base := attentionItem{
		ProjectID: currentProject.ID, ProjectName: currentProject.Name,
		FeatureID: currentFeature.ID, FeatureTitle: currentFeature.Title,
		RunID: currentRun.ID, Actionable: true, UpdatedAt: currentRun.UpdatedAt,
	}
	if currentRun.Status == execution.RunStatusRunning {
		return nil, &runningWorkOrder{
			ProjectID: currentProject.ID, ProjectName: currentProject.Name,
			FeatureID: currentFeature.ID, FeatureTitle: currentFeature.Title,
			RunID: currentRun.ID, UpdatedAt: currentRun.UpdatedAt,
		}, nil
	}

	// A request still unanswered is the run's wait only while the run waits
	// for it: continued past it, the run needs whatever it waits for now.
	request, ok := environmentsByRun[currentRun.ID]
	if ok && request.Status == projectenvironment.StatusRequested && !execution.AwaitsEnvironment(currentRun.Reason) {
		ok = false
	}
	if ok {
		item := environmentAttention(base, request)
		if item.Kind != "environment_approval" {
			return []attentionItem{item}, nil, nil
		}
		// Asked for under autopilot, it is Mayka's to look at first.
		quieted, err := api.autopilotAttention(ctx, item, currentRun, currentProject.App)
		if err != nil {
			return nil, nil, err
		}
		return []attentionItem{quieted}, nil, nil
	}
	if currentRun.Status == execution.RunStatusFailed {
		base.ID = "run_failed:" + currentRun.ID
		base.Kind = "run_failed"
		base.Notify = notifyFailure
		base.Severity = "error"
		base.Title = "Run failed"
		base.Detail = detailOr(currentRun.Reason, "The run failed and needs inspection.")
		item, err := api.autopilotAttention(ctx, base, currentRun, currentProject.App)
		if err != nil {
			return nil, nil, err
		}
		return []attentionItem{item}, nil, nil
	}
	if currentRun.Status != execution.RunStatusWaitingForUser {
		return nil, nil, nil
	}
	// A session waiting for the user's next message is idle, not asking for
	// attention: the rail shows its new replies instead (ADR-019).
	if currentFeature.Kind == feature.KindSession && currentRun.WaitKind == execution.RunWaitKindClarification {
		return nil, nil, nil
	}

	if currentRun.WaitKind == execution.RunWaitKindMergeGate && api.validations != nil {
		jobs, err := api.validations.JobsForRun(ctx, currentRun.ID)
		if err != nil {
			return nil, nil, err
		}
		if item, ok := validationAttention(base, jobs); ok {
			return []attentionItem{item}, nil, nil
		}
	}
	// An interrupted turn retries on its own: worth knowing, nothing to decide.
	if retrying, err := retryingFor(ctx, api.execution, currentRun); err != nil {
		return nil, nil, err
	} else if retrying != nil {
		base.ID = "retrying:" + currentRun.ID + ":" + strconv.Itoa(retrying.Retry)
		base.Kind = "retrying"
		base.Notify = notifyQuiet
		base.Severity = "info"
		base.Actionable = false
		base.Title = "Interrupted, retrying automatically"
		base.Detail = detailOr(currentRun.Reason, "The interrupted turn is retried automatically.")
		return []attentionItem{base}, nil, nil
	}
	// A usage limit resumes on its own: worth knowing, nothing to decide.
	if waits, ok := api.execution.(runLimitWaits); ok && currentRun.WaitKind == execution.RunWaitKindBlocker {
		wait, err := waits.LimitWaitForRun(ctx, currentRun.ID)
		if err != nil {
			return nil, nil, err
		}
		if wait.AgentID != "" {
			base.ID = "usage_limit:" + currentRun.ID + ":" + currentRun.UpdatedAt.Format(time.RFC3339Nano)
			base.Kind = "usage_limit"
			base.Notify = notifyQuiet
			base.Severity = "info"
			base.Actionable = false
			base.Title = "Waiting for " + wait.AgentID + "'s usage limit"
			base.Detail = detailOr(currentRun.Reason, "The work continues when the limit resets.")
			return []attentionItem{base}, nil, nil
		}
	}
	item := runWaitAttention(base, currentRun)
	if item.Kind == "merge_approval" && currentRun.MergePolicy == project.MergePolicyAutoAfterGates {
		// It merges by itself once its checks pass. Only checks that take
		// far too long are the user's.
		blockedAt, err := api.runBlockedAt(ctx, currentRun)
		if err != nil {
			return nil, nil, err
		}
		if api.clock().Before(blockedAt.Add(autopilotStallAfter)) {
			item.Kind = "merge_queued"
			item.Notify = notifyQuiet
			item.Severity = "info"
			item.Actionable = false
			item.Title = "Checking before merging"
		}
		return []attentionItem{item}, nil, nil
	}
	quieted, err := api.autopilotAttention(ctx, item, currentRun, currentProject.App)
	if err != nil {
		return nil, nil, err
	}
	return []attentionItem{quieted}, nil, nil
}

// runBlockedAt is when the run entered its current state: its updated_at
// moves on while it waits.
func (api *API) runBlockedAt(ctx context.Context, run execution.Run) (time.Time, error) {
	if states, ok := api.execution.(runStateSince); ok {
		since, err := states.RunStateSince(ctx, run.ID)
		if err != nil {
			return time.Time{}, err
		}
		if !since.IsZero() {
			return since, nil
		}
	}
	return run.UpdatedAt, nil
}

// autopilotStallAfter is how long autopilot handles a blocker quietly
// without a step of its own. Past it, the user hears that autopilot has not
// finished, in plain words.
const autopilotStallAfter = 10 * time.Minute

// runStateSince is implemented by execution services that keep when a run
// entered its current state.
type runStateSince interface {
	RunStateSince(ctx context.Context, runID string) (time.Time, error)
}

// autopilotAttention quiets a wait that autopilot is still on (a blocked or
// failed run, one at its first round limit, an environment change asked
// for): the assistant is looking at it and continuing the work. The item is not
// actionable and has its own kind and ID, so the inbox asks the user, and the
// desktop notifies, only once autopilot gives up. Should autopilot still be
// on it autopilotStallAfter after the run blocked, the item becomes an
// autopilot_stalled one (a new ID, so it notifies once) that sends the user
// to the assistant rather than to the blocker's details. Each step autopilot
// takes on it (a recovery it proposed or applied, a turn it runs) restarts
// that wait, so work it is still recovering never reads as stalled. In an
// app, a blocker autopilot gave up on reads plainly too.
func (api *API) autopilotAttention(
	ctx context.Context, item attentionItem, run execution.Run, app bool,
) (attentionItem, error) {
	if item.Kind == "blocker" {
		// Recovery ran out: the user hears it plainly, whoever was on it
		// (ADR-032).
		if blocker, exhausted := api.recoveryExhausted(ctx, run.ID); exhausted {
			item.ID = "recovery-exhausted:" + item.ID
			item.Kind = "recovery_exhausted"
			item.Notify = notifyAttention
			item.Severity = "warning"
			item.Actionable = true
			item.Title = "Commitarium couldn't finish this"
			item.Detail = exhaustedDetail(item.FeatureTitle, blocker.Kind)
			return item, nil
		}
	}
	if item.Kind == string(execution.RunWaitKindRoundCap) && api.roundCapHandled(ctx, item.FeatureID) {
		// Mayka handled its first round limit; this one is the user's
		// (ADR-032).
		item.ID = "round-cap-again:" + item.ID
		item.Title = "This needs your decision"
		item.Detail = item.FeatureTitle + ": its agents still can't agree, even after Mayka stepped in. " +
			"Check in with Mayka to decide."
		return item, nil
	}
	if api.conversations == nil || !autopilotLooksFirst(item.Kind) {
		return item, nil
	}
	blockedAt, err := api.runBlockedAt(ctx, run)
	if err != nil {
		return attentionItem{}, err
	}
	if !api.conversations.AutopilotHandles(ctx, item.ProjectID, item.FeatureID, blockedAt) {
		// An environment request keeps its own words: what is asked for.
		if app && item.Kind != "environment_approval" {
			item.Title = "This needs your help"
			item.Detail = item.FeatureTitle + " stopped and needs your help. Check in with Mayka."
		}
		return item, nil
	}
	quietSince := blockedAt
	if active := api.conversations.AutopilotActiveAt(ctx, item.ProjectID, item.FeatureID); active.After(quietSince) {
		quietSince = active
	}
	if stalledAt := quietSince.Add(autopilotStallAfter); api.clock().After(stalledAt) {
		item.ID = "autopilot-stalled:" + item.ID
		item.Kind = "autopilot_stalled"
		item.Notify = notifyAttention
		item.Severity = "warning"
		item.Actionable = true
		item.Title = "Autopilot hasn't finished this yet"
		item.Detail = fmt.Sprintf("%s has been waiting for %d minutes. Check in with Mayka.",
			item.FeatureTitle, int(autopilotStallAfter/time.Minute))
		item.UpdatedAt = stalledAt
		return item, nil
	}
	item.ID = "autopilot:" + item.ID
	item.Kind = "autopilot_handling"
	item.Notify = notifyQuiet
	item.Severity = "info"
	item.Actionable = false
	item.Title = "Autopilot is handling this"
	return item, nil
}

// autopilotLooksFirst reports whether a wait of this kind is one Mayka can
// move past herself where autopilot is on the work: a stop, or an
// environment change the lead asked for, which she continues without or
// leaves to the user. A question or a plan to approve she cannot answer,
// so those are the user's at once.
func autopilotLooksFirst(kind string) bool {
	switch kind {
	case "blocker", "run_failed", "environment_approval", string(execution.RunWaitKindRoundCap):
		return true
	}
	return false
}

// Notification categories for attention items. Quiet kinds are ordinary
// progress (validation, provisioning), the user's own doing (paused), or go
// on by themselves (usage_limit, retrying, implementation_held, merge_queued,
// autopilot_handling until autopilot gives up).
const (
	notifyQuiet     = ""
	notifyAttention = "attention"
	notifyFailure   = "failure"
	notifyAutoMerge = "auto_merge"
)

// clock is the API's time, which tests set.
func (api *API) clock() time.Time {
	if api.now != nil {
		return api.now()
	}
	return time.Now()
}

// A project's work is done once the last of Mayka's work orders merged and
// nothing of hers followed for workDoneQuiet: she often starts the next one,
// or a helper to check the result, right after a merge. What finished longer
// ago than workDoneFresh is no longer news, and merges further apart than
// workDoneGap are not one stretch of work.
const (
	workDoneQuiet = 3 * time.Minute
	workDoneFresh = 12 * time.Hour
	workDoneGap   = 2 * time.Hour
)

// workDone is the one notification for the work Mayka drove in a project:
// every work order of hers that was under way has merged and no helper of
// hers is still working there. A work order waiting in Ready or as a draft
// does not hold it back (it may wait for the user), nor does work
// Commitarium runs by itself in the background. Its ID names the last work
// order merged, so each stretch of work is announced once.
func (api *API) workDone(ctx context.Context, current project.Project, features []feature.Feature) (attentionItem, bool) {
	merged := make([]feature.Feature, 0)
	for _, work := range features {
		if work.CreatedBy != feature.CreatedByAssistant || work.Background {
			continue
		}
		switch work.State {
		case feature.StatePlanning, feature.StateImplementing, feature.StateReviewing, feature.StateReadyToMerge:
			return attentionItem{}, false
		case feature.StateCompleted:
			if work.MergePolicy == project.MergePolicyAutoAfterGates {
				merged = append(merged, work)
			}
		}
	}
	if len(merged) == 0 {
		return attentionItem{}, false
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].UpdatedAt.After(merged[j].UpdatedAt) })
	last := merged[0]
	if since := api.clock().Sub(last.UpdatedAt); since < workDoneQuiet || since > workDoneFresh {
		return attentionItem{}, false
	}
	if lister, ok := api.conversations.(helperLister); ok {
		helpers, err := lister.HelpersOf(ctx, current.ID)
		if err != nil && !errors.Is(err, conversations.ErrNotFound) {
			return attentionItem{}, false
		}
		for _, helper := range helpers {
			// One that asks or proposes waits for an answer, perhaps for
			// good; only one still at work may bring more.
			if !helper.Done && (helper.Seen == "" || strings.HasPrefix(helper.Seen, string(conversations.HelperWorking)+":")) {
				return attentionItem{}, false
			}
		}
	}
	stretch := 1
	for stretch < len(merged) && merged[stretch-1].UpdatedAt.Sub(merged[stretch].UpdatedAt) <= workDoneGap {
		stretch++
	}
	count := "1 work order merged"
	if stretch > 1 {
		count = fmt.Sprintf("%d work orders merged", stretch)
	}
	return attentionItem{
		ID: "work_done:" + last.ID, Kind: "work_done", Notify: notifyAutoMerge,
		Severity: "info", Actionable: false, ProjectID: current.ID, ProjectName: current.Name,
		FeatureID: last.ID, FeatureTitle: count, Title: "Work finished",
		Detail:    "Nothing is left under way. Last: " + last.Title + ".",
		UpdatedAt: last.UpdatedAt,
	}, true
}

func mergedTitle(currentFeature feature.Feature) string {
	if currentFeature.Kind == feature.KindSession {
		return "Session merged"
	}
	return "Work order merged"
}

func environmentNeedsAttention(status projectenvironment.Status) bool {
	return status == projectenvironment.StatusRequested || status == projectenvironment.StatusApproved ||
		status == projectenvironment.StatusProvisioning || status == projectenvironment.StatusFailed
}

func environmentAttention(base attentionItem, request projectenvironment.Request) attentionItem {
	base.ID = "environment:" + request.ID + ":" + string(request.Status) + ":" + request.UpdatedAt.Format(time.RFC3339Nano)
	base.EnvironmentRequestID = request.ID
	base.Kind = "environment_approval"
	base.Notify = notifyAttention
	base.Severity = "warning"
	base.Title = "Environment approval needed"
	base.Detail = request.Reason
	base.UpdatedAt = request.UpdatedAt
	switch request.Status {
	case projectenvironment.StatusApproved:
		// The host provisions it by itself (THIN_CLIENT_PLAN.md, T2).
		base.Kind = "environment_provisioning"
		base.Notify = notifyQuiet
		base.Actionable = false
		base.Title = "Environment change starting"
	case projectenvironment.StatusProvisioning:
		base.Kind = "environment_provisioning"
		base.Notify = notifyQuiet
		base.Actionable = false
		base.Title = "Environment change in progress"
	case projectenvironment.StatusFailed:
		base.Kind = "environment_failed"
		base.Notify = notifyFailure
		base.Severity = "error"
		base.Title = "Environment change failed"
		base.Detail = detailOr(request.Error, request.Reason)
	}
	return base
}

func validationAttention(base attentionItem, jobs []validation.Job) (attentionItem, bool) {
	if len(jobs) == 0 {
		return attentionItem{}, false
	}
	job := jobs[0]
	for _, candidate := range jobs[1:] {
		if candidate.CreatedAt.After(job.CreatedAt) ||
			(candidate.CreatedAt.Equal(job.CreatedAt) && candidate.ID < job.ID) {
			job = candidate
		}
	}
	base.ID = "validation:" + job.ID + ":" + string(job.Status)
	base.ValidationJobID = job.ID
	base.UpdatedAt = job.UpdatedAt
	switch job.Status {
	case validation.StatusPending:
		// The host runs every pending job by itself (THIN_CLIENT_PLAN.md, T2).
		base.Kind = "validation_pending"
		base.Notify = notifyQuiet
		base.Severity = "info"
		base.Actionable = false
		base.Title = "Validation starting"
		base.Detail = "The isolated checks for the approved revision start by themselves."
		return base, true
	case validation.StatusRunning:
		base.Kind = "validation_running"
		base.Notify = notifyQuiet
		base.Severity = "info"
		base.Actionable = false
		base.Title = "Validation in progress"
		base.Detail = "Isolated checks are running for the approved revision."
		return base, true
	case validation.StatusFailed:
		base.Kind = "validation_failed"
		base.Notify = notifyFailure
		base.Severity = "error"
		base.Title = "Validation failed"
		base.Detail = detailOr(job.Error, "The isolated checks failed and may be retried.")
		return base, true
	default:
		return attentionItem{}, false
	}
}

func runWaitAttention(base attentionItem, run execution.Run) attentionItem {
	base.ID = "run_wait:" + run.ID + ":" + string(run.WaitKind) + ":" + run.UpdatedAt.Format(time.RFC3339Nano)
	base.Kind = string(run.WaitKind)
	// Every wait is the user's, except a pause (the user's own doing) and
	// the waits below that go on by themselves.
	base.Notify = notifyAttention
	base.Severity = "warning"
	base.Detail = detailOr(run.Reason, "The run is waiting for a decision.")
	switch run.WaitKind {
	case execution.RunWaitKindClarification:
		base.Title = "Clarification needed"
	case execution.RunWaitKindPhaseCheckpoint:
		base.Title = "Phase approval needed"
		// A run that planned early waits to implement until the work it
		// builds on merges or a slot frees (ADR-037), and then goes on by
		// itself: nothing waits on the user.
		if execution.HeldBeforeImplementation(run.Reason) {
			base.Kind = "implementation_held"
			base.Notify = notifyQuiet
			base.Severity = "info"
			base.Actionable = false
			base.Title = "Planned, waiting to implement"
		}
	case execution.RunWaitKindRoundCap:
		base.Title = "Round limit reached"
	case execution.RunWaitKindMergeGate:
		base.Kind = "merge_approval"
		base.Title = "Merge approval needed"
		// A run in its project's merge queue merges when its turn comes, on
		// its own: nothing waits on the user.
		if execution.InMergeQueue(run.Reason) {
			base.Kind = "merge_queued"
			base.Notify = notifyQuiet
			base.Severity = "info"
			base.Actionable = false
			base.Title = "Waiting to merge"
		}
	case execution.RunWaitKindPaused:
		base.Title = "Run paused"
		base.Notify = notifyQuiet
	default:
		base.Kind = "blocker"
		base.Title = "Run blocked"
	}
	return base
}

func detailOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func capCompletedItems(items []attentionItem, maximum int) []attentionItem {
	completed := 0
	out := make([]attentionItem, 0, len(items))
	for _, item := range items {
		if !item.Actionable {
			if item.Kind != "auto_merge_completed" {
				out = append(out, item)
				continue
			}
			if completed >= maximum {
				continue
			}
			completed++
		}
		out = append(out, item)
	}
	return out
}
