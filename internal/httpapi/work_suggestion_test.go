package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/modelguide"
	"github.com/EinarLogiOskars/commitarium/internal/orchestration"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
	"github.com/EinarLogiOskars/commitarium/internal/workorder"
)

// orderedAgents lists its agents in a fixed order, as the agent store does.
type orderedAgents []agent.Agent

func (list orderedAgents) List(context.Context) ([]agent.Agent, error) { return list, nil }

func (list orderedAgents) Get(_ context.Context, id string) (agent.Agent, error) {
	for _, candidate := range list {
		if candidate.ID == id {
			return candidate, nil
		}
	}
	return agent.Agent{}, agent.ErrNotFound
}

func (orderedAgents) Create(context.Context, string, project.AgentProvider) (agent.Agent, error) {
	return agent.Agent{}, nil
}
func (orderedAgents) Rename(context.Context, string, string) (agent.Agent, error) {
	return agent.Agent{}, nil
}
func (orderedAgents) Delete(context.Context, string) error { return nil }

func usedWindow(percent float64, resets time.Time) workerhttp.UsageWindow {
	return workerhttp.UsageWindow{Name: "5h", UsedPercent: &percent, ResetsAt: &resets}
}

var suggestionModels = catalogStub{
	project.AgentProviderClaude: {"claude-fable-5-1", "claude-sonnet-5-5"},
	project.AgentProviderCodex:  {"gpt-6-luna"},
}

func TestTheSuggestionRanksAgentsByUsageLeft(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	later, earlier := now.Add(3*time.Hour), now.Add(-time.Hour)
	full := 100.0
	codex := agent.Agent{ID: "codex", Name: "Codex", Provider: project.AgentProviderCodex}
	claudeMax := agent.Agent{ID: "claude-max", Name: "Claude Max", Provider: project.AgentProviderClaude}
	claudeWork := agent.Agent{ID: "claude-work", Name: "Claude Work", Provider: project.AgentProviderClaude}
	for name, test := range map[string]struct {
		agents       orderedAgents
		usage        stubAgentUsage
		limits       []execution.LimitWait
		logins       map[string][]string
		lead, review string
		models       project.AgentModels
		refused      bool
	}{
		"the freshest leads, another provider reviews, premium models come last": {
			agents: orderedAgents{codex, claudeMax, claudeWork},
			usage: stubAgentUsage{
				{Agent: "codex", Windows: []workerhttp.UsageWindow{usedWindow(80, later)}},
				{Agent: "claude-max", Windows: []workerhttp.UsageWindow{usedWindow(20, later)}},
				{Agent: "claude-work", Windows: []workerhttp.UsageWindow{usedWindow(50, later)}},
			},
			lead: "claude-max", review: "codex",
			models: project.AgentModels{Lead: "claude-sonnet-5-5", Reviewer: "gpt-6-luna"},
		},
		"agents at their limit drop out and agents that answer come first": {
			agents: orderedAgents{codex, claudeMax, {ID: "gone-quiet", Name: "Quiet", Provider: project.AgentProviderCodex}},
			usage: stubAgentUsage{
				{Agent: "codex", Windows: []workerhttp.UsageWindow{{Name: "weekly", Limited: true, ResetsAt: &later}}},
				{Agent: "claude-max"},
			},
			lead: "claude-max", review: "claude-max",
		},
		"a run waiting on a limit drops the agent": {
			agents: orderedAgents{codex, claudeMax},
			usage:  stubAgentUsage{{Agent: "codex"}, {Agent: "claude-max"}},
			limits: []execution.LimitWait{{AgentID: "codex", ResetsAt: &later}},
			lead:   "claude-max", review: "claude-max",
		},
		"a signed-out agent drops out": {
			agents: orderedAgents{codex, claudeMax},
			usage:  stubAgentUsage{{Agent: "codex"}, {Agent: "claude-max"}},
			logins: map[string][]string{"codex": {"run_1"}},
			lead:   "claude-max", review: "claude-max",
		},
		"a limit whose reset passed counts as fresh": {
			agents: orderedAgents{claudeMax, codex},
			usage: stubAgentUsage{
				{Agent: "claude-max", Windows: []workerhttp.UsageWindow{usedWindow(30, later)}},
				{Agent: "codex", Windows: []workerhttp.UsageWindow{
					{Name: "5h", UsedPercent: &full, ResetsAt: &earlier, Limited: true}, usedWindow(10, later)}},
			},
			lead: "codex", review: "claude-max",
		},
		"workers that do not answer still get work when none does": {
			agents: orderedAgents{codex, claudeMax},
			lead:   "codex", review: "claude-max",
		},
		"one provider: another agent reviews": {
			agents: orderedAgents{claudeMax, claudeWork},
			usage: stubAgentUsage{
				{Agent: "claude-max", Windows: []workerhttp.UsageWindow{usedWindow(60, later)}},
				{Agent: "claude-work", Windows: []workerhttp.UsageWindow{usedWindow(10, later)}},
			},
			lead: "claude-work", review: "claude-max",
		},
		"one agent plays both roles": {
			agents: orderedAgents{codex},
			lead:   "codex", review: "codex",
		},
		"no agents": {refused: true},
		"every agent at its limit": {
			agents:  orderedAgents{codex},
			usage:   stubAgentUsage{{Agent: "codex", Windows: []workerhttp.UsageWindow{usedWindow(100, later)}}},
			refused: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := &API{
				agents: test.agents, agentUsage: test.usage, modelCatalog: suggestionModels,
				execution: &waitingExecutions{recordingExecutionService: &recordingExecutionService{},
					loginWaits: test.logins, limitWaits: test.limits},
				now: func() time.Time { return now },
			}
			choice, err := api.suggestWorkChoice(t.Context())
			if test.refused {
				if err != errNoAgentAvailable {
					t.Fatalf("suggested %+v, %v; want no_agent_available", choice, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if choice.providers.LeadAgent != test.lead || choice.providers.ReviewerAgent != test.review {
				t.Fatalf("lead %q reviewer %q; want %q and %q", choice.providers.LeadAgent, choice.providers.ReviewerAgent, test.lead, test.review)
			}
			if test.models != (project.AgentModels{}) && choice.models != test.models {
				t.Fatalf("models %+v; want %+v", choice.models, test.models)
			}
			if choice.reason == "" {
				t.Fatal("the suggestion gives no reason")
			}
		})
	}
}

func TestTheSuggestedModelFollowsTheGuideOutsideAskBefore(t *testing.T) {
	guide, err := modelguide.NewService(&modelGuideMemory{overrides: map[string]modelguide.Override{}})
	if err != nil {
		t.Fatal(err)
	}
	for id, tier := range map[string]modelguide.Tier{
		"test-astra-1": modelguide.TierStrong, "test-old-sol": modelguide.TierAvoid,
		"test-sol-2": modelguide.TierStrong, "test-luna": modelguide.TierLight, "test-nova": modelguide.TierFrontier,
	} {
		if _, err := guide.SetTier(t.Context(), id, tier); err != nil {
			t.Fatal(err)
		}
	}
	models := func(ids ...string) []workerhttp.Model {
		listed := make([]workerhttp.Model, 0, len(ids))
		for _, id := range ids {
			listed = append(listed, workerhttp.Model{ID: id})
		}
		return listed
	}
	withGuide := (&API{modelGuide: guide}).modelPreferences(t.Context(), nil)
	without := (&API{}).modelPreferences(t.Context(), nil)
	for name, test := range map[string]struct {
		prefs  modelPreferences
		models []workerhttp.Model
		want   string
	}{
		"strong first, never one that needs approval": {withGuide, models("test-astra-1", "test-old-sol", "test-sol-2", "test-luna"), "test-sol-2"},
		"then frontier":                          {withGuide, models("test-old-sol", "test-luna", "test-nova"), "test-nova"},
		"then light":                             {withGuide, models("test-astra-1", "test-old-sol", "test-luna"), "test-luna"},
		"none rated: the first without approval": {withGuide, models("test-fable-x", "test-unrated"), "test-unrated"},
		"without a guide, the catalog's order":   {without, models("test-fable-x", "test-old-sol", "test-sol-2"), "test-old-sol"},
		"all need approval: the first":           {without, models("test-fable-x", "test-astra-y"), "test-fable-x"},
		"an empty catalog":                       {without, nil, ""},
	} {
		if got := test.prefs.suggestedModel(test.models); got != test.want {
			t.Errorf("%s: suggested %q, want %q", name, got, test.want)
		}
	}
}

func TestTheSuggestionRouteAndTheModelsSuggestedModel(t *testing.T) {
	agents := orderedAgents{{ID: "claude", Name: "Claude", Provider: project.AgentProviderClaude}}
	handler := newAPI(nil, nil, nil, nil, nil, nil, nil, nil, nil, suggestionModels, agents)
	call := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}
	suggested := call("/api/v1/work-choice/suggestion")
	var body workSuggestionResponse
	if suggested.Code != http.StatusOK || json.Unmarshal(suggested.Body.Bytes(), &body) != nil ||
		body.AgentProviders.LeadAgent != "claude" || body.AgentModels.Lead != "claude-sonnet-5-5" || body.Reason == "" {
		t.Fatalf("suggestion = %d %s", suggested.Code, suggested.Body)
	}
	listed := call("/api/v1/models")
	var catalogs modelCatalogResponse
	if listed.Code != http.StatusOK || json.Unmarshal(listed.Body.Bytes(), &catalogs) != nil {
		t.Fatalf("models = %d %s", listed.Code, listed.Body)
	}
	for _, catalog := range catalogs.Catalogs {
		want := map[project.AgentProvider]string{project.AgentProviderClaude: "claude-sonnet-5-5", project.AgentProviderCodex: "gpt-6-luna"}[catalog.Provider]
		if catalog.SuggestedModel != want {
			t.Fatalf("%s %s suggests %q, want %q", catalog.Provider, catalog.Role, catalog.SuggestedModel, want)
		}
	}

	empty := newAPI(nil, nil, nil, nil, nil, nil, nil, nil, nil, suggestionModels, orderedAgents{})
	recorder := httptest.NewRecorder()
	empty.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/work-choice/suggestion", nil))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "no_agent_available") {
		t.Fatalf("no agents = %d %s", recorder.Code, recorder.Body)
	}
}

// fixSessionWorld is what a preview fix session touches: sessions it
// creates, runs it starts, messages it sends, and sessions it removes.
type fixSessionWorld struct {
	*recordingExecutionService
	created  int
	sessions map[string]feature.Feature
	runs     map[string]execution.Run
	sent     []worker.Command
	sendErr  error
	removed  []string
}

func (world *fixSessionWorld) Create(_ context.Context, projectID, title, description string, overrides feature.SettingsOverrides) (feature.Feature, error) {
	world.created++
	created := feature.Feature{
		ID: "fea_fix_" + string(rune('0'+world.created)), ProjectID: projectID, Kind: overrides.Kind,
		State: feature.StateReady, AgentProviders: *overrides.AgentProviders, AgentModels: *overrides.AgentModels,
	}
	world.sessions[created.ID] = created
	return created, nil
}

func (world *fixSessionWorld) GetByID(_ context.Context, _ string, id string) (feature.Feature, error) {
	if stored, ok := world.sessions[id]; ok {
		return stored, nil
	}
	return feature.Feature{}, feature.ErrNotFound
}

func (world *fixSessionWorld) List(context.Context, string) ([]feature.Feature, error) {
	return nil, nil
}

func (world *fixSessionWorld) GetRun(_ context.Context, id string) (execution.Run, error) {
	if run, ok := world.runs[id]; ok {
		return run, nil
	}
	return execution.Run{}, execution.ErrNotFound
}

func (world *fixSessionWorld) Start(_ context.Context, runID, _, featureID, _ string, _ project.DialogueLimits,
	providers project.AgentProviders, _ project.MergePolicy, _ ...project.AutonomyPolicy,
) (execution.Run, bool, error) {
	run := execution.Run{ID: runID, FeatureID: featureID, Status: execution.RunStatusWaitingForUser, AgentProviders: providers}
	world.runs[runID] = run
	return run, true, nil
}

func (world *fixSessionWorld) StartWithModels(ctx context.Context, runID, projectID, featureID, goal string, limits project.DialogueLimits,
	providers project.AgentProviders, _ project.AgentModels, merge project.MergePolicy, autonomy ...project.AutonomyPolicy,
) (execution.Run, bool, error) {
	return world.Start(ctx, runID, projectID, featureID, goal, limits, providers, merge, autonomy...)
}

func (world *fixSessionWorld) Delete(context.Context, string, string) (workorder.Result, error) {
	return workorder.Result{}, nil
}

func (world *fixSessionWorld) ForceDelete(_ context.Context, _, featureID, _ string) (workorder.Result, error) {
	world.removed = append(world.removed, featureID)
	delete(world.sessions, featureID)
	for id, run := range world.runs {
		if run.FeatureID == featureID {
			delete(world.runs, id)
		}
	}
	return workorder.Result{Deleted: true}, nil
}

type fixSessionMessenger struct {
	*planningStarterStub
	world *fixSessionWorld
}

func (messenger fixSessionMessenger) SendSessionMessage(_ context.Context, runID string, command worker.Command) (execution.Run, error) {
	if messenger.world.sendErr != nil {
		return execution.Run{}, messenger.world.sendErr
	}
	messenger.world.sent = append(messenger.world.sent, command)
	return messenger.world.runs[runID], nil
}

func TestAPreviewFixSessionOpensOnceWithTheCoordinatorsRules(t *testing.T) {
	world := &fixSessionWorld{
		recordingExecutionService: &recordingExecutionService{},
		sessions:                  map[string]feature.Feature{}, runs: map[string]execution.Run{},
	}
	api := &API{
		agents: orderedAgents{{ID: "claude", Name: "Claude", Provider: project.AgentProviderClaude}}, modelCatalog: suggestionModels,
		features: world, execution: world, starter: world, featureDeletion: world,
		realWorkflow: fixSessionMessenger{planningStarterStub: &planningStarterStub{}, world: world},
	}
	open := func(key, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_test/preview-fix-session", strings.NewReader(body))
		request.SetPathValue("id", "prj_test")
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		recorder := httptest.NewRecorder()
		api.previewFixSessionHandler(recorder, request)
		return recorder
	}
	failure := `{"error":"port 5173 is taken","commit_id":"ABC1234"}`

	if recorder := open("", failure); recorder.Code != http.StatusBadRequest {
		t.Fatalf("no key = %d", recorder.Code)
	}
	first := open("fix-1", failure)
	var body previewFixSessionResponse
	if first.Code != http.StatusCreated || json.Unmarshal(first.Body.Bytes(), &body) != nil || body.FeatureID == "" {
		t.Fatalf("open = %d %s", first.Code, first.Body)
	}
	session := world.sessions[body.FeatureID]
	if session.Kind != feature.KindSession || session.AgentProviders.LeadAgent != "claude" || session.AgentModels.Lead != "claude-sonnet-5-5" {
		t.Fatalf("session %+v", session)
	}
	if len(world.sent) != 1 || !strings.Contains(world.sent[0].Message, previewRules) ||
		!strings.Contains(world.sent[0].Message, "port 5173 is taken") || !strings.Contains(world.sent[0].Message, "commit abc1234") {
		t.Fatalf("first message %+v", world.sent)
	}

	// A retry answers the same session and sends nothing new.
	again := open("fix-1", failure)
	var retried previewFixSessionResponse
	if again.Code != http.StatusOK || json.Unmarshal(again.Body.Bytes(), &retried) != nil ||
		retried.FeatureID != body.FeatureID || world.created != 1 || world.sent[len(world.sent)-1] != world.sent[0] {
		t.Fatalf("retry = %d %s, created %d", again.Code, again.Body, world.created)
	}

	// A first message that fails leaves no empty session behind.
	world.sendErr = orchestration.ErrCommandNotAllowed
	failed := open("fix-2", failure)
	if failed.Code != http.StatusConflict || !strings.Contains(failed.Body.String(), "session_not_waiting") ||
		len(world.removed) != 1 || len(world.sessions) != 1 {
		t.Fatalf("failed send = %d %s, removed %v, sessions %d", failed.Code, failed.Body, world.removed, len(world.sessions))
	}
	if gone := open("fix-2", failure); gone.Code == http.StatusCreated || gone.Code == http.StatusOK {
		t.Fatalf("a retry after the cleanup = %d %s", gone.Code, gone.Body)
	}

	// No agent: refused in plain words, and nothing is created.
	world.sendErr = nil
	api.agents = orderedAgents{}
	none := open("fix-3", failure)
	if none.Code != http.StatusConflict || !strings.Contains(none.Body.String(), "no_agent_available") || world.created != 3 {
		t.Fatalf("no agents = %d %s, created %d", none.Code, none.Body, world.created)
	}
}

func TestASessionWithoutAgentsRunsOnTheSuggestion(t *testing.T) {
	service := &recordingFeatureService{createResult: feature.Feature{
		ID: "fea_session", ProjectID: "prj_test", State: feature.StateDraft, Kind: feature.KindSession,
	}}
	create := func(agents orderedAgents) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_test/features", strings.NewReader(`{"kind":"session"}`))
		recorder := httptest.NewRecorder()
		newAPI(nil, service, nil, nil, nil, nil, nil, nil, nil, suggestionModels, agents).ServeHTTP(recorder, request)
		return recorder
	}
	if recorder := create(orderedAgents{{ID: "codex", Name: "Codex", Provider: project.AgentProviderCodex}}); recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	if providers := service.receivedOverrides.AgentProviders; providers == nil || providers.LeadAgent != "codex" ||
		service.receivedOverrides.AgentModels == nil || service.receivedOverrides.AgentModels.Lead != "gpt-6-luna" {
		t.Fatalf("the session was not given the suggestion: %+v", service.receivedOverrides)
	}
	calls := service.createCalls
	if recorder := create(orderedAgents{}); recorder.Code != http.StatusConflict ||
		!strings.Contains(recorder.Body.String(), "no_agent_available") || service.createCalls != calls {
		t.Fatalf("no agents = %d %s", recorder.Code, recorder.Body)
	}
}

func TestASessionDoesNotWaitOnAReviewerWithoutModels(t *testing.T) {
	agents := orderedAgents{
		{ID: "claude", Name: "Claude", Provider: project.AgentProviderClaude},
		{ID: "codex", Name: "Codex", Provider: project.AgentProviderCodex},
	}
	// Codex's models are not known yet; Claude's are.
	api := &API{agents: agents, modelCatalog: catalogStub{project.AgentProviderClaude: {"claude-sonnet-5-5"}}}
	choice, err := api.runnableSuggestion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if choice.providers.ReviewerAgent != "claude" || choice.models.Reviewer != "claude-sonnet-5-5" {
		t.Fatalf("reviewer %q on %q; want the lead", choice.providers.ReviewerAgent, choice.models.Reviewer)
	}
	if strings.Contains(choice.reason, "%") {
		t.Fatalf("the reason claims a percentage without a report: %q", choice.reason)
	}
	api.modelCatalog = catalogStub{}
	if _, err := api.runnableSuggestion(t.Context()); err == nil || !strings.Contains(err.Error(), "still starting") {
		t.Fatalf("no models: %v", err)
	}
}

func TestPreviewFixLocksArePerKey(t *testing.T) {
	var locks keyedLocks
	release := locks.lock("a")
	done := make(chan struct{})
	go func() {
		locks.lock("b")()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("another key waited on the first")
	}
	waited := make(chan struct{})
	go func() {
		locks.lock("a")()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("the same key did not wait")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	<-waited
	locks.mu.Lock()
	left := len(locks.locks)
	locks.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d locks left behind", left)
	}
}
