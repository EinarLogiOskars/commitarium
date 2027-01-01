package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// ConversationService is the assistant (ASSISTANT_PLAN.md): conversations at
// the top level and per project, its settings, and the actions it proposes.
type ConversationService interface {
	Act(ctx context.Context, attemptID string, action featureartifact.AssistantAction) (string, error)
	Settings(ctx context.Context) (conversations.Settings, error)
	RequiresApproval(ctx context.Context, model string) bool
	SaveSettings(ctx context.Context, settings conversations.Settings) (conversations.Settings, error)
	Get(ctx context.Context, scope string) (conversations.Conversation, error)
	Send(ctx context.Context, scope, message, key string) (conversations.Conversation, error)
	SaveNotes(ctx context.Context, scope, notes string) (conversations.Conversation, error)
	Action(ctx context.Context, scope, actionID string) (conversations.Action, error)
	Resolve(ctx context.Context, scope, actionID string, status conversations.ActionStatus, result string, created conversations.Created) (conversations.Conversation, error)
	Settle(ctx context.Context, scope, actionID, result string) (conversations.Conversation, error)
	// BeginApproval marks a card as being approved until done is called.
	BeginApproval(ctx context.Context, scope, actionID string) (done func(), err error)
	StartGoal(ctx context.Context, scope string, level int) (conversations.Conversation, error)
	StopGoal(ctx context.Context, scope string) (conversations.Conversation, error)
	ActiveGoals(ctx context.Context) (map[string]conversations.Goal, error)
	StartLaunch(ctx context.Context, scope string) (conversations.Conversation, error)
	ActiveLaunches(ctx context.Context) (map[string]conversations.LaunchStage, error)
	AutopilotHandles(ctx context.Context, scope, workOrderID string, blockedAt time.Time) bool
	AutopilotActiveAt(ctx context.Context, scope, workOrderID string) time.Time
}

// startLaunchHandler marks a new app's launch (APPS_PLAN.md): the
// coordinator then sets up the stack its vision recommends and builds the
// whole vision on autopilot.
func (api *API) startLaunchHandler(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	start := api.conversations.StartLaunch
	// Build it's launch: the plan's items are handed already (ADR-044).
	if planned, ok := api.conversations.(interface {
		StartPlanLaunch(ctx context.Context, scope string) (conversations.Conversation, error)
	}); ok && r.URL.Query().Get("hands") == "plan" {
		start = planned.StartPlanLaunch
	}
	conversation, err := start(r.Context(), r.PathValue("scope"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// ProjectSetUpper sets a new app up through handler exactly as the project's
// own setup request does: how a launch sets up the stack its vision
// recommends.
func ProjectSetUpper(handler http.Handler) func(ctx context.Context, projectID string, presets []string, frameworks string) error {
	return func(ctx context.Context, projectID string, presets []string, frameworks string) error {
		body, err := json.Marshal(projectSetupRequest{Presets: presets, Frameworks: frameworks})
		if err != nil {
			return err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"/api/v1/projects/"+url.PathEscape(projectID)+"/setup", bytes.NewReader(body))
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")
		response := &recordedResponse{header: http.Header{}, status: http.StatusOK}
		handler.ServeHTTP(response, request)
		if response.status == http.StatusOK || response.status == http.StatusCreated {
			return nil
		}
		var failure errorResponse
		if json.Unmarshal(response.body.Bytes(), &failure) == nil {
			switch {
			case failure.Error.Code == "project_has_code":
				return conversations.ErrProjectHasCode
			case failure.Error.Message != "":
				return errors.New(failure.Error.Message)
			}
		}
		return fmt.Errorf("HTTP %d", response.status)
	}
}

// listAutopilotHandler answers the autopilot goals that are on, by project,
// for the project list.
func (api *API) listAutopilotHandler(w http.ResponseWriter, r *http.Request) {
	goals, err := api.conversations.ActiveGoals(r.Context())
	if err != nil {
		writeConversationError(w, err)
		return
	}
	launches, err := api.conversations.ActiveLaunches(r.Context())
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"goals": goals, "launches": launches}, "autopilot goals")
}

type startAutopilotRequest struct {
	Level int `json:"level"`
}

func (api *API) startAutopilotHandler(w http.ResponseWriter, r *http.Request) {
	var body startAutopilotRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	conversation, err := api.conversations.StartGoal(r.Context(), r.PathValue("scope"), body.Level)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

func (api *API) stopAutopilotHandler(w http.ResponseWriter, r *http.Request) {
	conversation, err := api.conversations.StopGoal(r.Context(), r.PathValue("scope"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// autopilotApproval marks an approval autopilot makes for the assistant,
// not the user: it may not act on the user's own work orders (ADR-027).
type autopilotApproval struct{}

func approvedByAutopilot(ctx context.Context) bool {
	marked, _ := ctx.Value(autopilotApproval{}).(bool)
	return marked
}

// AssistantActionApplier approves assistant actions through handler exactly
// as the user's Approve button does, with a new work order started: how
// autopilot takes over an action. Unlike the user's approval, it is refused
// on a work order the user created. The error carries the API's message.
func AssistantActionApplier(handler http.Handler) func(ctx context.Context, scope, actionID string) error {
	return func(ctx context.Context, scope, actionID string) error {
		ctx = context.WithValue(ctx, autopilotApproval{}, true)
		request, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"/api/v1/assistant/conversations/"+url.PathEscape(scope)+"/actions/"+url.PathEscape(actionID)+"/approve",
			strings.NewReader(`{"start":true}`))
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")
		response := &recordedResponse{header: http.Header{}, status: http.StatusOK}
		handler.ServeHTTP(response, request)
		if response.status == http.StatusOK {
			return nil
		}
		var failure errorResponse
		if json.Unmarshal(response.body.Bytes(), &failure) == nil && failure.Error.Message != "" {
			return errors.New(failure.Error.Message)
		}
		return fmt.Errorf("HTTP %d", response.status)
	}
}

type recordedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (response *recordedResponse) Header() http.Header            { return response.header }
func (response *recordedResponse) Write(data []byte) (int, error) { return response.body.Write(data) }
func (response *recordedResponse) WriteHeader(status int)         { response.status = status }

func (api *API) getAssistantSettingsHandler(w http.ResponseWriter, r *http.Request) {
	settings, err := api.conversations.Settings(r.Context())
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings, "assistant settings")
}

func (api *API) saveAssistantSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var body conversations.Settings
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	saved, err := api.conversations.SaveSettings(r.Context(), body)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved, "assistant settings")
}

func (api *API) getConversationHandler(w http.ResponseWriter, r *http.Request) {
	conversation, err := api.conversations.Get(r.Context(), r.PathValue("scope"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// conversationMessageRequest is the user's message, with whether the app
// shows Developer mode, which decides how far a new app may reach (ADR-035).
type conversationMessageRequest struct {
	Message       string `json:"message"`
	DeveloperMode *bool  `json:"developer_mode,omitempty"`
	// Spoken marks a message said aloud on a call.
	Spoken bool `json:"spoken,omitempty"`
	// Viewing is the project on the user's screen as they send it. Only
	// Mayka's own chat reads it, to know what "this" is; it is not kept
	// (MAYKA_EVERYWHERE_PLAN.md, E-D3).
	Viewing string `json:"viewing,omitempty"`
	// Attachments name the files attached to it, among the scope's
	// documents (POST /api/v1/attachments/{scope}).
	Attachments []string `json:"attachments,omitempty"`
}

// attachedSender sends a message carrying files.
type attachedSender interface {
	SendAttached(ctx context.Context, scope, message, key string, attachments []string) (conversations.Conversation, error)
}

// developerModeSetter records whether the user uses Developer mode.
type developerModeSetter interface {
	SetDeveloperMode(ctx context.Context, scope string, on bool) error
}

func (api *API) sendConversationHandler(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	var body conversationMessageRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	if setter, ok := api.conversations.(developerModeSetter); ok && body.DeveloperMode != nil {
		if err := setter.SetDeveloperMode(r.Context(), r.PathValue("scope"), *body.DeveloperMode); err != nil {
			writeConversationError(w, err)
			return
		}
	}
	var conversation conversations.Conversation
	var err error
	ctx := r.Context()
	if body.Spoken {
		ctx = conversations.Spoken(ctx)
	}
	if body.Viewing != "" {
		// Her own chat checks it; a project gone meanwhile is no reason
		// to lose the message.
		ctx = conversations.Viewing(ctx, body.Viewing)
	}
	if sender, ok := api.conversations.(attachedSender); ok && len(body.Attachments) > 0 {
		conversation, err = sender.SendAttached(ctx, r.PathValue("scope"), body.Message, key, body.Attachments)
	} else {
		conversation, err = api.conversations.Send(ctx, r.PathValue("scope"), body.Message, key)
	}
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, conversation, "assistant conversation")
}

// turnRetrier runs again a turn whose automatic retries ran out.
type turnRetrier interface {
	RetryTurn(ctx context.Context, scope string) (conversations.Conversation, error)
}

// retryConversationTurnHandler runs the assistant's failed turn again, so
// the user need not send their message again.
func (api *API) retryConversationTurnHandler(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	retrier, ok := api.conversations.(turnRetrier)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the assistant is unavailable")
		return
	}
	conversation, err := retrier.RetryTurn(r.Context(), r.PathValue("scope"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, conversation, "assistant conversation")
}

type conversationNotesRequest struct {
	Notes string `json:"notes"`
}

func (api *API) saveConversationNotesHandler(w http.ResponseWriter, r *http.Request) {
	var body conversationNotesRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	conversation, err := api.conversations.SaveNotes(r.Context(), r.PathValue("scope"), body.Notes)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// focusSetter focuses a project's conversation on an item (ADR-035).
type focusSetter interface {
	SetFocus(ctx context.Context, scope string, focus *conversations.Focus) (conversations.Conversation, error)
}

// setConversationFocusHandler focuses the conversation on what the user
// opened the assistant from; DELETE clears it.
func (api *API) setConversationFocusHandler(w http.ResponseWriter, r *http.Request) {
	setter, ok := api.conversations.(focusSetter)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the assistant's focus is unavailable")
		return
	}
	var focus *conversations.Focus
	if r.Method != http.MethodDelete {
		focus = &conversations.Focus{}
		if !decodeSingleJSON(w, r, focus) {
			return
		}
	}
	conversation, err := setter.SetFocus(r.Context(), r.PathValue("scope"), focus)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

func (api *API) dismissConversationActionHandler(w http.ResponseWriter, r *http.Request) {
	conversation, err := api.conversations.Resolve(
		r.Context(), r.PathValue("scope"), r.PathValue("actionID"), conversations.ActionDismissed, "", conversations.Created{},
	)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

type approveActionRequest struct {
	// Start also starts a created work order.
	Start bool `json:"start"`
	// ConfirmPremium is the user's explicit approval of the premium models the
	// action uses; without it such an action is refused.
	ConfirmPremium bool `json:"confirm_premium"`
	// LeadAgent, LeadModel, ReviewerAgent, and ReviewerModel replace the
	// agents and models a new or started work order runs on: the user's
	// choice over the assistant's, refused like any choice that cannot run
	// (ADR-027).
	LeadAgent     string `json:"lead_agent,omitempty"`
	LeadModel     string `json:"lead_model,omitempty"`
	ReviewerAgent string `json:"reviewer_agent,omitempty"`
	ReviewerModel string `json:"reviewer_model,omitempty"`
}

// handed reports whether the work order an action acts on is Mayka's to
// finish, merge included (ADR-044): it merges by itself once its gates
// pass, as work made for a goal's item or on the user's word does, or the
// user handed it to her with the goal.
func (api *API) handed(ctx context.Context, target string, action conversations.Action) bool {
	if action.WorkOrderID == "" || action.Type == featureartifact.AssistantCreateWorkOrder || api.features == nil ||
		conversations.IsGroup(target) {
		return false
	}
	stored, err := api.features.GetByID(ctx, target, action.WorkOrderID)
	if err != nil {
		return false
	}
	if stored.MergePolicy == project.MergePolicyAutoAfterGates {
		return true
	}
	conversation, err := api.conversations.Get(ctx, target)
	return err == nil && conversation.Goal.Hands(stored.ID)
}

// approveConversationActionHandler runs one action the assistant proposed,
// through the same paths as the app's own buttons.
func (api *API) approveConversationActionHandler(w http.ResponseWriter, r *http.Request) {
	scope, actionID := r.PathValue("scope"), r.PathValue("actionID")
	var body approveActionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	// From here to its end the card is this approval's: Mayka's withdrawal
	// and the watcher's settling leave it be, so what it makes is never
	// answered with "no longer waiting".
	done, err := api.conversations.BeginApproval(r.Context(), scope, actionID)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	defer done()
	action, err := api.conversations.Action(r.Context(), scope, actionID)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if featureartifact.WorkspaceCard(action.Type) {
		// A second approval of the same card waits for the first and then
		// finds it no longer pending, so it never makes a second workspace.
		unlock := api.workspaceCards.lock(scope + "/" + actionID)
		defer unlock()
		if action, err = api.conversations.Action(r.Context(), scope, actionID); err != nil {
			writeConversationError(w, err)
			return
		}
	}
	if action.Chat != "" {
		// What the action does acts in the chat that proposed it: a goal it
		// starts reports there (ADR-038).
		r = r.WithContext(conversations.InChat(r.Context(), action.Chat))
	}
	if action.Status == conversations.ActionApplied && action.StartFailed != "" {
		// A created app or project whose start failed: approving it again
		// finishes that on the same project, wherever the card now is.
		api.retryStart(w, r, scope, action)
		return
	}
	if action.Status != conversations.ActionProposed {
		writeError(w, http.StatusConflict, "action_not_pending", "the action is no longer waiting for approval")
		return
	}
	// At the top level the assistant only creates apps and projects to plan;
	// everything else acts in a project, except research and helpers, which need none,
	// and the server's cards, which act on the server.
	topLevel := action.Type == featureartifact.AssistantCreateApp || action.Type == featureartifact.AssistantPlanProject
	// Workspace cards, and a new app or project from a project's chat,
	// carry their own rules of where they may be (WORKSPACE_ACTIONS_PLAN.md).
	if why, err := conversations.WorkspaceScope(r.Context(), api.projects, scope, &action.AssistantAction); err != nil {
		writeConversationError(w, err)
		return
	} else if why != "" {
		writeError(w, http.StatusConflict, "action_not_here", why)
		return
	}
	// target is the project the action acts on: the chat's own, or, from a
	// workspace's chat or Mayka's own, the project it names, on which it is
	// applied exactly as if that project's chat had proposed it.
	target := scope
	if conversations.Across(scope, action.Chat) {
		may, needsProject := conversations.Carries(scope, action.AssistantAction)
		if !may {
			writeError(w, http.StatusConflict, "action_needs_project", "this action runs in a project's own conversation")
			return
		}
		if needsProject {
			if err := conversations.Reaches(r.Context(), api.projects, scope, action.ProjectID); errors.Is(err, conversations.ErrNotMember) {
				code := "not_in_workspace"
				if !conversations.IsGroup(scope) {
					code = "action_needs_project"
				}
				writeError(w, http.StatusConflict, code, err.Error())
				return
			} else if err != nil {
				writeConversationError(w, err)
				return
			}
			target = action.ProjectID
			// Its project's routes act on the project's own chats.
			r = r.WithContext(conversations.InChat(r.Context(), ""))
		}
	} else if action.Type != featureartifact.AssistantResearch && action.Type != featureartifact.AssistantDelegate &&
		action.Type != featureartifact.AssistantRevise &&
		!featureartifact.AnyChat(action.Type) && !featureartifact.WorkspaceCard(action.Type) &&
		// A new app or project from a project's chat joins its workspace,
		// which WorkspaceScope checked.
		!(topLevel && scope != conversations.TopLevel) &&
		(scope == conversations.TopLevel) != topLevel {
		writeError(w, http.StatusConflict, "action_needs_project", "this action runs in a project's conversation, and a new app at the top level")
		return
	}
	// A card whose work order already got where it leads settles, rather
	// than fail: the user pressed it late, or autopilot came after them.
	if result, err := api.staleResult(r.Context(), target, action); err != nil {
		writeConversationError(w, err)
		return
	} else if result != "" {
		conversation, err := api.conversations.Settle(r.Context(), scope, actionID, result)
		if err != nil {
			writeConversationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, conversation, "assistant conversation")
		return
	}
	// A project is planned only in Developer mode; without it, an app stays
	// self-contained (ADR-035).
	if action.Type == featureartifact.AssistantPlanProject {
		conversation, err := api.conversations.Get(r.Context(), scope)
		if err != nil {
			writeConversationError(w, err)
			return
		}
		if !conversation.Developer {
			writeError(w, http.StatusConflict, "developer_mode_required",
				"planning a project needs Developer mode, in Settings; without it Mayka builds a self-contained app")
			return
		}
		// Its chat moves into the project, which waits for its turn to end.
		if conversation.Status == conversations.StatusRunning {
			writeConversationError(w, conversations.ErrBusy)
			return
		}
	}
	chosen := make([]string, 0, 4)
	if action.Type == featureartifact.AssistantCreateWorkOrder || action.Type == featureartifact.AssistantStartWorkOrder {
		for _, choice := range []struct {
			name           string
			value, current *string
		}{
			{"lead agent ", &body.LeadAgent, &action.LeadAgent},
			{"lead ", &body.LeadModel, &action.LeadModel},
			{"reviewer agent ", &body.ReviewerAgent, &action.ReviewerAgent},
			{"reviewer ", &body.ReviewerModel, &action.ReviewerModel},
		} {
			if value := strings.TrimSpace(*choice.value); value != "" && value != *choice.current {
				*choice.current = value
				chosen = append(chosen, choice.name+value)
			}
		}
	}
	// Premium is judged on the models that will run, not only those the card
	// names: a started work order keeps its own unless the card replaces them.
	premium, err := api.premiumModels(r.Context(), target, action)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	// The work order is the user's own: the watcher's approval stops there
	// unless the user asked for the action, and then it becomes hers.
	theirs, err := api.usersWorkOrder(r.Context(), target, action)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	// The user's approval may act on any work order and model; the
	// watcher's, for an action Mayka took, stops at the hard limits
	// (ADR-041).
	if approvedByAutopilot(r.Context()) {
		if reason := conversations.HardLimit(action, conversations.Limits{
			Handed: api.handed(r.Context(), target, action), Theirs: theirs, Premium: premium,
		}); reason != "" {
			writeError(w, http.StatusConflict, "left_for_user", "it waits for the user's approval: "+reason)
			return
		}
	}
	if len(premium) > 0 && !body.ConfirmPremium {
		writeError(w, http.StatusConflict, "premium_approval_required",
			"this action uses "+strings.Join(premium, ", ")+", which needs your explicit approval")
		return
	}
	var result string
	var ok bool
	status := conversations.ActionApplied
	// The work order the action touched, for the app to open; a new one's ID
	// is known only once it exists.
	workOrderID := action.WorkOrderID
	projectID, workspaceID, planID := "", "", ""
	// A helper the action started, whose questions and results come back to
	// the assistant (ADR-035).
	var helper *conversations.Helper
	switch action.Type {
	case featureartifact.AssistantCreateWorkspace:
		result, workspaceID, ok = api.applyCreateWorkspace(w, r, action)
		if setter, isSetter := api.conversations.(developerModeSetter); ok && isSetter {
			// Workspaces are a Developer mode card: its chat knows that
			// before the user writes there.
			_ = setter.SetDeveloperMode(r.Context(), workspaceID, true)
		}
	case featureartifact.AssistantMoveProject:
		result, ok = api.applyMoveProject(w, r, action)
	case featureartifact.AssistantDeleteWorkspace:
		var answered bool
		result, answered, ok = api.applyDeleteWorkspace(w, r, scope, action)
		if answered {
			// Its own chat went with the workspace.
			return
		}
	case featureartifact.AssistantCreateApp:
		result, projectID, ok = api.applyCreateApp(w, r, scope, action)
	case featureartifact.AssistantPlanProject:
		result, projectID, ok = api.applyPlanProject(w, r, scope, action)
	case featureartifact.AssistantCreateWorkOrder:
		// A work order queued behind other work is created now and started
		// later (HoldStart).
		// One whose brief is written first is created as a draft (ADR-035).
		result, workOrderID, ok = api.applyCreateWorkOrder(w, r, target, action, body.Start && !action.HoldStart && !action.Brief)
		if ok && action.Brief {
			result, helper, ok = api.applyWriteBrief(w, r, target, workOrderID, action.Description, "assistant-"+action.ID)
		}
	case featureartifact.AssistantWriteBrief:
		result, helper, ok = api.applyWriteBrief(w, r, target, action.WorkOrderID, action.Description, "assistant-"+action.ID)
	case featureartifact.AssistantAcceptBrief:
		result, ok = api.applyAcceptBrief(w, r, target, action)
	case featureartifact.AssistantDesignStack:
		result, helper, ok = api.applyDesignStack(w, r, target, action)
	case featureartifact.AssistantApplyStack:
		result, ok = api.applyStack(w, r, target, action)
	case featureartifact.AssistantStartWorkOrder:
		result, ok = api.applyStartWorkOrder(w, r, target, action)
	case featureartifact.AssistantChangeModels:
		result, ok = api.applyChangeModels(w, r, target, action)
	case featureartifact.AssistantAddVisionItem:
		result, ok = api.applyAddVisionItem(w, r, target, action)
	case featureartifact.AssistantContinueWorkOrder:
		action.How = "continue"
		result, ok = api.applyRecoverWorkOrder(w, r, target, action)
	case featureartifact.AssistantRecoverWorkOrder:
		result, ok = api.applyRecoverWorkOrder(w, r, target, action)
	case featureartifact.AssistantApprovePackages, featureartifact.AssistantDeclinePackages:
		result, ok = api.applyAnswerPackages(w, r, target, action)
	case featureartifact.AssistantSetUpPreview:
		result, workOrderID, ok = api.applySetUpPreview(w, r, target, action)
	case featureartifact.AssistantDeployApp, featureartifact.AssistantSetAppsPage,
		featureartifact.AssistantListOnAppsPage, featureartifact.AssistantAddDomain,
		featureartifact.AssistantInstallAuthentik, featureartifact.AssistantSetAppAccess,
		featureartifact.AssistantSetHomelab:
		// The server's host applies it (THIN_CLIENT_PLAN.md, T1): the card
		// shows it applying until the host reports how it went.
		applier, isApplier := api.conversations.(hostApplier)
		if !isApplier {
			writeError(w, http.StatusServiceUnavailable, "server_actions_unavailable", "the server's changes cannot be applied here")
			return
		}
		conversation, err := applier.ApplyOnHost(r.Context(), scope, actionID)
		if err != nil {
			writeConversationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, conversation, "assistant conversation")
		return
	case featureartifact.AssistantWriteVision:
		result, helper, ok = api.applyWriteVision(w, r, target, action)
	case featureartifact.AssistantAnswerHelper:
		result, ok = api.applyAnswerHelper(w, r, scope, action)
	case featureartifact.AssistantResearch:
		result, helper, ok = api.applyResearch(w, r, scope, action)
	case featureartifact.AssistantDelegate:
		result, helper, ok = api.applyDelegate(w, r, scope, action)
	case featureartifact.AssistantRevise:
		result, ok = api.applyRevise(w, r, scope, action)
	case featureartifact.AssistantUpdatePlan:
		result, planID, ok = api.applyUpdatePlan(w, r, target, action)
	case featureartifact.AssistantBuildPlan:
		plan, settled, err := api.planToBuild(r.Context(), target, action)
		if err != nil {
			writeError(w, http.StatusConflict, "plan_not_built", "the plan could not be built: "+err.Error())
			return
		}
		if settled != "" {
			// Built from the plan page or another chat's card first, or
			// deleted: the card settles rather than fail.
			api.settleCard(w, r, scope, actionID, settled)
			return
		}
		result, ok = api.applyBuildPlan(w, r, target, plan)
	case featureartifact.AssistantStartPlanning:
		// A card from when a plan was opened in a chat: there is nothing
		// to open any more.
		api.settleCard(w, r, scope, actionID, "Plans are no longer opened: ask Mayka for a plan and she writes it.")
		return
	case featureartifact.AssistantSetSay:
		result, ok = api.applySetSay(w, r, target, action)
	case featureartifact.AssistantDropGoalItem:
		result, ok = api.applyDropGoalItem(w, r, scope, action)
	case featureartifact.AssistantSetUpStack:
		result, workOrderID, ok = api.applySetUpStack(w, r, target)
	case featureartifact.AssistantCloseWorkOrder:
		closed, err := api.closeWorkOrder(r.Context(), target, action.WorkOrderID, "assistant-"+action.ID)
		if err != nil {
			writeCloseError(w, target, action.WorkOrderID, err)
			return
		}
		result, ok = fmt.Sprintf("Closed “%s”.", closed.Title), true
	case featureartifact.AssistantMergeWorkOrder:
		result, ok = api.applyMergeWorkOrder(w, r, target, action)
	case featureartifact.AssistantLinkWorkOrders:
		result, ok = api.applyLinkWorkOrders(w, r, target, action)
	case featureartifact.AssistantStartAutopilot:
		if _, err := api.conversations.StartGoal(r.Context(), scope, action.Priority); errors.Is(err, conversations.ErrNothingLeft) {
			// Everything it would finish is done: the card settles, the
			// user pressed it late or autopilot came after the work.
			conversation, err := api.conversations.Settle(r.Context(), scope, actionID, "Already done.")
			if err != nil {
				writeConversationError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, conversation, "assistant conversation")
			return
		} else if err != nil {
			writeConversationError(w, err)
			return
		}
		result, ok = fmt.Sprintf("Autopilot is on: finish P%d.", action.Priority), true
		if action.Priority == conversations.AllPriorities {
			result = "Autopilot is on: finish the vision."
		}
	default:
		writeError(w, http.StatusBadRequest, "unknown_action", "the action is not one Commitarium can run")
		return
	}
	if !ok {
		return
	}
	if helper != nil && target != scope {
		// The workspace's chat follows the helper; it works for the project.
		helper.ProjectID = target
	}
	if theirs != "" && action.Asked && status == conversations.ActionApplied {
		api.handOver(r.Context(), target, action.WorkOrderID)
	}
	if len(chosen) > 0 {
		result += " The user chose " + strings.Join(chosen, " and ") + "."
	}
	api.keepBuildsOn(r.Context(), action, workOrderID)
	conversation, err := api.conversations.Resolve(r.Context(), scope, actionID, status, result, conversations.Created{WorkOrderID: workOrderID, ProjectID: projectID, WorkspaceID: workspaceID, PlanID: planID, Helper: helper})
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if action.Type == featureartifact.AssistantCreateWorkspace && scope == conversations.TopLevel {
		// The chat that made the workspace carries on in it.
		if moved, ok := api.followIntoWorkspace(r.Context(), action, workspaceID); ok {
			conversation = moved
		}
	}
	if action.Type == featureartifact.AssistantCreateApp || action.Type == featureartifact.AssistantPlanProject {
		if conversation, err = api.startCreated(r.Context(), scope, action, projectID, conversation.Developer, false); err != nil {
			writeError(w, http.StatusBadGateway, "project_not_started", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// settleCard settles a card that is no longer needed, with why, and answers
// its conversation.
func (api *API) settleCard(w http.ResponseWriter, r *http.Request, scope, actionID, result string) {
	conversation, err := api.conversations.Settle(r.Context(), scope, actionID, result)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// retryStart finishes what follows an applied create_app or plan_project
// whose start failed (startCreated): the project exists, so nothing is
// created again, and a chat that moved stays where it is.
func (api *API) retryStart(w http.ResponseWriter, r *http.Request, scope string, action conversations.Action) {
	conversation, err := api.conversations.Get(r.Context(), scope)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if conversation.Status == conversations.StatusRunning {
		writeConversationError(w, conversations.ErrBusy)
		return
	}
	if conversation, err = api.startCreated(r.Context(), scope, action, action.ProjectID, conversation.Developer, true); err != nil {
		writeError(w, http.StatusBadGateway, "project_not_started", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, conversation, "assistant conversation")
}

// staleResult says why an action on a work order is no longer needed, as
// the work order is now, or "" while it is (conversations.StaleResult).
func (api *API) staleResult(ctx context.Context, scope string, action conversations.Action) (string, error) {
	switch action.Type {
	case featureartifact.AssistantStartWorkOrder, featureartifact.AssistantCloseWorkOrder,
		featureartifact.AssistantContinueWorkOrder, featureartifact.AssistantRecoverWorkOrder,
		featureartifact.AssistantApprovePackages, featureartifact.AssistantDeclinePackages,
		featureartifact.AssistantMergeWorkOrder:
	default:
		return "", nil
	}
	if action.WorkOrderID == "" || api.features == nil {
		return "", nil
	}
	stored, err := api.features.GetByID(ctx, scope, action.WorkOrderID)
	if errors.Is(err, feature.ErrNotFound) {
		// The action's own path answers a missing work order.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	blocked, canTell := false, api.execution != nil
	if canTell {
		runs, err := api.execution.RunsForFeature(ctx, stored.ID)
		if err != nil {
			return "", err
		}
		if len(runs) > 0 {
			latest := execution.NewestRun(runs)
			blocked = latest.Status == execution.RunStatusWaitingForUser &&
				(latest.WaitKind == execution.RunWaitKindBlocker || latest.WaitKind == execution.RunWaitKindRoundCap)
		}
	}
	return conversations.StaleResult(action.AssistantAction, stored.State, blocked, canTell), nil
}

// handOver makes the user's work order Mayka's once they asked her in the
// chat to act on it ("get it going"): from then on she drives it as her own,
// every step of it, under her say (ADR-041). A failure only leaves it theirs.
func (api *API) handOver(ctx context.Context, scope, workOrderID string) {
	marker, ok := api.features.(conversations.CreatorMarker)
	if !ok || workOrderID == "" {
		return
	}
	if err := marker.MarkCreatedByAssistant(ctx, scope, []string{workOrderID}); err != nil {
		log.Printf("hand work order %s to Mayka: %v", workOrderID, err)
	}
}

// usersWorkOrder is the title of the work order an action acts on when the
// user created it by hand and did not hand it over with an autopilot goal:
// whatever Mayka's say, it is theirs (ADR-041). Empty when it is hers, or the
// action names none.
func (api *API) usersWorkOrder(ctx context.Context, scope string, action conversations.Action) (string, error) {
	if action.WorkOrderID == "" || action.Type == featureartifact.AssistantCreateWorkOrder || api.features == nil {
		return "", nil
	}
	stored, err := api.features.GetByID(ctx, scope, action.WorkOrderID)
	if errors.Is(err, feature.ErrNotFound) {
		// The action's own path answers a missing work order.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if stored.CreatedBy == feature.CreatedByAssistant {
		return "", nil
	}
	conversation, err := api.conversations.Get(ctx, scope)
	if err != nil {
		return "", err
	}
	if conversation.Goal.Hands(stored.ID) {
		return "", nil
	}
	return stored.Title, nil
}

func (api *API) applyCreateWorkOrder(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action, start bool,
) (string, string, bool) {
	ctx := r.Context()
	if api.toolchains != nil {
		manifest, err := api.projectToolchain(ctx, projectID)
		if err != nil {
			api.writeToolchainError(w, projectID, "check before an assistant work order", err)
			return "", "", false
		}
		if manifest.Status != toolchain.StatusConfigured {
			writeError(w, http.StatusConflict, "project_toolchain_required", "choose or detect the project toolchain before creating a work order")
			return "", "", false
		}
	}
	if _, err := api.projects.GetByID(ctx, projectID); err != nil {
		writeConversationError(w, err)
		return "", "", false
	}
	overrides, err := api.assistantSettings(ctx, action.AssistantAction)
	if err != nil {
		if !writeChoiceError(w, err) {
			writeConversationError(w, err)
		}
		return "", "", false
	}
	if start {
		// A work order the action starts must run: refuse before creating it.
		if overrides.AgentProviders == nil {
			writeChoiceError(w, errIncompleteAssistantChoice)
			return "", "", false
		}
		skipReviewer := overrides.Steps != nil && overrides.Steps.SkipReviewer
		if err := api.checkWorkChoice(ctx, *overrides.AgentProviders, *overrides.AgentModels, skipReviewer); err != nil {
			if !writeChoiceError(w, err) {
				writeConversationError(w, err)
			}
			return "", "", false
		}
	}
	description := action.Description
	if action.VisionItemID != "" && api.visions != nil {
		if current, err := api.visions.Get(ctx, projectID); err == nil {
			if item, label, found := vision.Find(current.Plan, action.VisionItemID); found {
				description = strings.TrimSpace(description + "\n\nPart of the project's vision as " + label + ".")
				description = withSlice(description, current, item)
			}
		}
	}
	// The files the user attached that its agents need: the goal names them,
	// so they reach the lead's checkout and its prompt.
	description = documents.WithAttached(description, api.attachedDocuments(ctx, projectID, action.Attachments))
	// The assistant's work order is its own to drive (ADR-027).
	overrides.CreatedBy = feature.CreatedByAssistant
	itemID := api.itemToLink(ctx, projectID, action)
	if api.finishes(ctx, projectID, action, itemID) {
		// Handed to her to finish: it runs through and merges once its
		// gates pass, with no step waiting on the user (ADR-044).
		merge, autonomy := project.MergePolicyAutoAfterGates, project.AutonomyPolicyRunToCompletion
		overrides.MergePolicy, overrides.AutonomyPolicy = &merge, &autonomy
	}
	created, err := api.features.Create(ctx, projectID, action.Title, description, overrides)
	if err != nil {
		log.Printf("create the assistant's work order %q: %v", action.Title, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return "", "", false
	}
	if itemID != "" {
		if _, err := api.visions.LinkWorkOrder(ctx, projectID, itemID, created.ID); err != nil {
			log.Printf("link work order %q to vision item %q: %v", created.ID, itemID, err)
		}
	}
	result := "Created the work order “" + created.Title + "” (" + created.ID + ")."
	if !start {
		return result, created.ID, true
	}
	clarification := false
	if _, ok := api.startFeature(w, r, created, "assistant-"+action.ID, &startRunRequest{
		Steps: &workStepsRequest{Clarification: &clarification},
	}); !ok {
		return "", "", false
	}
	return "Created and started the work order “" + created.Title + "” (" + created.ID + ").", created.ID, true
}

// finishes reports whether a new work order of the assistant's is hers to
// finish without the user: they said so when they asked for it (Finish,
// which only an asked action keeps), or it is for an item of the goal they
// handed her. Work she thought of herself keeps the project's own policies,
// so its merge waits for the user's word.
func (api *API) finishes(ctx context.Context, projectID string, action conversations.Action, itemID string) bool {
	if action.Finish && action.Asked {
		return true
	}
	// The item it takes over, which may be that of the work order it
	// replaces rather than one the action names.
	if itemID == "" {
		itemID = action.VisionItemID
	}
	if itemID == "" {
		return false
	}
	conversation, err := api.conversations.Get(ctx, projectID)
	return err == nil && conversation.Goal.Holds(itemID)
}

// itemToLink is the vision item a new work order of the assistant's takes
// over: the one the action names, or else the item of a work order the same
// message closed, which it replaces. An item keeps a work order that is
// still open: a second one for it, such as a follow-up, does not take its
// place, or the item would follow work that may never land.
func (api *API) itemToLink(ctx context.Context, projectID string, action conversations.Action) string {
	if api.visions == nil {
		return ""
	}
	current, err := api.visions.Get(ctx, projectID)
	if err != nil {
		return ""
	}
	itemID := action.VisionItemID
	if itemID == "" {
		itemID = api.replacedItem(ctx, projectID, current.Plan, action)
	}
	item, _, found := vision.Find(current.Plan, itemID)
	if !found || item.FeatureID == "" {
		return itemID
	}
	linked, err := api.features.GetByID(ctx, projectID, item.FeatureID)
	if err == nil && linked.State != feature.StateCancelled {
		return ""
	}
	return itemID
}

// replacedItem is the vision item of a work order closed by a card from the
// same message as action, the work order action replaces.
func (api *API) replacedItem(
	ctx context.Context, projectID string, plan featureartifact.VisionPlan, action conversations.Action,
) string {
	conversation, err := api.conversations.Get(ctx, projectID)
	if err != nil {
		return ""
	}
	for _, other := range conversation.Actions {
		if other.MessageID != action.MessageID || other.Type != featureartifact.AssistantCloseWorkOrder ||
			other.WorkOrderID == "" {
			continue
		}
		if item, found := vision.ItemOf(plan, other.WorkOrderID); found {
			return item.ID
		}
	}
	return ""
}

func (api *API) applyStartWorkOrder(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	ctx := r.Context()
	stored, err := api.features.GetByID(ctx, projectID, action.WorkOrderID)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	request := &startRunRequest{}
	clarification := false
	request.Steps = &workStepsRequest{Clarification: &clarification}
	if action.Steps != "" {
		plan := action.Steps != "quick"
		reviewer := action.Steps == "full" || action.Steps == "reviewed_plan"
		codeReview := action.Steps == "full"
		request.Steps.DocumentedPlan, request.Steps.Reviewer, request.Steps.CodeReview = &plan, &reviewer, &codeReview
	}
	// The action's agents and models replace the work order's own; a role the
	// action leaves out keeps the work order's. Nothing comes from the
	// project (ADR-027); a reviewer the steps skip is the lead.
	skipReviewer := stored.Steps.SkipReviewer
	if action.Steps != "" {
		skipReviewer = action.Steps != "full" && action.Steps != "reviewed_plan"
	}
	if action.LeadAgent != "" || action.ReviewerAgent != "" {
		lead := orDefault(action.LeadAgent, stored.AgentProviders.LeadAgent)
		request.AgentProviders = &agentProvidersRequest{LeadAgent: &lead}
		if reviewer := orDefault(action.ReviewerAgent, stored.AgentProviders.ReviewerAgent); reviewer != "" && !skipReviewer {
			request.AgentProviders.ReviewerAgent = &reviewer
		}
	}
	if action.LeadModel != "" || action.ReviewerModel != "" {
		lead := orDefault(action.LeadModel, stored.AgentModels.Lead)
		request.AgentModels = &agentModelsRequest{Lead: &lead}
		if reviewer := orDefault(action.ReviewerModel, stored.AgentModels.Reviewer); reviewer != "" && !skipReviewer {
			request.AgentModels.Reviewer = &reviewer
		}
	}
	request.PhaseChoices = action.PhaseChoices()
	if err := api.checkEffortCeiling(ctx, request.PhaseChoices); err != nil {
		if !writeChoiceError(w, err) {
			writeConversationError(w, err)
		}
		return "", false
	}
	if _, ok := api.startFeature(w, r, stored, "assistant-"+action.ID, request); !ok {
		return "", false
	}
	return "Started the work order “" + stored.Title + "”.", true
}

func (api *API) applyChangeModels(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	ctx := r.Context()
	changer, ok := api.realWorkflow.(runModelChanger)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "model_change_unavailable", "changing models needs real agents")
		return "", false
	}
	stored, err := api.features.GetByID(ctx, projectID, action.WorkOrderID)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	runs, err := api.execution.RunsForFeature(ctx, stored.ID)
	if err != nil || len(runs) == 0 {
		writeError(w, http.StatusConflict, "run_not_changeable", "the work order has no run to change")
		return "", false
	}
	latest := runs[0]
	for _, run := range runs[1:] {
		if run.StartedAt.After(latest.StartedAt) {
			latest = run
		}
	}
	if latest.Status.IsTerminal() {
		writeError(w, http.StatusConflict, "run_not_changeable", "the work order's run has ended")
		return "", false
	}
	if refusal := agentChange(latest.AgentProviders, action.LeadAgent, action.ReviewerAgent); refusal != "" {
		writeError(w, http.StatusConflict, "agent_change_unavailable", refusal)
		return "", false
	}
	models := project.AgentModels{Lead: action.LeadModel, Reviewer: action.ReviewerModel}
	if api.modelCatalog != nil {
		selection := latest.AgentModels
		if models.Lead != "" {
			selection.Lead = models.Lead
		}
		if models.Reviewer != "" {
			selection.Reviewer = models.Reviewer
		}
		if err := api.modelCatalog.ValidateSelection(ctx, latest.AgentProviders, selection); err != nil {
			writeModelSelectionError(w, err)
			return "", false
		}
	}
	if _, err := changer.ChangeModels(ctx, latest.ID, models, action.When == "now"); err != nil {
		writeRunModelsError(w, latest.ID, err)
		return "", false
	}
	api.dropPlanModels(ctx, stored.ID, models)
	return fmt.Sprintf("Switched the models of “%s”.", stored.Title), true
}

// agentChange says why change_models cannot do what it names: a started
// run keeps its agents and switches only models within them. Empty when the
// action keeps them.
func agentChange(providers project.AgentProviders, lead, reviewer string) string {
	for _, role := range []struct {
		name, wanted, agent string
		provider            project.AgentProvider
	}{
		{"lead", lead, providers.LeadAgent, providers.Lead},
		{"reviewer", reviewer, providers.ReviewerAgent, providers.Reviewer},
	} {
		if role.wanted == "" || role.wanted == role.agent || role.wanted == string(role.provider) {
			continue
		}
		current := role.agent
		if current == "" {
			current = string(role.provider)
		}
		return fmt.Sprintf("a started work order keeps its agents: its %s is %s, and change_models switches only "+
			"models within them. To use %s instead, close the work order and create its replacement with that agent, "+
			"or keep %s and pick one of its models.", role.name, current, role.wanted, current)
	}
	return ""
}

// premiumModels lists the models an action would run on that need the
// user's explicit approval.
func (api *API) premiumModels(ctx context.Context, projectID string, action conversations.Action) ([]string, error) {
	models := []string{action.LeadModel, action.ReviewerModel, action.LeadPlanModel, action.ReviewerPlanModel}
	if action.Type == featureartifact.AssistantStartWorkOrder {
		stored, err := api.features.GetByID(ctx, projectID, action.WorkOrderID)
		if err != nil {
			return nil, err
		}
		if action.LeadModel == "" {
			models[0] = stored.AgentModels.Lead
		}
		if action.ReviewerModel == "" && !stored.Steps.SkipReviewer {
			models[1] = stored.AgentModels.Reviewer
		}
	}
	premium := make([]string, 0)
	for _, model := range models {
		if api.conversations.RequiresApproval(ctx, model) {
			premium = append(premium, model)
		}
	}
	return premium, nil
}

// applySetUpPreview starts the "Set up preview" flow for the assistant: a
// fix of the app's preview, or its setup when the repository has no compose
// file yet. One that already runs is answered as it is.
func (api *API) applySetUpPreview(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, string, bool) {
	if api.toolchains == nil {
		writePreviewSetupError(w, projectID, errPreviewSetupUnavailable)
		return "", "", false
	}
	started, err := api.setUpPreview(r.Context(), projectID, action.Guidance, nil)
	if err != nil {
		writePreviewSetupError(w, projectID, err)
		return "", "", false
	}
	if started == nil {
		writeError(w, http.StatusConflict, "preview_nothing_to_run", "the project has no code to preview yet")
		return "", "", false
	}
	return fmt.Sprintf("Setting the preview up in “%s” (%s); it merges once Commitarium's check shows the app runs.",
		started.Title, started.ID), started.ID, true
}

// assistantSettings turns an action's steps, agents, models, and tests into
// a work order's settings. The agents and models are the assistant's choice
// (ADR-027): an action names them all, or none for a draft whose agents are
// chosen at Start; nothing is filled from the project.
func (api *API) assistantSettings(
	ctx context.Context, action featureartifact.AssistantAction,
) (feature.SettingsOverrides, error) {
	var overrides feature.SettingsOverrides
	switch action.Steps {
	case "quick":
		overrides.Steps = &project.WorkSteps{SkipPlan: true, SkipReviewer: true}
	case "planned":
		overrides.Steps = &project.WorkSteps{SkipReviewer: true}
	case "reviewed_plan":
		overrides.Steps = &project.WorkSteps{SkipCodeReview: true}
	case "full":
		overrides.Steps = &project.WorkSteps{}
	}
	if action.LeadAgent == "" && action.ReviewerAgent == "" && action.LeadModel == "" && action.ReviewerModel == "" {
		return overrides, nil
	}
	skipReviewer := overrides.Steps != nil && overrides.Steps.SkipReviewer
	if action.LeadAgent == "" || action.LeadModel == "" ||
		(!skipReviewer && (action.ReviewerAgent == "" || action.ReviewerModel == "")) {
		return feature.SettingsOverrides{}, errIncompleteAssistantChoice
	}
	request := &agentProvidersRequest{LeadAgent: &action.LeadAgent}
	models := &agentModelsRequest{Lead: &action.LeadModel}
	if !skipReviewer {
		request.ReviewerAgent, models.Reviewer = &action.ReviewerAgent, &action.ReviewerModel
	}
	fillSkippedReviewer(request, models, skipReviewer)
	providers, err := api.decodeAgentProviders(ctx, request, false)
	if err != nil {
		return feature.SettingsOverrides{}, &choiceError{status: http.StatusBadRequest, code: "agent_not_found",
			message: "the action names an agent that does not exist; use agent IDs exactly as the state lists them"}
	}
	chosen := project.AgentModels{Lead: *models.Lead, Reviewer: *models.Reviewer}
	if err := api.modelOffered(ctx, providers.LeadAgent, providers.Lead, modelcatalog.RoleLead, chosen.Lead); err != nil {
		return feature.SettingsOverrides{}, err
	}
	if !skipReviewer {
		if err := api.modelOffered(ctx, providers.ReviewerAgent, providers.Reviewer, modelcatalog.RoleReviewer, chosen.Reviewer); err != nil {
			return feature.SettingsOverrides{}, err
		}
	}
	overrides.AgentProviders, overrides.AgentModels = &providers, &chosen
	if choices := action.PhaseChoices(); choices != nil {
		if err := api.checkEffortCeiling(ctx, choices); err != nil {
			return feature.SettingsOverrides{}, err
		}
		if err := api.checkPhaseChoices(ctx, providers, chosen, *choices, skipReviewer); err != nil {
			return feature.SettingsOverrides{}, err
		}
		overrides.PhaseChoices = choices
	}
	return overrides, nil
}

var errIncompleteAssistantChoice = &choiceError{status: http.StatusBadRequest, code: "agents_not_chosen",
	message: "name lead_agent and lead_model, and reviewer_agent and reviewer_model when the steps have a reviewer"}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func writeConversationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conversations.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, feature.ErrNotFound),
		errors.Is(err, group.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, conversations.ErrNoAgents):
		writeError(w, http.StatusConflict, "no_agents", err.Error())
	case errors.Is(err, conversations.ErrNotSetUp):
		writeError(w, http.StatusConflict, "assistant_not_set_up", err.Error())
	case errors.Is(err, conversations.ErrBusy):
		writeError(w, http.StatusConflict, "assistant_busy", err.Error())
	case errors.Is(err, conversations.ErrNotPending):
		writeError(w, http.StatusConflict, "action_not_pending", err.Error())
	case errors.Is(err, conversations.ErrNothingToRetry):
		writeError(w, http.StatusConflict, "nothing_to_retry", err.Error())
	case errors.Is(err, conversations.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_assistant_request", err.Error())
	case errors.Is(err, conversations.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", err.Error())
	case errors.Is(err, execution.ErrNotFound):
		writeError(w, http.StatusNotFound, "run_not_found", "run not found")
	default:
		log.Printf("assistant: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func (api *API) applyAddVisionItem(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	if api.visions == nil {
		writeError(w, http.StatusServiceUnavailable, "vision_unavailable", "the vision is unavailable")
		return "", false
	}
	if action.WorkOrderID != "" {
		if _, err := api.features.GetByID(r.Context(), projectID, action.WorkOrderID); err != nil {
			writeConversationError(w, err)
			return "", false
		}
	}
	_, _, err := api.visions.AddItem(r.Context(), projectID, action.Priority, action.Title, action.Description, action.WorkOrderID, "assistant")
	if err != nil {
		writeVisionError(w, projectID, err)
		return "", false
	}
	return fmt.Sprintf("Added \u201c%s\u201d to the vision as P%d.", action.Title, action.Priority), true
}

// actHandler is Mayka's tool during her turn (ONE_MAYKA_PLAN.md, Decision
// 2): one action, applied as a watcher look would, answered with what became
// of it. Only a turn token reaches it (Callers.TurnToken).
func (api *API) actHandler(w http.ResponseWriter, r *http.Request) {
	attemptID, ok := turnAttemptOf(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "this needs a turn's token")
		return
	}
	var action featureartifact.AssistantAction
	if !decodeSingleJSON(w, r, &action) {
		return
	}
	if strings.TrimSpace(string(action.Type)) == "" {
		writeError(w, http.StatusBadRequest, "invalid_action", "the action needs a type")
		return
	}
	result, err := api.conversations.Act(r.Context(), attemptID, action)
	switch {
	case errors.Is(err, conversations.ErrNotHerTurn):
		writeError(w, http.StatusConflict, "not_running_turn", "this turn has ended; list what is left at the end of your turn")
	case errors.Is(err, conversations.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_action", err.Error())
	case err != nil:
		log.Printf("act for attempt %q: %v", attemptID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "the action could not be recorded")
	default:
		writeJSON(w, http.StatusOK, map[string]string{"result": result}, "act")
	}
}

// keepBuildsOn records what a created or started work order builds on in
// its own project, for the Work graph (TECH_TREE_PLAN.md, T1): her
// builds_on, and an After that names work in the same project.
func (api *API) keepBuildsOn(ctx context.Context, action conversations.Action, created string) {
	if api.buildsOn == nil || (action.Type != featureartifact.AssistantCreateWorkOrder &&
		action.Type != featureartifact.AssistantStartWorkOrder) {
		return
	}
	id := created
	if id == "" {
		id = action.WorkOrderID
	}
	entries := slices.Clone(action.BuildsOn)
	if action.After != "" && action.AfterProject == "" && !slices.Contains(entries, action.After) {
		entries = append(entries, action.After)
	}
	if id == "" || len(entries) == 0 {
		return
	}
	if err := api.buildsOn.SetBuildsOn(ctx, id, entries); err != nil {
		log.Printf("keep what work order %q builds on: %v", id, err)
	}
}
