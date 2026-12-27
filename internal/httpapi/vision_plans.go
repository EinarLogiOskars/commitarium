package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// Plans (ADR-043): a project keeps the plans Mayka wrote for it, built or
// not, and the research done in it. Writing a plan changes nothing else;
// Build it turns its slices into vision items and hands them to autopilot
// or to the user's own project flow.

// visionPlanner keeps a project's plans.
type visionPlanner interface {
	Begin(ctx context.Context, projectID, goal string) (vision.Vision, bool, error)
	Kept(ctx context.Context, projectID string) (vision.Kept, error)
	WritePlan(ctx context.Context, projectID string, draft vision.PlanDraft) (vision.PlanRecord, error)
	BuildPlan(ctx context.Context, projectID, planID string, delivered func(workOrderID string) bool) (vision.Vision, error)
	DeletePlan(ctx context.Context, projectID, planID string) error
}

func (api *API) planner(w http.ResponseWriter) (visionPlanner, bool) {
	planner, ok := api.visions.(visionPlanner)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "vision_unavailable", "plans are unavailable")
	}
	return planner, ok
}

// lastMerged is when work last merged in the project, which makes the plans
// written before it stale.
func (api *API) lastMerged(ctx context.Context, projectID string) time.Time {
	if api.features == nil {
		return time.Time{}
	}
	items, err := api.features.List(ctx, projectID)
	if err != nil {
		return time.Time{}
	}
	return feature.LastMerged(items)
}

// merged says which of the project's work orders have merged, for a plan's
// slices to go after the priorities that still have work to do.
func (api *API) merged(ctx context.Context, projectID string) func(workOrderID string) bool {
	done := map[string]bool{}
	if api.features != nil {
		if items, err := api.features.List(ctx, projectID); err == nil {
			for _, item := range items {
				done[item.ID] = item.State == feature.StateCompleted
			}
		}
	}
	return func(workOrderID string) bool { return done[workOrderID] }
}

// withStale is the vision as the API answers it: its plans marked stale
// where they are.
func (api *API) withStale(ctx context.Context, stored vision.Vision) vision.Vision {
	vision.MarkStale(stored.Plans, api.lastMerged(ctx, stored.ProjectID))
	return stored
}

func (api *API) writeVision(w http.ResponseWriter, r *http.Request, stored vision.Vision) {
	writeJSON(w, http.StatusOK, api.withStale(r.Context(), stored), "vision")
}

// getPlansHandler lists the plans and research the project keeps, also for
// a project that has no vision yet.
func (api *API) getPlansHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	planner, ok := api.planner(w)
	if !ok {
		return
	}
	kept, err := planner.Kept(r.Context(), projectID)
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	vision.MarkStale(kept.Plans, api.lastMerged(r.Context(), projectID))
	writeJSON(w, http.StatusOK, kept, "plans")
}

// writePlanHandler keeps a plan as the assistant's update_plan writes it: a
// new plan, or, at a plan's own path, its revision.
func (api *API) writePlanHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var body vision.PlanDraft
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	planner, ok := api.planner(w)
	if !ok {
		return
	}
	status := http.StatusCreated
	if body.ID = r.PathValue("planID"); body.ID != "" {
		status = http.StatusOK
	}
	plan, err := planner.WritePlan(r.Context(), projectID, body)
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	writeJSON(w, status, plan, "plan")
}

// deletePlanHandler drops a plan that is not built. The research and files
// it used stay with the project.
func (api *API) deletePlanHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	planner, ok := api.planner(w)
	if !ok {
		return
	}
	if err := planner.DeletePlan(r.Context(), projectID, r.PathValue("planID")); err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type buildPlanRequest struct {
	// Autopilot hands the plan's slices to the assistant as a goal, hers
	// to finish (ADR-044); otherwise the user takes it from there.
	Autopilot bool `json:"autopilot"`
}

// buildPlanHandler is Build it: the plan's slices become vision items, and
// with autopilot they are handed to Mayka and the project is launched as a
// new app is: its stack is set up, and she builds what she was handed.
func (api *API) buildPlanHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var body buildPlanRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	planner, ok := api.planner(w)
	if !ok {
		return
	}
	stored, err := planner.BuildPlan(r.Context(), projectID, r.PathValue("planID"), api.merged(r.Context(), projectID))
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	if body.Autopilot {
		notStarted := func(err error) {
			writeError(w, http.StatusBadGateway, "autopilot_not_started",
				"the plan is built into the vision, but autopilot could not start: "+err.Error())
		}
		// The plan's slices are hers to finish; one with nothing left to
		// build hands her nothing.
		if hander, ok := api.conversations.(itemHander); ok {
			title, slices := builtPlan(stored, r.PathValue("planID"))
			if _, err := hander.HandItems(r.Context(), projectID, title, slices); err != nil &&
				!errors.Is(err, conversations.ErrNothingLeft) {
				notStarted(err)
				return
			}
		}
		// Its launch moves the project along, so it wakes no one.
		ctx := context.WithValue(r.Context(), ownSetup{}, true)
		if err := api.callOwn(ctx, http.MethodPost,
			"/api/v1/assistant/conversations/"+url.PathEscape(projectID)+"/launch?hands=plan", "", nil, nil); err != nil {
			notStarted(err)
			return
		}
	}
	api.writeVision(w, r, stored)
}

// itemHander hands the assistant vision items to finish, as a goal.
type itemHander interface {
	HandItems(ctx context.Context, scope, title string, itemIDs []string) (conversations.Conversation, error)
}

// builtPlan is a built plan's title and the vision items it became.
func builtPlan(stored vision.Vision, planID string) (string, []string) {
	for _, plan := range stored.Plans {
		if plan.ID == planID {
			return plan.Title, plan.Slices
		}
	}
	return "the plan", nil
}

type beginVisionRequest struct {
	// Goal is what the new project is for: it becomes its vision's
	// statement.
	Goal string `json:"goal"`
	// Transcript is the chat the project grew from, which its assistant
	// hears as she starts.
	Transcript string `json:"transcript,omitempty"`
	// Chat is the assistant chat to plan in; empty is the project's most
	// recently used chat.
	Chat string `json:"chat,omitempty"`
}

// planningChats names the chat a new project is planned in, and wakes the
// assistant there.
type planningChats interface {
	ChatOrRecent(ctx context.Context, scope, chat string) (string, error)
	WakeChat(ctx context.Context, scope, chat, note, text string) error
}

// beginVisionHandler starts a new project: its goal becomes its vision's
// statement, with no items, and Mayka is woken in its chat to plan it with
// the user toward its first plan. Nothing is built before that plan is,
// because there is nothing to build. A project that has a vision is left as
// it is, and wakes no one.
func (api *API) beginVisionHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var body beginVisionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	planner, ok := api.planner(w)
	if !ok {
		return
	}
	chats, inChats := api.conversations.(planningChats)
	chat := body.Chat
	if inChats {
		var err error
		if chat, err = chats.ChatOrRecent(r.Context(), projectID, body.Chat); err != nil {
			writeConversationError(w, err)
			return
		}
	}
	stored, began, err := planner.Begin(r.Context(), projectID, body.Goal)
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	if began {
		note, text := "Planning the project with Mayka.", firstPlanWake(body.Goal)+grewFrom(body.Transcript)
		if inChats && chat != "" {
			err = chats.WakeChat(r.Context(), projectID, chat, note, text)
		} else if waker, ok := api.conversations.(assistantWaker); ok {
			err = waker.Wake(r.Context(), projectID, note, text)
		}
		if err != nil {
			log.Printf("wake the assistant of project %q to plan it: %v", projectID, err)
		}
	}
	api.writeVision(w, r, stored)
}

// firstPlanWake is what the assistant hears in a new project's chat: to
// plan it with the user, toward its first plan.
func firstPlanWake(goal string) string {
	return fmt.Sprintf("This is a new project: its vision holds only its goal, “%s”, and nothing is planned or built "+
		"yet. Plan it with the user as your instructions on plans say, toward the project's first plan, titled “%s”, "+
		"which also decides its stack; offer to build it when you write it. Say in a line or two what you "+
		"understood (your notes may hold what was settled before), and ask what you need first.",
		boundedText(strings.Join(strings.Fields(goal), " "), 500), vision.InitialPlanTitle)
}

// planPath is the route of a project's plans, or of one of them.
func planPath(projectID string, parts ...string) string {
	path := "/api/v1/projects/" + url.PathEscape(projectID) + "/vision/plans"
	for _, part := range parts {
		path += "/" + url.PathEscape(part)
	}
	return path
}

// applyUpdatePlan keeps the plan the assistant wrote through its route, and
// answers the plan's ID: a new plan has one only now.
func (api *API) applyUpdatePlan(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (result, planID string, ok bool) {
	draft := vision.PlanDraft{
		Title: action.Title, Goal: action.Description, Document: action.PlanDocument, Items: action.PlanItems,
		Decisions: action.Decisions, Questions: action.OpenQuestions, Uses: action.PlanUses,
	}
	if len(action.StackPresets) > 0 {
		draft.Stack = &featureartifact.VisionStack{Presets: action.StackPresets, Frameworks: action.Frameworks}
	}
	method, path, wrote := http.MethodPost, planPath(projectID), "Wrote"
	if action.PlanID != "" {
		method, path, wrote = http.MethodPut, planPath(projectID, action.PlanID), "Revised"
	}
	var plan vision.PlanRecord
	if err := api.callOwn(r.Context(), method, path, "", draft, &plan); err != nil {
		writeError(w, http.StatusConflict, "plan_not_written", "the plan could not be written: "+err.Error())
		return "", "", false
	}
	return fmt.Sprintf("%s the plan “%s”.", wrote, plan.Title), plan.ID, true
}

// errNoPlanNamed is a Build it card that names no plan: it builds none,
// rather than a plan it was not offered for.
var errNoPlanNamed = errors.New("the card names no plan; ask Mayka to offer the plan again")

// planToBuild is the plan a Build it card builds, and why the card is no
// longer needed when it is not (conversations.PlanSettled). A card that
// names no plan builds none.
func (api *API) planToBuild(ctx context.Context, projectID string, action conversations.Action) (vision.PlanRecord, string, error) {
	planner, ok := api.visions.(visionPlanner)
	if !ok {
		return vision.PlanRecord{}, "", vision.ErrUnavailable
	}
	kept, err := planner.Kept(ctx, projectID)
	if err != nil {
		return vision.PlanRecord{}, "", err
	}
	if action.PlanID == "" {
		return vision.PlanRecord{}, "", errNoPlanNamed
	}
	built := map[string]bool{}
	var unbuilt []vision.PlanRecord
	for _, plan := range kept.Plans {
		built[plan.ID] = plan.Built()
		if !plan.Built() {
			unbuilt = append(unbuilt, plan)
		}
	}
	if settled := conversations.PlanSettled(action.AssistantAction, built); settled != "" {
		return vision.PlanRecord{}, settled, nil
	}
	for _, plan := range unbuilt {
		if plan.ID == action.PlanID {
			return plan, "", nil
		}
	}
	return vision.PlanRecord{}, conversations.PlanGone, nil
}

// applyBuildPlan is Build it, from the assistant's card: the plan's slices
// become vision items and Mayka builds them, her say set to Build
// everything.
func (api *API) applyBuildPlan(w http.ResponseWriter, r *http.Request, projectID string, plan vision.PlanRecord) (string, bool) {
	if err := api.callOwn(r.Context(), http.MethodPost, planPath(projectID, plan.ID, "build"),
		"", map[string]bool{"autopilot": true}, nil); err != nil {
		writeError(w, http.StatusConflict, "plan_not_built", "the plan could not be built: "+err.Error())
		return "", false
	}
	return fmt.Sprintf("Building the plan “%s”. Mayka sets the project up and builds it.", plan.Title), true
}
