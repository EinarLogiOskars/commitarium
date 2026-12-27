package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// VisionService keeps each project's vision and the conversations in which
// the assistant writes it (ADR-020).
type VisionService interface {
	Get(ctx context.Context, projectID string) (vision.Vision, error)
	Save(ctx context.Context, projectID string, plan featureartifact.VisionPlan, expectedRevision int) (vision.Vision, error)
	LinkWorkOrder(ctx context.Context, projectID, itemID, featureID string) (vision.Vision, error)
	AddItem(ctx context.Context, projectID string, level int, title, description, featureID, source string) (vision.Vision, string, error)
	Start(ctx context.Context, projectID, agentID, model string, mode vision.Mode, message, idempotencyKey string) (vision.Session, bool, error)
	GetSession(ctx context.Context, projectID, sessionID string) (vision.Session, error)
	OpenSession(ctx context.Context, projectID string) (vision.Session, error)
	Reply(ctx context.Context, projectID, sessionID, message, idempotencyKey string) (vision.Session, bool, error)
}

func (api *API) getVisionHandler(w http.ResponseWriter, r *http.Request) {
	stored, err := api.visions.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	api.writeVision(w, r, stored)
}

// repositoryFiles reads a file from a project's default branch.
type repositoryFiles interface {
	ReadRepositoryFile(ctx context.Context, projectID, filePath string, maxBytes int64) ([]byte, error)
}

// getDesignBriefHandler gives the project's design brief for the Vision
// page: the file its agents keep in the repository, or, until the setup has
// written it, the brief as the vision holds it. Empty when it has none.
func (api *API) getDesignBriefHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	brief := struct {
		Markdown string `json:"markdown"`
		// Source is where it was read: "repository" or "vision".
		Source string `json:"source,omitempty"`
	}{}
	if files, ok := api.projects.(repositoryFiles); ok {
		contents, err := files.ReadRepositoryFile(r.Context(), projectID, featureartifact.DesignBriefPath, featureartifact.MaxDesignBytes*4)
		switch {
		case err == nil:
			brief.Markdown, brief.Source = strings.TrimSpace(string(contents)), "repository"
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		case !errors.Is(err, project.ErrRepositoryFileNotFound) && !errors.Is(err, project.ErrForgejoRepositoryNotReady):
			log.Printf("read %s of project %q: %v", featureartifact.DesignBriefPath, projectID, err)
		}
	}
	if brief.Markdown == "" {
		brief.Source = ""
		if stored, err := api.visions.Get(r.Context(), projectID); err == nil && stored.Plan.Design != "" {
			brief.Markdown, brief.Source = stored.Plan.Design, "vision"
		}
	}
	writeJSON(w, http.StatusOK, brief, "design brief")
}

type saveVisionRequest struct {
	ExpectedRevision int                        `json:"expected_revision"`
	Plan             featureartifact.VisionPlan `json:"plan"`
}

func (api *API) saveVisionHandler(w http.ResponseWriter, r *http.Request) {
	var body saveVisionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	stored, err := api.visions.Save(r.Context(), r.PathValue("id"), body.Plan, body.ExpectedRevision)
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	api.writeVision(w, r, stored)
}

type startVisionRequest struct {
	Mode    vision.Mode `json:"mode"`
	Message string      `json:"message"`
	// Agent and Model default to the assistant's agent and model.
	Agent string `json:"agent,omitempty"`
	Model string `json:"model,omitempty"`
}

func (api *API) startVisionHandler(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	var body startVisionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	if body.Agent == "" || body.Model == "" {
		if _, err := api.projects.GetByID(r.Context(), r.PathValue("id")); err != nil {
			writeVisionError(w, r.PathValue("id"), err)
			return
		}
		// The assistant writes the vision on its own agent (ADR-027).
		providers, model, err := api.assistantAgent(r.Context())
		if err != nil {
			if !writeChoiceError(w, err) {
				writeVisionError(w, r.PathValue("id"), err)
			}
			return
		}
		if body.Agent == "" {
			body.Agent = providers.LeadAgent
		}
		if body.Model == "" {
			body.Model = model
		}
	}
	session, created, err := api.visions.Start(r.Context(), r.PathValue("id"), body.Agent, body.Model, body.Mode, body.Message, key)
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, session, "vision conversation")
}

func (api *API) getVisionSessionHandler(w http.ResponseWriter, r *http.Request) {
	session, err := api.visions.GetSession(r.Context(), r.PathValue("id"), r.PathValue("sessionID"))
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	writeJSON(w, http.StatusOK, session, "vision conversation")
}

// openVisionSessionHandler answers the conversation still open, if any:
// 404 vision_not_found otherwise.
func (api *API) openVisionSessionHandler(w http.ResponseWriter, r *http.Request) {
	session, err := api.visions.OpenSession(r.Context(), r.PathValue("id"))
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	writeJSON(w, http.StatusOK, session, "vision conversation")
}

func (api *API) replyVisionHandler(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	var body sessionMessageRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	session, _, err := api.visions.Reply(r.Context(), r.PathValue("id"), r.PathValue("sessionID"), body.Message, key)
	if err != nil {
		writeVisionError(w, r.PathValue("id"), err)
		return
	}
	writeJSON(w, http.StatusAccepted, session, "vision conversation")
}

type visionWorkOrderResponse struct {
	WorkOrder featureResponse `json:"work_order"`
	Vision    vision.Vision   `json:"vision"`
}

// startVisionWorkOrderHandler creates the draft work order that delivers an
// item without sub-items, and links it to the item. An item that already has
// one answers it.
func (api *API) startVisionWorkOrderHandler(w http.ResponseWriter, r *http.Request) {
	projectID, itemID := r.PathValue("id"), r.PathValue("itemID")
	stored, err := api.visions.Get(r.Context(), projectID)
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	item, label, found := vision.Find(stored.Plan, itemID)
	if !found || len(item.Items) > 0 || (item.Done && item.FeatureID == "") {
		writeError(w, http.StatusConflict, "vision_item_not_startable", "only an item without sub-items that is not done starts a work order")
		return
	}
	if item.FeatureID != "" {
		if existing, err := api.features.GetByID(r.Context(), projectID, item.FeatureID); err == nil {
			writeJSON(w, http.StatusOK, visionWorkOrderResponse{WorkOrder: newFeatureResponse(existing), Vision: api.withStale(r.Context(), stored)}, "vision work order")
			return
		}
	}
	if api.toolchains != nil {
		manifest, err := api.projectToolchain(r.Context(), projectID)
		if err != nil {
			api.writeToolchainError(w, projectID, "check before work-order creation", err)
			return
		}
		if manifest.Status != toolchain.StatusConfigured {
			writeError(w, http.StatusConflict, "project_toolchain_required", "choose or detect the project toolchain before creating a work order")
			return
		}
	}
	description := item.Description
	if description != "" {
		description += "\n\n"
	}
	description += "Part of the project's vision as " + label + "."
	description = withSlice(description, stored, item)
	created, err := api.features.Create(r.Context(), projectID, item.Title, description, feature.SettingsOverrides{})
	if err != nil {
		log.Printf("create the work order for vision item %q: %v", itemID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	linked, err := api.visions.LinkWorkOrder(r.Context(), projectID, itemID, created.ID)
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	api.wakeForUsersWorkOrder(r.Context(), created)
	writeJSON(w, http.StatusCreated, visionWorkOrderResponse{WorkOrder: newFeatureResponse(created), Vision: api.withStale(r.Context(), linked)}, "vision work order")
}

func writeVisionError(w http.ResponseWriter, projectID string, err error) {
	switch {
	case errors.Is(err, vision.ErrNotFound):
		writeError(w, http.StatusNotFound, "vision_not_found", err.Error())
	case errors.Is(err, project.ErrNotFound):
		writeError(w, http.StatusNotFound, "project_not_found", "project not found")
	case errors.Is(err, vision.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_vision", err.Error())
	case errors.Is(err, vision.ErrConflict):
		writeError(w, http.StatusConflict, "vision_conflict", err.Error())
	case errors.Is(err, vision.ErrPlanNotFound):
		writeError(w, http.StatusNotFound, "plan_not_found", err.Error())
	case errors.Is(err, vision.ErrPlanBuilt):
		writeError(w, http.StatusConflict, "plan_built", err.Error())
	case errors.Is(err, vision.ErrNotReady):
		writeError(w, http.StatusConflict, "vision_assistant_busy", err.Error())
	case errors.Is(err, vision.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "vision_unavailable", err.Error())
	default:
		log.Printf("vision for project %q: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

type addVisionItemRequest struct {
	Priority    int    `json:"priority"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// WorkOrderID links an existing work order, done outside the plan, to the
	// new item.
	WorkOrderID string `json:"work_order_id,omitempty"`
}

type addVisionItemResponse struct {
	Vision vision.Vision `json:"vision"`
	ItemID string        `json:"item_id"`
}

// addVisionItemHandler adds a top-level item to a priority of the vision, as
// when work done outside the plan joins it.
func (api *API) addVisionItemHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var body addVisionItemRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	if body.WorkOrderID != "" {
		if _, err := api.features.GetByID(r.Context(), projectID, body.WorkOrderID); err != nil {
			writeError(w, http.StatusNotFound, "feature_not_found", "work order not found")
			return
		}
	}
	stored, itemID, err := api.visions.AddItem(r.Context(), projectID, body.Priority, body.Title, body.Description, body.WorkOrderID, "user")
	if err != nil {
		writeVisionError(w, projectID, err)
		return
	}
	writeJSON(w, http.StatusCreated, addVisionItemResponse{Vision: api.withStale(r.Context(), stored), ItemID: itemID}, "vision item")
}

// withSlice ends a vision item's work order description with what it hears
// of the written plan it is a slice of (PLAN_MODE_PLAN.md PM6): where the
// plan is in its checkout, which Commitarium writes it into.
func withSlice(description string, stored vision.Vision, item featureartifact.VisionItem) string {
	slice := vision.SliceBrief(stored, item)
	if slice == "" {
		return description
	}
	return strings.TrimSpace(description + "\n\n" + slice)
}
