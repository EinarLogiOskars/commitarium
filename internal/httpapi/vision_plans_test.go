package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// planningVisions keeps a project's plans in memory and records how they
// are written, built and deleted.
type planningVisions struct {
	VisionService
	// goals are the goals new projects began with.
	goals   []string
	drafts  []vision.PlanDraft
	plans   []vision.PlanRecord
	built   []string
	deleted []string
	// described are the descriptions a new app's vision is written from.
	described []string
	// fail fails writing a vision or beginning one while set.
	fail error
}

func (stub *planningVisions) Start(_ context.Context, _, _, _ string, _ vision.Mode, message, _ string) (vision.Session, bool, error) {
	if stub.fail != nil {
		return vision.Session{}, false, stub.fail
	}
	stub.described = append(stub.described, message)
	return vision.Session{ID: "vis_1"}, true, nil
}

func (stub *planningVisions) Get(_ context.Context, projectID string) (vision.Vision, error) {
	if len(stub.goals) == 0 {
		return vision.Vision{}, vision.ErrNotFound
	}
	return vision.Vision{ProjectID: projectID, Plan: featureartifact.VisionPlan{Statement: stub.goals[0]},
		Plans: append([]vision.PlanRecord{}, stub.plans...)}, nil
}

func (stub *planningVisions) Begin(_ context.Context, projectID, goal string) (vision.Vision, bool, error) {
	if stub.fail != nil {
		return vision.Vision{}, false, stub.fail
	}
	stub.goals = append(stub.goals, goal)
	return vision.Vision{ProjectID: projectID, Plan: featureartifact.VisionPlan{Statement: stub.goals[0]}}, len(stub.goals) == 1, nil
}

func (stub *planningVisions) Kept(context.Context, string) (vision.Kept, error) {
	return vision.Kept{Plans: append([]vision.PlanRecord{}, stub.plans...), Research: []vision.ResearchNote{}}, nil
}

func (stub *planningVisions) WritePlan(_ context.Context, _ string, draft vision.PlanDraft) (vision.PlanRecord, error) {
	stub.drafts = append(stub.drafts, draft)
	for index := range stub.plans {
		if stub.plans[index].ID == draft.ID {
			stub.plans[index].Title = draft.Title
			return stub.plans[index], nil
		}
	}
	if draft.ID != "" {
		return vision.PlanRecord{}, vision.ErrPlanNotFound
	}
	plan := vision.PlanRecord{ID: "plan-new", Title: draft.Title, Status: vision.PlanNotStarted}
	stub.plans = append(stub.plans, plan)
	return plan, nil
}

func (stub *planningVisions) BuildPlan(_ context.Context, projectID, planID string, _ func(string) bool) (vision.Vision, error) {
	for index := range stub.plans {
		if stub.plans[index].ID != planID {
			continue
		}
		if stub.plans[index].Built() {
			return vision.Vision{}, vision.ErrPlanBuilt
		}
		stub.plans[index].Status = vision.PlanBuilt
		// The vision items its slices became.
		stub.plans[index].Slices = []string{planID + "-read", planID + "-write"}
		stub.built = append(stub.built, planID)
		return vision.Vision{ProjectID: projectID, Plans: stub.plans}, nil
	}
	return vision.Vision{}, vision.ErrPlanNotFound
}

func (stub *planningVisions) DeletePlan(_ context.Context, _, planID string) error {
	for index := range stub.plans {
		if stub.plans[index].ID == planID {
			stub.plans = append(stub.plans[:index], stub.plans[index+1:]...)
			stub.deleted = append(stub.deleted, planID)
			return nil
		}
	}
	return vision.ErrPlanNotFound
}

// launchingConversations records the launches started.
type launchingConversations struct {
	*plannedConversations
	launched []string
}

func (stub *launchingConversations) StartLaunch(_ context.Context, scope string) (conversations.Conversation, error) {
	stub.launched = append(stub.launched, scope)
	return conversations.Conversation{Scope: scope}, nil
}

func planningStub(action featureartifact.AssistantAction) *launchingConversations {
	return &launchingConversations{plannedConversations: &plannedConversations{briefConversations: &briefConversations{
		conversationStub: &conversationStub{
			settings: conversations.Settings{Agent: "claude", Model: "claude-sonnet-5-5"},
			action:   conversations.Action{ID: "act_1", Status: conversations.ActionProposed, AssistantAction: action},
		}, notes: map[string]string{}}, woken: map[string]string{}}}
}

// planServer is the API over a project's plans, with what approving a card
// does to them.
type planServer struct {
	handler http.Handler
	stub    *launchingConversations
	visions *planningVisions
	// projects records what building a plan changes on the project.
	projects *recordingProjectService
}

func newPlanServer(action featureartifact.AssistantAction, features *recordingFeatureService) planServer {
	server := planServer{stub: planningStub(action), visions: &planningVisions{}}
	server.projects = &recordingProjectService{getByIDResult: project.Project{ID: "prj_shop", Name: "Shop sync"}}
	server.handler = NewWithWorkspaceRealWorkflowDeletionAndModels(server.projects, features,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, server.stub, testAgents(), server.visions)
	return server
}

func (server planServer) call(method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder
}

// approve presses the card, which holds action.
func (server planServer) approve(t *testing.T, action featureartifact.AssistantAction) {
	t.Helper()
	server.stub.action.AssistantAction, server.stub.action.Status = action, conversations.ActionProposed
	server.stub.settled, server.stub.resolvedCreated = false, conversations.Created{}
	if recorder := server.call(http.MethodPost, "/api/v1/assistant/conversations/prj_shop/actions/act_1/approve", `{}`); recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
}

// Her update_plan writes a plan through the plans route, a new one or by
// its ID the revision of one; build_plan builds the plan it names and hands
// its slices to Mayka as a goal, with no mode set on the project (ADR-044).
// Many plans may wait, and building one leaves the others.
func TestPlansAreWrittenAndBuiltThroughTheAssistant(t *testing.T) {
	write := featureartifact.AssistantAction{
		Type: featureartifact.AssistantUpdatePlan, Reason: "The user asked for a plan", Title: "Stock sync",
		Description: "Keep stock in step.", PlanDocument: "# Stock sync\n\n- [ ] 1. Read stock",
		PlanItems: []featureartifact.PlanItem{{Priority: 0, Title: "Read stock"}},
		Decisions: []string{"Sync nightly"}, PlanUses: []string{"Shopify's stock API"},
		StackPresets: []string{"go"}, Frameworks: "Go with SQLite",
	}
	server := newPlanServer(write, &recordingFeatureService{})
	server.approve(t, write)
	draft := server.visions.drafts[0]
	if draft.ID != "" || draft.Title != "Stock sync" || draft.Goal != "Keep stock in step." || len(draft.Items) != 1 ||
		!strings.Contains(draft.Document, "Read stock") || strings.Join(draft.Decisions, "|") != "Sync nightly" ||
		strings.Join(draft.Uses, "|") != "Shopify's stock API" || draft.Stack == nil || draft.Stack.Frameworks != "Go with SQLite" {
		t.Fatalf("draft = %+v", draft)
	}
	// The card learns the new plan's ID, for the offer to build it.
	if server.stub.resolvedResult != "Wrote the plan “Stock sync”." || server.stub.resolvedCreated.PlanID != "plan-new" {
		t.Fatalf("resolved = %q %+v", server.stub.resolvedResult, server.stub.resolvedCreated)
	}
	write.PlanID, write.Title = "plan-new", "Stock sync, nightly"
	server.approve(t, write)
	if len(server.visions.plans) != 1 || server.visions.drafts[1].ID != "plan-new" ||
		server.stub.resolvedResult != "Revised the plan “Stock sync, nightly”." {
		t.Fatalf("plans = %+v, resolved = %q", server.visions.plans, server.stub.resolvedResult)
	}

	// A card that names no plan builds none, even where only one waits:
	// it would not be the plan the card was offered for.
	build := featureartifact.AssistantAction{Type: featureartifact.AssistantBuildPlan, Reason: "The user said go"}
	server.stub.action.AssistantAction, server.stub.action.Status = build, conversations.ActionProposed
	if recorder := server.call(http.MethodPost, "/api/v1/assistant/conversations/prj_shop/actions/act_1/approve", `{}`); recorder.Code != http.StatusConflict ||
		len(server.visions.built) != 0 {
		t.Fatalf("a card naming no plan: status %d, built %v: %s", recorder.Code, server.visions.built, recorder.Body.String())
	}
	server.visions.plans = append(server.visions.plans, vision.PlanRecord{ID: "plan-other", Title: "Digest", Status: vision.PlanNotStarted})
	build.PlanID = "plan-new"
	server.approve(t, build)
	if strings.Join(server.visions.built, ",") != "plan-new" ||
		strings.Join(server.stub.launched, ",") != "prj_shop" || server.visions.plans[1].Built() ||
		server.stub.resolvedResult != "Building the plan “Stock sync, nightly”. Mayka sets the project up and builds it." {
		t.Fatalf("built=%v launched=%v result=%q", server.visions.built, server.stub.launched, server.stub.resolvedResult)
	}
	// The plan's slices, and only they, are handed to her as a goal named
	// for the plan; the project's own policies stay as they were.
	if server.stub.handedScope != "prj_shop" || server.stub.handedTitle != "Stock sync, nightly" ||
		strings.Join(server.stub.handedItems, ",") != "plan-new-read,plan-new-write" {
		t.Fatalf("handed %q in %q: %v", server.stub.handedTitle, server.stub.handedScope, server.stub.handedItems)
	}
	if server.projects.receivedMergePolicy != "" || server.projects.receivedAutonomyPolicy != "" {
		t.Fatalf("building the plan set the project's policies: merge %q, autonomy %q",
			server.projects.receivedMergePolicy, server.projects.receivedAutonomyPolicy)
	}
	// Pressed again, or for a plan the user deleted, the card settles.
	server.approve(t, build)
	if len(server.visions.built) != 1 || !server.stub.settled || server.stub.resolvedResult != conversations.AlreadyBuilt {
		t.Fatalf("a built plan's card: built=%v settled=%v %q", server.visions.built, server.stub.settled, server.stub.resolvedResult)
	}
	build.PlanID = "plan-gone"
	server.approve(t, build)
	if !server.stub.settled || server.stub.resolvedResult != conversations.PlanGone {
		t.Fatalf("a deleted plan's card: settled=%v %q", server.stub.settled, server.stub.resolvedResult)
	}

	// A card from when plans were opened in a chat does nothing.
	server.approve(t, featureartifact.AssistantAction{Type: featureartifact.AssistantStartPlanning, Reason: "Several screens"})
	if !server.stub.settled || !strings.Contains(server.stub.resolvedResult, "Plans are no longer opened") || len(server.visions.drafts) != 2 {
		t.Fatalf("an old start_planning card: settled=%v %q", server.stub.settled, server.stub.resolvedResult)
	}
}

// The plans routes list what the project keeps, with each plan's status and
// whether work merged since it was written; build a plan for the user's own
// project flow without touching how the project works; and delete one that
// is not built.
func TestThePlansRoutes(t *testing.T) {
	written := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	features := &recordingFeatureService{listResult: []feature.Feature{
		{ID: "fea_1", State: feature.StateCompleted, UpdatedAt: written.Add(24 * time.Hour)},
	}}
	server := newPlanServer(featureartifact.AssistantAction{}, features)
	server.visions.goals = []string{"Keep stock in step."}
	server.visions.plans = []vision.PlanRecord{
		{ID: "plan-old", Title: "Sharing", Status: vision.PlanNotStarted, UpdatedAt: written},
		{ID: "plan-late", Title: "Digest", Status: vision.PlanNotStarted, UpdatedAt: written.Add(48 * time.Hour)},
	}
	for _, path := range []string{"/api/v1/projects/prj_shop/vision/plans", "/api/v1/projects/prj_shop/vision"} {
		body := server.call(http.MethodGet, path, ``).Body.String()
		old, later := strings.Index(body, `"plan-old"`), strings.Index(body, `"plan-late"`)
		if old < 0 || later < old || !strings.Contains(body[old:later], `"status":"not_started","stale":true`) ||
			!strings.Contains(body[later:], `"status":"not_started","stale":false`) {
			t.Fatalf("%s: %s", path, body)
		}
	}

	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans",
		`{"title":"Export","goal":"A CSV.","document":"# Export","items":[{"priority":0,"title":"Export a CSV","description":""}],"decisions":[],"open_questions":[],"uses":[]}`); recorder.Code != http.StatusCreated || !strings.Contains(recorder.Body.String(), `"id":"plan-new"`) {
		t.Fatalf("write: status %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := server.call(http.MethodPut, "/api/v1/projects/prj_shop/vision/plans/plan-nope", `{"title":"x"}`); recorder.Code != http.StatusNotFound {
		t.Fatalf("revising a plan that is not there: status %d: %s", recorder.Code, recorder.Body.String())
	}

	// Building it themselves, the user hands Mayka nothing and nothing is
	// launched.
	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans/plan-old/build", `{"autopilot":false}`); recorder.Code != http.StatusOK ||
		strings.Join(server.visions.built, ",") != "plan-old" || server.stub.handedScope != "" || len(server.stub.launched) != 0 {
		t.Fatalf("build: status %d, built=%v handed=%q launched=%v", recorder.Code, server.visions.built, server.stub.handedScope,
			server.stub.launched)
	}
	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans/plan-old/build", `{}`); recorder.Code != http.StatusConflict ||
		!strings.Contains(recorder.Body.String(), "plan_built") {
		t.Fatalf("building it twice: status %d: %s", recorder.Code, recorder.Body.String())
	}

	// Build it with autopilot hands her the plan's slices as a goal and
	// launches the project; it sets no mode on it (the assistant-mode route
	// is gone, so calling it would fail the build).
	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans/plan-new/build", `{"autopilot":true}`); recorder.Code != http.StatusOK ||
		server.stub.handedScope != "prj_shop" || server.stub.handedTitle != "Export" ||
		strings.Join(server.stub.handedItems, ",") != "plan-new-read,plan-new-write" ||
		strings.Join(server.stub.launched, ",") != "prj_shop" ||
		server.projects.receivedMergePolicy != "" || server.projects.receivedAutonomyPolicy != "" {
		t.Fatalf("build with autopilot: status %d: %s; handed %q %v in %q, launched %v, merge %q", recorder.Code, recorder.Body.String(),
			server.stub.handedTitle, server.stub.handedItems, server.stub.handedScope, server.stub.launched,
			server.projects.receivedMergePolicy)
	}
	// A plan with nothing left to build hands her nothing, and is still
	// launched; another failure to hand it over stops before the launch.
	server.visions.plans = append(server.visions.plans,
		vision.PlanRecord{ID: "plan-done", Title: "Done already", Status: vision.PlanNotStarted},
		vision.PlanRecord{ID: "plan-fail", Title: "Fails", Status: vision.PlanNotStarted})
	server.stub.handErr, server.stub.launched = conversations.ErrNothingLeft, nil
	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans/plan-done/build", `{"autopilot":true}`); recorder.Code != http.StatusOK ||
		strings.Join(server.stub.launched, ",") != "prj_shop" {
		t.Fatalf("a plan with nothing left: status %d: %s (launched %v)", recorder.Code, recorder.Body.String(), server.stub.launched)
	}
	server.stub.handErr, server.stub.launched = conversations.ErrUnavailable, nil
	if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/plans/plan-fail/build", `{"autopilot":true}`); recorder.Code != http.StatusBadGateway ||
		!strings.Contains(recorder.Body.String(), "autopilot_not_started") || len(server.stub.launched) != 0 {
		t.Fatalf("a hand-over that fails: status %d: %s (launched %v)", recorder.Code, recorder.Body.String(), server.stub.launched)
	}
	server.stub.handErr = nil

	if recorder := server.call(http.MethodDelete, "/api/v1/projects/prj_shop/vision/plans/plan-late", ``); recorder.Code != http.StatusNoContent ||
		strings.Join(server.visions.deleted, ",") != "plan-late" {
		t.Fatalf("delete: status %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := server.call(http.MethodDelete, "/api/v1/projects/prj_shop/vision/plans/plan-late", ``); recorder.Code != http.StatusNotFound {
		t.Fatalf("deleting it twice: status %d", recorder.Code)
	}
}

// A new project begins with its goal as its vision and Mayka woken to plan
// it toward its first plan; beginning again changes nothing and wakes no
// one.
func TestANewProjectBeginsWithItsGoalAndAWake(t *testing.T) {
	server := newPlanServer(featureartifact.AssistantAction{}, &recordingFeatureService{})
	for range 2 {
		if recorder := server.call(http.MethodPost, "/api/v1/projects/prj_shop/vision/begin",
			`{"goal":"Keep  stock\n in step.","chat":"main"}`); recorder.Code != http.StatusOK {
			t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
		}
	}
	woken := server.stub.woken["prj_shop"]
	if len(server.stub.woken) != 1 || len(server.visions.goals) != 2 {
		t.Fatalf("woken = %v, goals = %v", server.stub.woken, server.visions.goals)
	}
	for _, want := range []string{"This is a new project", "its goal, “Keep stock in step.”", "titled “Initial plan”",
		"offer to build it when you write it"} {
		if !strings.Contains(woken, want) {
			t.Fatalf("the wake lacks %q: %s", want, woken)
		}
	}
	if len(server.visions.drafts) != 0 || len(server.visions.plans) != 0 {
		t.Fatal("beginning a project wrote a plan")
	}
}
