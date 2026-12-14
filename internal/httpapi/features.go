package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
)

type createFeatureRequest struct {
	Title          string                  `json:"title"`
	Description    string                  `json:"description"`
	AgentProviders *agentProvidersRequest  `json:"agent_providers"`
	AgentModels    *agentModelsRequest     `json:"agent_models"`
	AutonomyPolicy *project.AutonomyPolicy `json:"autonomy_policy"`
	MergePolicy    *project.MergePolicy    `json:"merge_policy"`
	DialogueLimits *dialogueLimitsRequest  `json:"dialogue_limits"`
	// Kind is "work_order" (the default) or "session" (ADR-019).
	Kind feature.Kind `json:"kind"`
}

type featureResponse struct {
	ID             string                 `json:"id"`
	ProjectID      string                 `json:"project_id"`
	Title          string                 `json:"title"`
	Description    string                 `json:"description"`
	State          feature.State          `json:"state"`
	AcceptedGoal   string                 `json:"accepted_goal,omitempty"`
	GoalAcceptedAt *time.Time             `json:"goal_accepted_at,omitempty"`
	DialogueLimits dialogueLimitsResponse `json:"dialogue_limits"`
	AgentProviders agentProvidersResponse `json:"agent_providers"`
	AgentModels    agentModelsResponse    `json:"agent_models"`
	MergePolicy    project.MergePolicy    `json:"merge_policy"`
	AutonomyPolicy project.AutonomyPolicy `json:"autonomy_policy"`
	Steps          workStepsResponse      `json:"steps"`
	Kind           feature.Kind           `json:"kind"`
	// Background marks a work order Commitarium runs by itself, such as the
	// preview setup.
	Background bool `json:"background,omitempty"`
	// CreatedBy is "user" for a work order the user made by hand, which the
	// assistant never acts on by itself, or "assistant" (ADR-027).
	CreatedBy feature.Creator `json:"created_by"`
	// PreviewCheck marks a work order that merges only once Commitarium's
	// preview check of its commit passed (ADR-028).
	PreviewCheck bool `json:"preview_check,omitempty"`
	// QueuedAfter names the work this one waits for before autopilot starts
	// it, because it needs that work's code or result.
	QueuedAfter string `json:"queued_after,omitempty"`
	// BuildsOn lists the work orders in the same project this one builds on
	// (TECH_TREE_PLAN.md, T1): the Work graph draws it under them.
	BuildsOn []string `json:"builds_on,omitempty"`
	// QueuedProject names the workspace's other project that work is in,
	// and QueuedUntil is "deployed" when it waits for that work to be
	// deployed rather than merged.
	QueuedProject string `json:"queued_project,omitempty"`
	QueuedUntil   string `json:"queued_until,omitempty"`
	// PhaseChoices are its planning models and efforts (ADR-031), on a single
	// work order's response.
	PhaseChoices *project.PhaseChoices `json:"phase_choices,omitempty"`
	// Session reports a session's agent activity in feature lists (ADR-019).
	Session   *sessionActivityResponse `json:"session,omitempty"`
	CreatedAt time.Time                `json:"created_at"`
	UpdatedAt time.Time                `json:"updated_at"`
}

func (api *API) createFeatureHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	request := createFeatureRequest{}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(
			w,
			http.StatusBadRequest,
			"invalid_json",
			"request body must contain valid JSON",
		)
		return
	}

	projectID := r.PathValue("projectID")
	var overrides feature.SettingsOverrides
	if request.DialogueLimits != nil {
		limits, err := decodeDialogueLimits(request.DialogueLimits, false)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_dialogue_limits", "dialogue_limits must include non-negative planning_rounds and implementation_review_rounds; zero means unlimited")
			return
		}
		overrides.DialogueLimits = &limits
	}
	// A work order may be created without agents; they are then chosen at
	// Start (ADR-027). Models name no agent on their own.
	fillSkippedReviewer(request.AgentProviders, request.AgentModels, request.Kind == feature.KindSession)
	if request.AgentModels != nil && request.AgentProviders == nil {
		writeError(w, http.StatusBadRequest, "agents_not_chosen", "agent_models need agent_providers naming the agents that run them")
		return
	}
	if request.AgentProviders != nil {
		providers, err := api.decodeAgentProviders(r.Context(), request.AgentProviders, false)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_agent_providers", "agent_providers must include lead and reviewer set to codex or claude")
			return
		}
		overrides.AgentProviders = &providers
	}
	if request.AgentModels != nil {
		models, err := decodeAgentModels(request.AgentModels, false)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_agent_models", "agent_models must include explicit lead and reviewer model IDs")
			return
		}
		overrides.AgentModels = &models
	}
	overrides.MergePolicy = request.MergePolicy
	overrides.AutonomyPolicy = request.AutonomyPolicy
	overrides.Kind = request.Kind
	if !api.toolchainReady(w, r, projectID) {
		return
	}
	// A session the user opens in one click runs on the suggested agents
	// (ADR-027, amended); the user may switch them in the session.
	if request.Kind == feature.KindSession && overrides.AgentProviders == nil && overrides.AgentModels == nil && api.agents != nil {
		choice, err := api.runnableSuggestion(r.Context())
		if err != nil {
			if !writeChoiceError(w, err) {
				log.Printf("suggest agents for a session of project %q: %v", projectID, err)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
			return
		}
		overrides.AgentProviders, overrides.AgentModels = &choice.providers, &choice.models
	}
	if overrides.AgentProviders != nil && overrides.AgentModels != nil {
		providers, models := *overrides.AgentProviders, *overrides.AgentModels
		err := api.modelOffered(r.Context(), providers.LeadAgent, providers.Lead, modelcatalog.RoleLead, models.Lead)
		if err == nil && request.Kind != feature.KindSession {
			err = api.modelOffered(r.Context(), providers.ReviewerAgent, providers.Reviewer, modelcatalog.RoleReviewer, models.Reviewer)
		}
		if err != nil {
			writeChoiceError(w, err)
			return
		}
	}
	createdFeature, err := api.features.Create(
		r.Context(),
		projectID,
		request.Title,
		request.Description,
		overrides,
	)
	if err != nil {
		switch {
		case errors.Is(err, feature.ErrInvalidKind):
			writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be work_order or session")
		case errors.Is(err, feature.ErrTitleRequired):
			writeError(
				w,
				http.StatusBadRequest,
				"feature_title_required",
				"feature title is required",
			)
		case errors.Is(err, project.ErrNotFound):
			writeError(
				w,
				http.StatusNotFound,
				"project_not_found",
				"project not found",
			)
		case errors.Is(err, project.ErrInvalidAgentProviders):
			writeError(w, http.StatusBadRequest, "invalid_agent_providers", "agent_providers must include lead and reviewer set to codex or claude")
		case errors.Is(err, project.ErrInvalidAgentModels):
			writeError(w, http.StatusBadRequest, "invalid_agent_models", "lead and reviewer models must be explicit model IDs")
		case errors.Is(err, project.ErrInvalidAutonomyPolicy):
			writeError(w, http.StatusBadRequest, "invalid_autonomy_policy", "autonomy_policy must be review_each_phase or run_to_completion")
		case errors.Is(err, project.ErrInvalidMergePolicy):
			writeError(w, http.StatusBadRequest, "invalid_merge_policy", "merge_policy must be require_user_approval or auto_after_gates")
		case errors.Is(err, project.ErrInvalidDialogueLimits):
			writeError(w, http.StatusBadRequest, "invalid_dialogue_limits", "dialogue limits must be non-negative; zero means unlimited")
		default:
			log.Printf(
				"create feature for project %q: %v",
				projectID,
				err,
			)
			writeError(
				w,
				http.StatusInternalServerError,
				"internal_error",
				"internal server error",
			)
		}
		return
	}

	if createdFeature.Kind == feature.KindSession && api.starter != nil {
		// Creating a session starts it (ADR-019): its branch and pull request
		// open and it waits for the user's first message.
		if _, ok := api.startFeature(w, r, createdFeature, "session-"+createdFeature.ID, nil); !ok {
			return
		}
		if started, err := api.features.GetByID(r.Context(), projectID, createdFeature.ID); err == nil {
			createdFeature = started
		}
	}
	// Building everything, the assistant takes over what the user adds.
	api.wakeForUsersWorkOrder(r.Context(), createdFeature)
	response := newFeatureResponse(createdFeature)
	w.Header().Set(
		"Location",
		"/api/v1/projects/"+projectID+"/features/"+createdFeature.ID,
	)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)

	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encode feature response: %v", err)
	}
}

// toolchainReady refuses new work in a project without a stack. It writes
// the error response itself and reports whether to continue.
func (api *API) toolchainReady(w http.ResponseWriter, r *http.Request, projectID string) bool {
	if api.toolchains == nil {
		return true
	}
	manifest, err := api.projectToolchain(r.Context(), projectID)
	if err != nil {
		api.writeToolchainError(w, projectID, "check before work-order creation", err)
		return false
	}
	if manifest.Status != toolchain.StatusConfigured {
		writeError(w, http.StatusConflict, "project_toolchain_required", "choose or detect the project toolchain before creating a work order")
		return false
	}
	return true
}

func (api *API) listFeaturesHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	features, err := api.features.List(r.Context(), projectID)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		}
		log.Printf("list features for project %q: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}

	queued := api.queuedStarts(r.Context(), projectID)
	buildsOn := api.resolvedBuildsOn(r.Context(), projectID, features)
	response := make([]featureResponse, 0, len(features))
	for _, storedFeature := range features {
		item := newFeatureResponse(storedFeature)
		item.queuedFor(queued[storedFeature.ID])
		item.BuildsOn = buildsOn[storedFeature.ID]
		if storedFeature.Kind == feature.KindSession {
			item.Session = api.sessionActivity(r.Context(), storedFeature.ID)
		}
		response = append(response, item)
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encode feature list response: %v", err)
	}
}

func (api *API) getFeatureByIDHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	projectID := r.PathValue("projectID")
	id := r.PathValue("id")

	storedFeature, err := api.features.GetByID(
		r.Context(),
		projectID,
		id,
	)
	if err != nil {
		if errors.Is(err, feature.ErrNotFound) {
			writeError(
				w,
				http.StatusNotFound,
				"feature_not_found",
				"feature not found",
			)
			return
		}

		log.Printf(
			"get feature %q for project %q: %v",
			id,
			projectID,
			err,
		)
		writeError(
			w,
			http.StatusInternalServerError,
			"internal_error",
			"internal server error",
		)
		return
	}

	response := newFeatureResponse(storedFeature)
	response.queuedFor(api.queuedStarts(r.Context(), projectID)[storedFeature.ID])
	if phases, ok := api.features.(interface {
		PhaseChoices(context.Context, string) (project.PhaseChoices, error)
	}); ok {
		if choices, err := phases.PhaseChoices(r.Context(), storedFeature.ID); err == nil && choices != (project.PhaseChoices{}) {
			response.PhaseChoices = &choices
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encode feature response: %v", err)
	}
}

// queuedFor shows what a work order waits for before autopilot starts it.
func (response *featureResponse) queuedFor(wait conversations.Wait) {
	response.QueuedAfter, response.QueuedProject = wait.Title, wait.Project
	if wait.Deployed {
		response.QueuedUntil = featureartifact.AfterDeployed
	}
}

// queuedStarts says what each of a project's work orders waits for before
// autopilot starts it; none when it cannot tell.
func (api *API) queuedStarts(ctx context.Context, projectID string) map[string]conversations.Wait {
	starts, ok := api.conversations.(interface {
		QueuedStarts(ctx context.Context, scope string) (map[string]conversations.Wait, error)
	})
	if !ok {
		return nil
	}
	queued, err := starts.QueuedStarts(ctx, projectID)
	if err != nil {
		log.Printf("queued starts for project %q: %v", projectID, err)
		return nil
	}
	return queued
}

func newFeatureResponse(storedFeature feature.Feature) featureResponse {
	agentProviders, err := storedFeature.AgentProviders.NormalizeChosen()
	if err != nil {
		agentProviders = storedFeature.AgentProviders
	}
	mergePolicy, err := project.NormalizeMergePolicy(storedFeature.MergePolicy)
	if err != nil {
		mergePolicy = storedFeature.MergePolicy
	}
	autonomyPolicy, err := project.NormalizeAutonomyPolicy(storedFeature.AutonomyPolicy)
	if err != nil {
		autonomyPolicy = storedFeature.AutonomyPolicy
	}
	return featureResponse{
		ID:             storedFeature.ID,
		ProjectID:      storedFeature.ProjectID,
		Title:          storedFeature.Title,
		Description:    storedFeature.Description,
		State:          storedFeature.State,
		AcceptedGoal:   storedFeature.AcceptedGoal,
		GoalAcceptedAt: storedFeature.GoalAcceptedAt,
		DialogueLimits: dialogueLimitsResponse{
			PlanningRounds:             storedFeature.DialogueLimits.PlanningRounds,
			ImplementationReviewRounds: storedFeature.DialogueLimits.ImplementationReviewRounds,
		},
		AgentProviders: newAgentProvidersResponse(agentProviders),
		AgentModels:    agentModelsResponse{Lead: storedFeature.AgentModels.Lead, Reviewer: storedFeature.AgentModels.Reviewer},
		MergePolicy:    mergePolicy,
		AutonomyPolicy: autonomyPolicy,
		Steps:          newWorkStepsResponse(storedFeature.Steps),
		Kind:           featureKind(storedFeature.Kind),
		Background:     storedFeature.Background,
		CreatedBy:      featureCreator(storedFeature.CreatedBy),
		PreviewCheck:   storedFeature.PreviewCheck,
		CreatedAt:      storedFeature.CreatedAt,
		UpdatedAt:      storedFeature.UpdatedAt,
	}
}

// featureCreator reports who created a work order; one without a stored
// creator is the user's.
func featureCreator(creator feature.Creator) feature.Creator {
	if creator == feature.CreatedByAssistant {
		return creator
	}
	return feature.CreatedByUser
}

// featureKind reports a work order's kind; one without a stored kind is a work
// order.
func featureKind(kind feature.Kind) feature.Kind {
	if kind == "" {
		return feature.KindWorkOrder
	}
	return kind
}

// sessionActivityResponse is what a session's agent is doing: working on a
// message, or waiting since its last reply.
type sessionActivityResponse struct {
	Working   bool      `json:"working"`
	UpdatedAt time.Time `json:"updated_at"`
}

// sessionActivity reads a session's newest run; nil when it has none or the
// runs cannot be read, which lists show as idle.
func (api *API) sessionActivity(ctx context.Context, featureID string) *sessionActivityResponse {
	if api.execution == nil {
		return nil
	}
	runs, err := api.execution.RunsForFeature(ctx, featureID)
	if err != nil || len(runs) == 0 {
		return nil
	}
	run := execution.NewestRun(runs)
	return &sessionActivityResponse{Working: run.Status == execution.RunStatusRunning, UpdatedAt: run.UpdatedAt}
}

// resolvedBuildsOn answers what each of a project's work orders builds on,
// as work order IDs: an entry names one by its ID or, once applied, by its
// title. An entry that names none, or the work order itself, is left out.
func (api *API) resolvedBuildsOn(ctx context.Context, projectID string, features []feature.Feature) map[string][]string {
	if api.buildsOn == nil {
		return nil
	}
	stored, err := api.buildsOn.BuildsOnByProject(ctx, projectID)
	if err != nil {
		log.Printf("builds_on for project %q: %v", projectID, err)
		return nil
	}
	byID, byTitle := map[string]bool{}, map[string]string{}
	for _, item := range features {
		byID[item.ID] = true
		title := strings.ToLower(strings.TrimSpace(item.Title))
		if _, taken := byTitle[title]; !taken {
			byTitle[title] = item.ID
		}
	}
	resolved := make(map[string][]string, len(stored))
	for id, entries := range stored {
		for _, entry := range entries {
			target := entry
			if !byID[target] {
				target = byTitle[strings.ToLower(strings.TrimSpace(entry))]
			}
			if target == "" || target == id || slices.Contains(resolved[id], target) {
				continue
			}
			resolved[id] = append(resolved[id], target)
		}
	}
	return resolved
}
