package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/modelguide"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// The coordinator suggests agents and models for new work (ADR-027,
// amended): every client starts its form from the same suggestion, and the
// user or the assistant still chooses. A suggestion is never imposed; Start
// checks whatever is chosen (checkWorkChoice).

// workChoice is a suggested lead and reviewer with their models.
type workChoice struct {
	providers project.AgentProviders
	models    project.AgentModels
	reason    string
}

var errNoAgentAvailable = &choiceError{status: http.StatusConflict, code: "no_agent_available",
	message: "No agent can take this right now. Add or connect one on the Agents page, or wait for a usage limit to reset."}

// modelPreferences are what a model suggestion reads: the models that need
// the user's approval, and the model guide's tiers (nil without a guide).
type modelPreferences struct {
	approval conversations.Settings
	tiers    map[string]modelguide.Tier
}

// modelPreferences reads the assistant's ask-before list and the model
// guide. Both are conveniences: without them the default list applies and
// the catalog's order decides.
func (api *API) modelPreferences(ctx context.Context, catalogs []modelcatalog.Catalog) modelPreferences {
	prefs := modelPreferences{approval: conversations.Settings{AskBefore: conversations.DefaultAskBefore}}
	if api.conversations != nil {
		if settings, err := api.conversations.Settings(ctx); err == nil {
			prefs.approval = conversations.Settings{AskBefore: settings.AskBefore}
		}
	}
	if api.modelGuide != nil {
		offered := make([]string, 0)
		for _, catalog := range catalogs {
			for _, model := range catalog.Models {
				offered = append(offered, model.ID)
			}
		}
		if entries, err := api.modelGuide.Entries(ctx, offered); err == nil {
			prefs.tiers = make(map[string]modelguide.Tier, len(entries))
			for _, entry := range entries {
				prefs.tiers[entry.ID] = entry.Tier
			}
		}
	}
	return prefs
}

// suggestedModel is the model to suggest from a catalog: with the model
// guide's tiers, the first Strong model, else Frontier, else Light (ADR-031);
// without them, or when none is rated so, the first that needs no approval,
// as the provider lists its default first. Empty for an empty catalog.
func (prefs modelPreferences) suggestedModel(models []workerhttp.Model) string {
	premium := prefs.approval.RequiresApproval
	if prefs.tiers != nil {
		for _, tier := range []modelguide.Tier{modelguide.TierStrong, modelguide.TierFrontier, modelguide.TierLight} {
			for _, model := range models {
				if prefs.tiers[model.ID] == tier && !premium(model.ID) {
					return model.ID
				}
			}
		}
	}
	for _, model := range models {
		if !premium(model.ID) {
			return model.ID
		}
	}
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}

func catalogModels(catalogs []modelcatalog.Catalog, provider project.AgentProvider, role modelcatalog.Role) []workerhttp.Model {
	for _, catalog := range catalogs {
		if catalog.Provider == provider && catalog.Role == role {
			return catalog.Models
		}
	}
	return nil
}

// suggestWorkChoice suggests agents and models for new work: agents that
// cannot take work (gone, signed out, or at their usage limit) are left out;
// agents whose workers do not answer are used only when none does; the lead
// is the agent with the most usage left in its tightest limit (an agent with
// no report counts as fresh); the reviewer is the freshest agent of another
// provider, else another agent, else the lead itself. errNoAgentAvailable
// when no agent can take the work.
func (api *API) suggestWorkChoice(ctx context.Context) (workChoice, error) {
	if api.agents == nil {
		return workChoice{}, errNoAgentAvailable
	}
	agents, err := api.agents.List(ctx)
	if err != nil {
		return workChoice{}, err
	}
	var usage []AgentUsage
	if api.agentUsage != nil {
		usage, _ = api.agentUsage.AgentUsage(ctx)
	}
	now := api.clock()
	usageOf := func(id string) (AgentUsage, bool) {
		index := slices.IndexFunc(usage, func(reported AgentUsage) bool { return reported.Agent == id })
		if index < 0 {
			return AgentUsage{}, false
		}
		return usage[index], true
	}
	free := make([]agent.Agent, 0, len(agents))
	for _, candidate := range agents {
		err := api.agentReady(ctx, candidate.ID, usage)
		var refused *choiceError
		switch {
		case errors.As(err, &refused):
			continue
		case err != nil:
			return workChoice{}, err
		}
		free = append(free, candidate)
	}
	answering := slices.DeleteFunc(slices.Clone(free), func(candidate agent.Agent) bool {
		_, ok := usageOf(candidate.ID)
		return !ok
	})
	candidates := free
	if len(answering) > 0 {
		candidates = answering
	}
	if len(candidates) == 0 {
		return workChoice{}, errNoAgentAvailable
	}
	left := func(candidate agent.Agent) float64 {
		reported, _ := usageOf(candidate.ID)
		percent, _ := reported.Remaining(now)
		return percent
	}
	ranked := slices.Clone(candidates)
	slices.SortStableFunc(ranked, func(a, b agent.Agent) int {
		switch left, right := left(a), left(b); {
		case left > right:
			return -1
		case left < right:
			return 1
		}
		return 0
	})
	lead := ranked[0]
	var catalogs []modelcatalog.Catalog
	if api.modelCatalog != nil {
		catalogs = api.modelCatalog.List(ctx)
	}
	// A reviewer whose models are known comes first, when any is.
	reviewers := slices.DeleteFunc(slices.Clone(ranked), func(candidate agent.Agent) bool {
		return len(catalogModels(catalogs, candidate.Provider, modelcatalog.RoleReviewer)) == 0
	})
	if len(reviewers) == 0 {
		reviewers = ranked
	}
	reviewer := lead
	if index := slices.IndexFunc(reviewers, func(candidate agent.Agent) bool { return candidate.Provider != lead.Provider }); index >= 0 {
		reviewer = reviewers[index]
	} else if index := slices.IndexFunc(reviewers, func(candidate agent.Agent) bool { return candidate.ID != lead.ID }); index >= 0 {
		reviewer = reviewers[index]
	}

	prefs := api.modelPreferences(ctx, catalogs)
	return workChoice{
		providers: project.AgentProviders{
			Lead: lead.Provider, Reviewer: reviewer.Provider, LeadAgent: lead.ID, ReviewerAgent: reviewer.ID,
		},
		models: project.AgentModels{
			Lead:     prefs.suggestedModel(catalogModels(catalogs, lead.Provider, modelcatalog.RoleLead)),
			Reviewer: prefs.suggestedModel(catalogModels(catalogs, reviewer.Provider, modelcatalog.RoleReviewer)),
		},
		reason: suggestionReason(lead, reviewer, usageOf, now),
	}, nil
}

// suggestionReason says in plain words why these agents; the percentage
// left only when the lead reported one.
func suggestionReason(lead, reviewer agent.Agent, usageOf func(string) (AgentUsage, bool), now time.Time) string {
	reason := lead.Name + " has the most usage left"
	if reported, ok := usageOf(lead.ID); ok {
		if left, known := reported.Remaining(now); known {
			reason += fmt.Sprintf(" (%d%%)", int(math.Round(left)))
		}
	}
	switch {
	case reviewer.ID == lead.ID:
		return reason + " and reviews its own work, as no other agent is free."
	case reviewer.Provider != lead.Provider:
		return reason + fmt.Sprintf("; %s reviews, from another provider.", reviewer.Name)
	default:
		return reason + fmt.Sprintf("; %s reviews.", reviewer.Name)
	}
}

// runnableSuggestion is a suggestion a session can start on at once: its
// lead has a model. A session never runs its reviewer, so a reviewer without
// a known model gives way to the lead.
func (api *API) runnableSuggestion(ctx context.Context) (workChoice, error) {
	choice, err := api.suggestWorkChoice(ctx)
	if err != nil {
		return workChoice{}, err
	}
	if choice.models.Lead == "" {
		return workChoice{}, &choiceError{status: http.StatusServiceUnavailable, code: "model_catalog_unavailable",
			message: "The agents are still starting. Try again in a moment."}
	}
	if choice.models.Reviewer == "" {
		choice.providers.Reviewer, choice.providers.ReviewerAgent = choice.providers.Lead, choice.providers.LeadAgent
		choice.models.Reviewer = choice.models.Lead
	}
	return choice, nil
}

type workSuggestionResponse struct {
	AgentProviders agentProvidersResponse `json:"agent_providers"`
	AgentModels    agentModelsResponse    `json:"agent_models"`
	Reason         string                 `json:"reason"`
}

// workSuggestionHandler answers the suggested agents and models for new
// work, which a form starts from and the user may change.
func (api *API) workSuggestionHandler(w http.ResponseWriter, r *http.Request) {
	choice, err := api.suggestWorkChoice(r.Context())
	if err != nil {
		if !writeChoiceError(w, err) {
			log.Printf("suggest agents for new work: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, workSuggestionResponse{
		AgentProviders: newAgentProvidersResponse(choice.providers),
		AgentModels:    agentModelsResponse{Lead: choice.models.Lead, Reviewer: choice.models.Reviewer},
		Reason:         choice.reason,
	}, "work suggestion")
}
