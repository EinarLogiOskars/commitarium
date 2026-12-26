package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

const maxProjectImportBytes = 512 * 1024 * 1024

type createProjectRequest struct {
	Name           string                 `json:"name"`
	RecoveryPolicy project.RecoveryPolicy `json:"recovery_policy"`
	MergePolicy    project.MergePolicy    `json:"merge_policy"`
	AutonomyPolicy project.AutonomyPolicy `json:"autonomy_policy"`
	DialogueLimits *dialogueLimitsRequest `json:"dialogue_limits"`
	// AgentProviders and AgentModels are deprecated and ignored (ADR-027):
	// a project no longer chooses agents or models for its work.
	AgentProviders *agentProvidersRequest `json:"agent_providers"`
	AgentModels    *agentModelsRequest    `json:"agent_models"`
}

type projectResponse struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	RecoveryPolicy project.RecoveryPolicy `json:"recovery_policy"`
	MergePolicy    project.MergePolicy    `json:"merge_policy"`
	AutonomyPolicy project.AutonomyPolicy `json:"autonomy_policy"`
	App            bool                   `json:"app"`
	// Imported: the project arrived with code already written.
	Imported bool `json:"imported,omitempty"`
	// AssistantMode is the level of Mayka's say that holds in the project:
	// its own, or its workspace's when it set none (W3). OwnAssistantMode is
	// its own, null when it follows its workspace ("Same as workspace") or,
	// outside one, Ask first.
	AssistantMode    project.AssistantMode  `json:"assistant_mode"`
	OwnAssistantMode *project.AssistantMode `json:"own_assistant_mode"`
	// GroupID is the workspace the project belongs to; absent in none.
	GroupID           string                     `json:"group_id,omitempty"`
	DialogueLimits    dialogueLimitsResponse     `json:"dialogue_limits"`
	AgentProviders    agentProvidersResponse     `json:"agent_providers"`
	AgentModels       agentModelsResponse        `json:"agent_models"`
	ForgejoRepository *forgejoRepositoryResponse `json:"forgejo_repository,omitempty"`
	RepositoryStatus  string                     `json:"repository_status"`
	CreatedAt         time.Time                  `json:"created_at"`
}

type dialogueLimitsRequest struct {
	PlanningRounds             *int `json:"planning_rounds"`
	ImplementationReviewRounds *int `json:"implementation_review_rounds"`
}

type dialogueLimitsResponse struct {
	PlanningRounds             int `json:"planning_rounds"`
	ImplementationReviewRounds int `json:"implementation_review_rounds"`
}

// agentProvidersRequest names the lead and reviewer agents (ADR-016). An
// agent determines its provider, so lead and reviewer may be omitted when the
// agents are given; without agents, the providers name the migrated agents.
type agentProvidersRequest struct {
	Lead          *project.AgentProvider `json:"lead"`
	Reviewer      *project.AgentProvider `json:"reviewer"`
	LeadAgent     *string                `json:"lead_agent"`
	ReviewerAgent *string                `json:"reviewer_agent"`
}

type agentProvidersResponse struct {
	Lead          project.AgentProvider `json:"lead"`
	Reviewer      project.AgentProvider `json:"reviewer"`
	LeadAgent     string                `json:"lead_agent"`
	ReviewerAgent string                `json:"reviewer_agent"`
}

func newAgentProvidersResponse(providers project.AgentProviders) agentProvidersResponse {
	return agentProvidersResponse{
		Lead: providers.Lead, Reviewer: providers.Reviewer,
		LeadAgent: providers.LeadAgent, ReviewerAgent: providers.ReviewerAgent,
	}
}

type agentModelsRequest struct {
	Lead     *string `json:"lead"`
	Reviewer *string `json:"reviewer"`
}

type agentModelsResponse struct {
	Lead     string `json:"lead"`
	Reviewer string `json:"reviewer"`
}

type forgejoRepositoryResponse struct {
	Owner         string    `json:"owner"`
	Name          string    `json:"name"`
	DefaultBranch string    `json:"default_branch"`
	BoundAt       time.Time `json:"bound_at"`
}

type repositoryOverviewResponse struct {
	URL            string                         `json:"url,omitempty"`
	DefaultBranch  string                         `json:"default_branch"`
	Head           repositoryOverviewHeadResponse `json:"head"`
	ReadmeMarkdown *string                        `json:"readme_markdown,omitempty"`
	Tree           []repositoryTreeEntryResponse  `json:"tree"`
}

type repositoryOverviewHeadResponse struct {
	CommitID    string    `json:"commit_id"`
	Message     string    `json:"message"`
	Author      string    `json:"author"`
	CommittedAt time.Time `json:"committed_at"`
}

type repositoryTreeEntryResponse struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

type bindForgejoRepositoryRequest struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

type importProjectMetadata struct {
	Name           string                 `json:"name"`
	RecoveryPolicy project.RecoveryPolicy `json:"recovery_policy"`
	MergePolicy    project.MergePolicy    `json:"merge_policy"`
	AutonomyPolicy project.AutonomyPolicy `json:"autonomy_policy"`
	DialogueLimits *dialogueLimitsRequest `json:"dialogue_limits"`
	// AgentProviders and AgentModels are deprecated and ignored (ADR-027).
	AgentProviders *agentProvidersRequest `json:"agent_providers"`
	AgentModels    *agentModelsRequest    `json:"agent_models"`
	DefaultBranch  string                 `json:"default_branch"`
}

func (api *API) importProjectHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxProjectImportBytes)
	if err := r.ParseMultipartForm(1024 * 1024); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(w, http.StatusRequestEntityTooLarge, "project_import_too_large", "project import exceeds the 512 MiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_project_import", "request must be multipart/form-data")
		return
	}
	defer r.MultipartForm.RemoveAll()
	if len(r.MultipartForm.Value) != 1 || len(r.MultipartForm.Value["metadata"]) != 1 ||
		len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["bundle"]) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_project_import", "request must contain exactly one metadata field and one bundle file")
		return
	}
	metadata := importProjectMetadata{}
	decoder := json.NewDecoder(bytes.NewBufferString(r.MultipartForm.Value["metadata"][0]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&metadata); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_project_import_metadata", "metadata must contain exactly one valid JSON object with no unknown fields")
		return
	}
	if err := ensureJSONEOF(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_project_import_metadata", "metadata must contain exactly one valid JSON object with no unknown fields")
		return
	}
	limits, err := decodeDialogueLimits(metadata.DialogueLimits, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_dialogue_limits", "dialogue_limits must include non-negative planning_rounds and implementation_review_rounds; zero means unlimited")
		return
	}
	bundle, err := r.MultipartForm.File["bundle"][0].Open()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_git_bundle", "Git bundle cannot be read")
		return
	}
	defer bundle.Close()
	imported, created, err := api.projectImporter.Import(r.Context(), project.ImportSpec{
		ImportID: r.PathValue("importID"), Name: metadata.Name,
		RecoveryPolicy: metadata.RecoveryPolicy, MergePolicy: metadata.MergePolicy,
		AutonomyPolicy: metadata.AutonomyPolicy,
		DialogueLimits: limits,
		DefaultBranch:  metadata.DefaultBranch,
	}, bundle)
	if err != nil {
		writeImportError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/projects/"+imported.ID)
	w.Header().Set("Content-Type", "application/json")
	if created {
		api.lookFirstAfterImport(r.Context(), imported.ID)
	}
	if created {
		w.WriteHeader(http.StatusCreated)
	}
	if err := json.NewEncoder(w).Encode(newProjectResponse(imported)); err != nil {
		log.Printf("encode imported project response: %v", err)
	}
}

// writeImportError answers a failed project import, from a folder or a URL.
func writeImportError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, project.ErrInvalidImportID):
		writeError(w, http.StatusBadRequest, "invalid_project_import_id", "project import ID must be a safe non-empty identifier")
	case errors.Is(err, project.ErrNameRequired):
		writeError(w, http.StatusBadRequest, "project_name_required", "project name is required")
	case errors.Is(err, project.ErrInvalidRecoveryPolicy):
		writeError(w, http.StatusBadRequest, "invalid_recovery_policy", "recovery_policy must be approval_required or automatic")
	case errors.Is(err, project.ErrInvalidMergePolicy):
		writeError(w, http.StatusBadRequest, "invalid_merge_policy", "merge_policy must be require_user_approval or auto_after_gates")
	case errors.Is(err, project.ErrInvalidAutonomyPolicy):
		writeError(w, http.StatusBadRequest, "invalid_autonomy_policy", "autonomy_policy must be review_each_phase or run_to_completion")
	case errors.Is(err, project.ErrInvalidDialogueLimits):
		writeError(w, http.StatusBadRequest, "invalid_dialogue_limits", "dialogue limits must be non-negative; zero means unlimited")
	case errors.Is(err, project.ErrInvalidAgentProviders):
		writeError(w, http.StatusBadRequest, "invalid_agent_providers", "lead and reviewer providers must be codex or claude")
	case errors.Is(err, project.ErrInvalidAgentModels):
		writeError(w, http.StatusBadRequest, "invalid_agent_models", "lead and reviewer models must be explicit model IDs")
	case errors.Is(err, project.ErrInvalidDefaultBranch):
		writeError(w, http.StatusBadRequest, "invalid_default_branch", "default_branch must be a valid Git branch name")
	case errors.Is(err, project.ErrInvalidGitBundle):
		writeError(w, http.StatusBadRequest, "invalid_git_bundle", "bundle must be a valid Git bundle containing the requested default branch")
	case errors.Is(err, project.ErrImportConflict),
		errors.Is(err, project.ErrForgejoRepositoryNotFound),
		errors.Is(err, project.ErrForgejoRepositoryNotReady):
		writeError(w, http.StatusConflict, "project_import_conflict", "project import ID or internal repository conflicts with different existing state")
	case errors.Is(err, project.ErrImportUnavailable), errors.Is(err, project.ErrForgejoUnavailable):
		writeError(w, http.StatusServiceUnavailable, "project_import_unavailable", "project import is temporarily unavailable")
	default:
		log.Printf("import project %q: %v", r.PathValue("importID"), err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("multiple JSON values")
	}
	return nil
}

func (api *API) createProjectHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	request := createProjectRequest{}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(
			w,
			http.StatusBadRequest,
			"invalid_json",
			"request body must contain valid JSON",
		)
		return
	}
	dialogueLimits, err := decodeDialogueLimits(request.DialogueLimits, true)
	if err != nil {
		writeError(
			w,
			http.StatusBadRequest,
			"invalid_dialogue_limits",
			"dialogue_limits must include non-negative planning_rounds and implementation_review_rounds; zero means unlimited",
		)
		return
	}
	// A project names no agents or models (ADR-027): each work order's are
	// chosen when it is created or started. Older clients may still send
	// them; they are ignored.
	var createdProject project.Project
	if creator, ok := api.projects.(ProvisionedProjectCreator); ok {
		createdProject, err = creator.CreateProvisionedWithAgentModels(
			r.Context(), strings.TrimSpace(r.Header.Get("Idempotency-Key")),
			request.Name, request.RecoveryPolicy, dialogueLimits, project.AgentProviders{},
			project.AgentModels{}, request.MergePolicy, request.AutonomyPolicy,
		)
	} else {
		createdProject, err = api.projects.Create(
			r.Context(), request.Name, request.RecoveryPolicy, dialogueLimits,
			project.AgentProviders{}, request.MergePolicy, request.AutonomyPolicy,
		)
	}
	if err != nil {
		if errors.Is(err, project.ErrNameRequired) {
			writeError(
				w,
				http.StatusBadRequest,
				"project_name_required",
				"project name is required",
			)
			return
		}
		if errors.Is(err, project.ErrInvalidRecoveryPolicy) {
			writeError(
				w,
				http.StatusBadRequest,
				"invalid_recovery_policy",
				"recovery_policy must be approval_required or automatic",
			)
			return
		}
		if errors.Is(err, project.ErrInvalidMergePolicy) {
			writeError(w, http.StatusBadRequest, "invalid_merge_policy", "merge_policy must be require_user_approval or auto_after_gates")
			return
		}
		if errors.Is(err, project.ErrInvalidAutonomyPolicy) {
			writeError(w, http.StatusBadRequest, "invalid_autonomy_policy", "autonomy_policy must be review_each_phase or run_to_completion")
			return
		}
		if errors.Is(err, project.ErrInvalidDialogueLimits) {
			writeError(
				w,
				http.StatusBadRequest,
				"invalid_dialogue_limits",
				"dialogue limits must be non-negative; zero means unlimited",
			)
			return
		}
		if errors.Is(err, project.ErrInvalidAgentProviders) {
			writeError(w, http.StatusBadRequest, "invalid_agent_providers", "lead and reviewer providers must be codex or claude")
			return
		}
		if errors.Is(err, project.ErrInvalidAgentModels) {
			writeError(w, http.StatusBadRequest, "invalid_agent_models", "lead and reviewer models must be explicit model IDs")
			return
		}
		if errors.Is(err, project.ErrProjectCreateConflict) {
			writeError(w, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used for a different project")
			return
		}
		if errors.Is(err, project.ErrRepositoryProvisioningUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "repository_provisioning_unavailable", "the private project repository could not be prepared; retry with the same Idempotency-Key")
			return
		}
		log.Printf("create project: %v", err)
		writeError(
			w,
			http.StatusInternalServerError,
			"internal_error",
			"internal server error",
		)
		return
	}

	w.Header().Set(
		"Location",
		"/api/v1/projects/"+createdProject.ID,
	)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)

	if err := json.NewEncoder(w).Encode(newProjectResponse(createdProject)); err != nil {
		log.Printf("encode project response: %v", err)
	}
}

func (api *API) provisionForgejoRepositoryHandler(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		writeError(w, http.StatusBadRequest, "invalid_body", "request body must be empty")
		return
	}
	provisioner := api.projects.(ProjectRepositoryProvisioner)
	prepared, err := provisioner.ProvisionForgejoRepository(r.Context(), r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrRepositoryProvisioningUnavailable):
			writeError(w, http.StatusServiceUnavailable, "repository_provisioning_unavailable", "the private project repository could not be prepared; retry with the same Idempotency-Key")
		default:
			log.Printf("provision Forgejo repository for project %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(prepared), "project repository provisioning")
}

func (api *API) getProjectRepositoryOverviewHandler(w http.ResponseWriter, r *http.Request) {
	overview, err := api.projects.GetRepositoryOverview(r.Context(), r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrRepositoryContentTooLarge):
			writeContentTooLargeError(w, project.RepositoryReadmeMaxBytes)
		case errors.Is(err, project.ErrForgejoRepositoryNotFound),
			errors.Is(err, project.ErrForgejoRepositoryNotReady),
			errors.Is(err, project.ErrForgejoUnavailable):
			writeError(w, http.StatusServiceUnavailable, "repository_unavailable", "the internal repository or its default branch cannot be read")
		default:
			log.Printf("read repository overview for project %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	tree := make([]repositoryTreeEntryResponse, len(overview.Tree))
	for index, entry := range overview.Tree {
		tree[index] = repositoryTreeEntryResponse{Path: entry.Path, Type: entry.Type}
	}
	writeJSON(w, http.StatusOK, repositoryOverviewResponse{
		URL:           overview.URL,
		DefaultBranch: overview.DefaultBranch,
		Head: repositoryOverviewHeadResponse{
			CommitID: overview.Head.CommitID, Message: overview.Head.Message,
			Author: overview.Head.Author, CommittedAt: overview.Head.CommittedAt,
		},
		ReadmeMarkdown: overview.ReadmeMarkdown,
		Tree:           tree,
	}, "repository overview")
}

type mergePolicyRequest struct {
	MergePolicy project.MergePolicy `json:"merge_policy"`
}

type autonomyPolicyRequest struct {
	AutonomyPolicy project.AutonomyPolicy `json:"autonomy_policy"`
}

type renameProjectRequest struct {
	Name string `json:"name"`
}

// renameProjectHandler gives a project (or app) a new name; its repository
// keeps its own.
func (api *API) renameProjectHandler(w http.ResponseWriter, r *http.Request) {
	request := renameProjectRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	settings, ok := api.projects.(ProjectAppService)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "rename_unavailable", "renaming is unavailable")
		return
	}
	renamed, err := settings.Rename(r.Context(), r.PathValue("id"), request.Name)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrNameRequired):
			writeError(w, http.StatusBadRequest, "invalid_name", "a name is required (at most 120 characters)")
		default:
			log.Printf("rename project %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(renamed), "project")
}

type projectAppRequest struct {
	App *bool `json:"app"`
}

// updateProjectAppHandler marks a project as an app, or as a project only.
func (api *API) updateProjectAppHandler(w http.ResponseWriter, r *http.Request) {
	request := projectAppRequest{}
	if !decodeSingleJSON(w, r, &request) {
		return
	}
	if request.App == nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "app is required")
		return
	}
	settings, ok := api.projects.(ProjectAppService)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "apps_unavailable", "apps are unavailable")
		return
	}
	updated, err := settings.UpdateApp(r.Context(), r.PathValue("id"), *request.App)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		}
		log.Printf("update project app flag %q: %v", r.PathValue("id"), err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(updated), "project")
}

type assistantModeRequest struct {
	AssistantMode json.RawMessage `json:"assistant_mode"`
}

// assistantModeInherit, or null, clears a project's own level: "Same as
// workspace" (W3).
const assistantModeInherit = "inherit"

// updateProjectAssistantModeHandler sets the level of Mayka's say in a
// project: Build everything (builds) or Ask first (assists) (ADR-041), or
// clears it (null or "inherit"), so it follows its workspace's, which
// outside a workspace is Ask first. The path and field keep ADR-027's name.
func (api *API) updateProjectAssistantModeHandler(w http.ResponseWriter, r *http.Request) {
	body := assistantModeRequest{}
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	var request struct{ AssistantMode project.AssistantMode }
	switch raw := strings.TrimSpace(string(body.AssistantMode)); raw {
	case "":
		writeError(w, http.StatusBadRequest, "invalid_assistant_mode", "assistant_mode is required: builds, assists, or null to follow the workspace")
		return
	case "null", `"` + assistantModeInherit + `"`:
		request.AssistantMode = project.AssistantModeUnset
	default:
		if json.Unmarshal(body.AssistantMode, &request.AssistantMode) != nil || !request.AssistantMode.IsValid() {
			writeError(w, http.StatusBadRequest, "invalid_assistant_mode", "assistant_mode must be builds, assists, or null to follow the workspace")
			return
		}
	}
	if _, ok := api.projects.(ProjectAssistantModeService); !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_mode_unavailable", "how much Mayka does here cannot be changed")
		return
	}
	updated, err := api.setAssistantMode(r.Context(), r.PathValue("id"), request.AssistantMode)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrInvalidAssistantMode):
			writeError(w, http.StatusBadRequest, "invalid_assistant_mode", "assistant_mode must be builds, assists, or null to follow the workspace")
		default:
			log.Printf("update project assistant mode %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(updated), "project")
}

// setAssistantMode sets a project's assistant mode, the level of Mayka's say
// (ADR-041), from the Project settings switcher or her set_say, or clears it
// (AssistantModeUnset) so it follows its workspace's. When the level that
// holds rises to Build everything, the project is handed to her (raised).
func (api *API) setAssistantMode(ctx context.Context, projectID string, mode project.AssistantMode) (project.Project, error) {
	settings, ok := api.projects.(ProjectAssistantModeService)
	if !ok {
		return project.Project{}, errAssistantModeUnavailable
	}
	before, err := api.projects.GetByID(ctx, projectID)
	if err != nil && !errors.Is(err, project.ErrNotFound) {
		log.Printf("read project %q before its assistant mode: %v", projectID, err)
	}
	updated, err := settings.UpdateAssistantMode(ctx, projectID, mode)
	if err == nil {
		updated = api.raised(ctx, before, updated)
	}
	return updated, err
}

// raised follows a change of the level of Mayka's say that holds in a
// project, however it changed: its own level, its workspace's, or a move
// into another workspace.
//
// When it rose to Build everything, the project is handed to her. Building
// everything runs on its own: runs go through to the merge gate and merge
// once every gate passes, as a new app's do, so no phase or merge waits on a
// user who handed the project over; and she takes it from here at once.
// That holds for the work already under way too: what waits for its merge
// to be approved merges now.
//
// When it fell back to Ask first, merges are the user's again, for what is
// under way as for what starts after.
func (api *API) raised(ctx context.Context, before, updated project.Project) project.Project {
	if before.BuildsEverything() && !updated.BuildsEverything() {
		if _, err := api.projects.UpdateMergePolicy(ctx, updated.ID, project.MergePolicyRequireUserApproval); err == nil {
			updated.MergePolicy = project.MergePolicyRequireUserApproval
		} else {
			log.Printf("have merges of project %q wait for the user: %v", updated.ID, err)
		}
		api.openWorkMerges(ctx, updated.ID, project.MergePolicyRequireUserApproval)
		return updated
	}
	if !updated.BuildsEverything() || before.BuildsEverything() {
		return updated
	}
	if _, autoErr := api.projects.UpdateAutonomyPolicy(ctx, updated.ID, project.AutonomyPolicyRunToCompletion); autoErr == nil {
		updated.AutonomyPolicy = project.AutonomyPolicyRunToCompletion
	} else {
		log.Printf("run project %q to completion: %v", updated.ID, autoErr)
	}
	if _, autoErr := api.projects.UpdateMergePolicy(ctx, updated.ID, project.MergePolicyAutoAfterGates); autoErr == nil {
		updated.MergePolicy = project.MergePolicyAutoAfterGates
		api.openWorkMerges(ctx, updated.ID, project.MergePolicyAutoAfterGates)
	} else {
		log.Printf("merge project %q after its gates: %v", updated.ID, autoErr)
	}
	api.handOverToAssistant(ctx, updated.ID)
	return updated
}

// openWorkMerges gives a project's work already under way the merge policy
// the project now has, and, when that merges by itself, merges what waits
// for approval now, one after another in the background, as the user's
// Merge would: what cannot merge yet (a check still runs) merges by itself
// once it can.
func (api *API) openWorkMerges(ctx context.Context, projectID string, policy project.MergePolicy) {
	store, ok := api.execution.(interface {
		SetOpenMergePolicy(context.Context, string, project.MergePolicy) ([]string, error)
	})
	if !ok {
		return
	}
	waiting, err := store.SetOpenMergePolicy(ctx, projectID, policy)
	if err != nil {
		log.Printf("set the merge policy of project %q's open work: %v", projectID, err)
		return
	}
	if policy != project.MergePolicyAutoAfterGates || len(waiting) == 0 || api.realWorkflow == nil {
		return
	}
	background := context.WithoutCancel(ctx)
	go func() {
		for _, runID := range waiting {
			_, waits, err := api.mergeRun(background, runID, runID+":merge-on-build-everything")
			if err == nil || waits != "" {
				// Merged, being brought up to date, or waiting on its
				// validation, after which it merges by itself.
				continue
			}
			// It cannot merge as it is: the workflow's own automatic merge
			// notes why as a blocker, which Mayka is woken to recover.
			if merger, ok := api.realWorkflow.(validatedMerger); ok {
				err = merger.MergeAfterValidation(background, runID)
			}
			if err != nil {
				log.Printf("merge run %q now that its project builds everything: %v", runID, err)
			}
		}
	}()
}

var errAssistantModeUnavailable = errors.New("how much Mayka does here cannot be changed")

func (api *API) updateProjectAutonomyPolicyHandler(w http.ResponseWriter, r *http.Request) {
	request := autonomyPolicyRequest{}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || ensureJSONEOF(decoder) != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return
	}
	updated, err := api.projects.UpdateAutonomyPolicy(r.Context(), r.PathValue("id"), request.AutonomyPolicy)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrInvalidAutonomyPolicy):
			writeError(w, http.StatusBadRequest, "invalid_autonomy_policy", "autonomy_policy must be review_each_phase or run_to_completion")
		default:
			log.Printf("update project autonomy policy %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(updated), "project")
}

func (api *API) updateProjectMergePolicyHandler(w http.ResponseWriter, r *http.Request) {
	request := mergePolicyRequest{}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || ensureJSONEOF(decoder) != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return
	}
	updated, err := api.projects.UpdateMergePolicy(r.Context(), r.PathValue("id"), request.MergePolicy)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrInvalidMergePolicy):
			writeError(w, http.StatusBadRequest, "invalid_merge_policy", "merge_policy must be require_user_approval or auto_after_gates")
		default:
			log.Printf("update project merge policy %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(updated), "project")
}

// updateProjectAgentProvidersHandler and updateProjectAgentSettingsHandler
// are deprecated (ADR-027): what they store is no longer a default for any
// work. They stay so older clients keep working.
func (api *API) updateProjectAgentProvidersHandler(w http.ResponseWriter, r *http.Request) {
	request := agentProvidersRequest{}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || ensureJSONEOF(decoder) != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return
	}
	providers, err := api.decodeAgentProviders(r.Context(), &request, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_agent_providers", "request must include lead and reviewer set to codex or claude")
		return
	}
	if api.modelCatalog != nil {
		storedProject, err := api.projects.GetByID(r.Context(), r.PathValue("id"))
		if err != nil {
			if errors.Is(err, project.ErrNotFound) {
				writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			} else {
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
			return
		}
		if err := api.modelCatalog.ValidateSelection(r.Context(), providers, storedProject.AgentModels); err != nil {
			writeModelSelectionError(w, err)
			return
		}
	}
	updated, err := api.projects.UpdateAgentProviders(r.Context(), r.PathValue("id"), providers)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrInvalidAgentProviders):
			writeError(w, http.StatusBadRequest, "invalid_agent_providers", "lead and reviewer providers must be codex or claude")
		default:
			log.Printf("update project agent providers %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(newProjectResponse(updated)); err != nil {
		log.Printf("encode project response: %v", err)
	}
}

// decodeAgentProviders resolves the requested agents and their providers.
// Each role needs an agent or a provider; a given provider must match the
// agent's. When agents are configured, the resolved agents must exist.
func (api *API) decodeAgentProviders(
	ctx context.Context,
	request *agentProvidersRequest,
	useDefaultsWhenOmitted bool,
) (project.AgentProviders, error) {
	if request == nil && useDefaultsWhenOmitted {
		request = &agentProvidersRequest{}
		defaults := project.DefaultAgentProviders()
		request.Lead, request.Reviewer = &defaults.Lead, &defaults.Reviewer
	}
	if request == nil {
		return project.AgentProviders{}, project.ErrInvalidAgentProviders
	}
	var providers project.AgentProviders
	var err error
	if providers.Lead, providers.LeadAgent, err = api.resolveAgent(ctx, request.Lead, request.LeadAgent); err != nil {
		return project.AgentProviders{}, err
	}
	if providers.Reviewer, providers.ReviewerAgent, err = api.resolveAgent(ctx, request.Reviewer, request.ReviewerAgent); err != nil {
		return project.AgentProviders{}, err
	}
	return providers.Normalize()
}

func decodeAgentModels(request *agentModelsRequest, useEmptyWhenOmitted bool) (project.AgentModels, error) {
	if request == nil && useEmptyWhenOmitted {
		return project.AgentModels{}, nil
	}
	if request == nil || request.Lead == nil || request.Reviewer == nil {
		return project.AgentModels{}, project.ErrInvalidAgentModels
	}
	models, err := (project.AgentModels{Lead: *request.Lead, Reviewer: *request.Reviewer}).Normalize()
	if err != nil || models.ValidateRequired() != nil {
		return project.AgentModels{}, project.ErrInvalidAgentModels
	}
	return models, nil
}

type agentSettingsRequest struct {
	AgentProviders agentProvidersRequest `json:"agent_providers"`
	AgentModels    agentModelsRequest    `json:"agent_models"`
}

func (api *API) updateProjectAgentSettingsHandler(w http.ResponseWriter, r *http.Request) {
	request := agentSettingsRequest{}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || ensureJSONEOF(decoder) != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return
	}
	providers, err := api.decodeAgentProviders(r.Context(), &request.AgentProviders, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_agent_providers", "agent_providers must include lead and reviewer set to codex or claude")
		return
	}
	models, err := decodeAgentModels(&request.AgentModels, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_agent_models", "agent_models must include explicit lead and reviewer model IDs")
		return
	}
	if api.modelCatalog != nil {
		if err := api.modelCatalog.ValidateSelection(r.Context(), providers, models); err != nil {
			writeModelSelectionError(w, err)
			return
		}
	}
	updater, ok := api.projects.(ProjectAgentSettingsUpdater)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "agent_models_unavailable", "project model settings are unavailable")
		return
	}
	updated, err := updater.UpdateAgentSettings(r.Context(), r.PathValue("id"), providers, models)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrInvalidAgentProviders):
			writeError(w, http.StatusBadRequest, "invalid_agent_providers", "lead and reviewer providers must be codex or claude")
		case errors.Is(err, project.ErrInvalidAgentModels):
			writeError(w, http.StatusBadRequest, "invalid_agent_models", "lead and reviewer models must be explicit model IDs")
		default:
			log.Printf("update project agent settings %q: %v", r.PathValue("id"), err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	writeJSON(w, http.StatusOK, newProjectResponse(updated), "project")
}

func writeModelSelectionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, modelcatalog.ErrCatalogUnavailable):
		writeError(w, http.StatusServiceUnavailable, "model_catalog_unavailable", "the selected worker model catalog is unavailable; refresh it and try again")
	case errors.Is(err, modelcatalog.ErrModelUnavailable):
		writeError(w, http.StatusBadRequest, "model_unavailable", "the selected exact model is not available from that role's worker")
	default:
		writeError(w, http.StatusBadRequest, "invalid_agent_models", "lead and reviewer models must be explicit model IDs")
	}
}

func decodeDialogueLimits(
	request *dialogueLimitsRequest,
	useDefaultsWhenOmitted bool,
) (project.DialogueLimits, error) {
	if request == nil && useDefaultsWhenOmitted {
		return project.DefaultDialogueLimits(), nil
	}
	if request == nil || request.PlanningRounds == nil || request.ImplementationReviewRounds == nil {
		return project.DialogueLimits{}, project.ErrInvalidDialogueLimits
	}
	limits := project.DialogueLimits{
		PlanningRounds:             *request.PlanningRounds,
		ImplementationReviewRounds: *request.ImplementationReviewRounds,
	}
	return limits, limits.Validate()
}

func (api *API) listProjectsHandler(w http.ResponseWriter, r *http.Request) {
	projects, err := api.projects.List(r.Context())
	if err != nil {
		log.Printf("list projects: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	response := make([]projectResponse, 0, len(projects))
	for _, storedProject := range projects {
		response = append(response, newProjectResponse(storedProject))
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encode project list response: %v", err)
	}
}

func (api *API) getProjectByIDHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	foundProject, err := api.projects.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(
				w,
				http.StatusNotFound,
				"project_not_found",
				"project not found",
			)
			return
		}
		log.Printf("get project %q: %v", id, err)

		writeError(
			w,
			http.StatusInternalServerError,
			"internal_error",
			"internal server error",
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(newProjectResponse(foundProject)); err != nil {
		log.Printf("encode project response: %v", err)
	}
}

func (api *API) bindForgejoRepositoryHandler(w http.ResponseWriter, r *http.Request) {
	request := bindForgejoRepositoryRequest{}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain valid JSON")
		return
	}
	projectID := r.PathValue("id")
	boundProject, err := api.projects.BindForgejoRepository(
		r.Context(), projectID, request.Owner, request.Name,
	)
	if err != nil {
		switch {
		case errors.Is(err, project.ErrNotFound):
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
		case errors.Is(err, project.ErrForgejoOwnerRequired):
			writeError(w, http.StatusBadRequest, "forgejo_owner_required", "Forgejo repository owner is required")
		case errors.Is(err, project.ErrForgejoRepositoryNameRequired):
			writeError(w, http.StatusBadRequest, "forgejo_repository_name_required", "Forgejo repository name is required")
		case errors.Is(err, project.ErrInvalidForgejoRepositoryCoordinate):
			writeError(w, http.StatusBadRequest, "invalid_forgejo_repository", "Forgejo repository owner and name must not contain slashes")
		case errors.Is(err, project.ErrForgejoRepositoryNotFound):
			writeError(w, http.StatusNotFound, "forgejo_repository_not_found", "Forgejo repository not found")
		case errors.Is(err, project.ErrForgejoRepositoryNotReady):
			writeError(w, http.StatusConflict, "forgejo_repository_not_ready", "Forgejo repository must be non-empty, unarchived, and have a default branch")
		case errors.Is(err, project.ErrForgejoRepositoryAlreadyBound):
			writeError(w, http.StatusConflict, "forgejo_repository_already_bound", "project already has a different Forgejo repository")
		case errors.Is(err, project.ErrForgejoUnavailable):
			writeError(w, http.StatusServiceUnavailable, "forgejo_unavailable", "Forgejo repository verification is unavailable")
		default:
			log.Printf("bind Forgejo repository to project %q: %v", projectID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(newProjectResponse(boundProject)); err != nil {
		log.Printf("encode bound project response: %v", err)
	}
}

func newProjectResponse(storedProject project.Project) projectResponse {
	agentProviders, err := storedProject.AgentProviders.NormalizeChosen()
	if err != nil {
		agentProviders = storedProject.AgentProviders
	}
	response := projectResponse{
		ID: storedProject.ID, Name: storedProject.Name,
		RecoveryPolicy: storedProject.RecoveryPolicy,
		MergePolicy:    storedProject.MergePolicy,
		AutonomyPolicy: storedProject.AutonomyPolicy,
		App:            storedProject.App,
		Imported:       storedProject.Imported,
		AssistantMode:  storedProject.Assistant(),
		GroupID:        storedProject.GroupID,
		DialogueLimits: dialogueLimitsResponse{
			PlanningRounds:             storedProject.DialogueLimits.PlanningRounds,
			ImplementationReviewRounds: storedProject.DialogueLimits.ImplementationReviewRounds,
		},
		AgentProviders: newAgentProvidersResponse(agentProviders),
		AgentModels: agentModelsResponse{
			Lead: storedProject.AgentModels.Lead, Reviewer: storedProject.AgentModels.Reviewer,
		},
		RepositoryStatus: "needs_setup",
		CreatedAt:        storedProject.CreatedAt,
	}
	if own := storedProject.AssistantMode; own.IsValid() {
		response.OwnAssistantMode = &own
	}
	if storedProject.ForgejoRepository != nil {
		response.RepositoryStatus = "ready"
		response.ForgejoRepository = &forgejoRepositoryResponse{
			Owner:         storedProject.ForgejoRepository.Owner,
			Name:          storedProject.ForgejoRepository.Name,
			DefaultBranch: storedProject.ForgejoRepository.DefaultBranch,
			BoundAt:       storedProject.ForgejoRepository.BoundAt,
		}
	}
	return response
}

// resolveAgent returns an agent and its provider from an agent ID, a provider
// (naming its migrated agent), or both, which must then agree.
func (api *API) resolveAgent(
	ctx context.Context,
	provider *project.AgentProvider,
	agentID *string,
) (project.AgentProvider, string, error) {
	var resolvedProvider project.AgentProvider
	var resolvedAgent string
	if provider != nil {
		resolvedProvider = *provider
		resolvedAgent = string(*provider)
	}
	if agentID != nil {
		resolvedAgent = strings.TrimSpace(*agentID)
	}
	if resolvedAgent == "" {
		return "", "", project.ErrInvalidAgentProviders
	}
	if api.agents == nil {
		if resolvedProvider == "" {
			return "", "", project.ErrInvalidAgentProviders
		}
		return resolvedProvider, resolvedAgent, nil
	}
	stored, err := api.agents.Get(ctx, resolvedAgent)
	if errors.Is(err, agent.ErrNotFound) || errors.Is(err, agent.ErrInvalid) {
		return "", "", fmt.Errorf("%w: agent %q does not exist", project.ErrInvalidAgentProviders, resolvedAgent)
	}
	if err != nil {
		return "", "", err
	}
	if resolvedProvider != "" && resolvedProvider != stored.Provider {
		return "", "", fmt.Errorf("%w: agent %q uses %s", project.ErrInvalidAgentProviders, resolvedAgent, stored.Provider)
	}
	return stored.Provider, stored.ID, nil
}
