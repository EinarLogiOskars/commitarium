package httpapi

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/projectdeletion"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workflow"
	"github.com/EinarLogiOskars/commitarium/internal/workorder"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

type ProjectService interface {
	Create(ctx context.Context, name string, recoveryPolicy project.RecoveryPolicy, dialogueLimits project.DialogueLimits, agentProviders project.AgentProviders, mergePolicy project.MergePolicy, autonomyPolicy ...project.AutonomyPolicy) (project.Project, error)
	GetByID(ctx context.Context, id string) (project.Project, error)
	List(ctx context.Context) ([]project.Project, error)
	UpdateAgentProviders(ctx context.Context, projectID string, providers project.AgentProviders) (project.Project, error)
	UpdateMergePolicy(ctx context.Context, projectID string, policy project.MergePolicy) (project.Project, error)
	UpdateAutonomyPolicy(ctx context.Context, projectID string, policy project.AutonomyPolicy) (project.Project, error)
	BindForgejoRepository(ctx context.Context, projectID, owner, name string) (project.Project, error)
	GetRepositoryOverview(ctx context.Context, projectID string) (project.RepositoryOverview, error)
}

// ProjectAppService marks projects as apps (APPS_PLAN.md) and renames them.
type ProjectAppService interface {
	UpdateApp(ctx context.Context, projectID string, app bool) (project.Project, error)
	Rename(ctx context.Context, projectID, name string) (project.Project, error)
}

// ProjectAssistantModeService sets how the assistant works in a project
// (ADR-027).
type ProjectAssistantModeService interface {
	UpdateAssistantMode(ctx context.Context, projectID string, mode project.AssistantMode) (project.Project, error)
}

type ProjectAgentModelCreator interface {
	CreateWithAgentModels(ctx context.Context, name string, recoveryPolicy project.RecoveryPolicy, dialogueLimits project.DialogueLimits, agentProviders project.AgentProviders, agentModels project.AgentModels, mergePolicy project.MergePolicy, autonomyPolicy ...project.AutonomyPolicy) (project.Project, error)
}

type ProvisionedProjectCreator interface {
	CreateProvisionedWithAgentModels(
		ctx context.Context,
		requestKey string,
		name string,
		recoveryPolicy project.RecoveryPolicy,
		dialogueLimits project.DialogueLimits,
		agentProviders project.AgentProviders,
		agentModels project.AgentModels,
		mergePolicy project.MergePolicy,
		autonomyPolicy ...project.AutonomyPolicy,
	) (project.Project, error)
}

type ProjectRepositoryProvisioner interface {
	ProvisionForgejoRepository(ctx context.Context, projectID string) (project.Project, error)
}

type ProjectAgentSettingsUpdater interface {
	UpdateAgentSettings(ctx context.Context, projectID string, providers project.AgentProviders, models project.AgentModels) (project.Project, error)
}

type ProjectImporter interface {
	Import(ctx context.Context, spec project.ImportSpec, bundle io.Reader) (project.Project, bool, error)
}

type FeatureService interface {
	Create(
		ctx context.Context,
		projectID string,
		title string,
		description string,
		overrides feature.SettingsOverrides,
	) (feature.Feature, error)
	GetByID(
		ctx context.Context,
		projectID string,
		id string,
	) (feature.Feature, error)
	List(ctx context.Context, projectID string) ([]feature.Feature, error)
}

type WorkflowService interface {
	TransitionFeature(
		ctx context.Context,
		featureID string,
		state feature.State,
		actor workflow.Actor,
		idempotencyKey string,
	) (workflow.Event, error)
	EventsForFeature(
		ctx context.Context,
		featureID string,
	) ([]workflow.Event, error)
	SubscribeFeatureEvents(featureID string) (<-chan workflow.Event, func())
}

type FeatureArtifactService interface {
	GetFeatureArtifact(context.Context, string, featureartifact.Kind) (workflow.FeatureArtifact, error)
	TransitionImplementationPlanStep(context.Context, string, int, string, featureartifact.StepStatus, string, workflow.Actor, string) (workflow.FeatureArtifact, error)
}

type HandoffBriefService interface {
	PutHandoffBrief(context.Context, string, int, featureartifact.HandoffBrief, workflow.Actor, string) (workflow.FeatureArtifact, error)
}

type ExecutionService interface {
	GetRun(ctx context.Context, id string) (execution.Run, error)
	RunsForFeature(ctx context.Context, featureID string) ([]execution.Run, error)
	SessionsForRun(ctx context.Context, runID string) ([]execution.Session, error)
	GetSession(ctx context.Context, id string) (execution.Session, error)
	EventsForSession(ctx context.Context, sessionID string) ([]execution.Event, error)
	SubscribeSessionEvents(sessionID string) (<-chan execution.Event, func())
	SubscribeSessionPreviews(sessionID string) (<-chan execution.MessagePreview, func())
	PlanningMessagesForRun(ctx context.Context, runID string) ([]execution.PlanningMessage, error)
	SubscribePlanningMessages(runID string) (<-chan execution.PlanningMessage, func())
	GetLatestIntervention(ctx context.Context, runID string) (execution.Intervention, error)
	InterventionTargetsForRun(ctx context.Context, runID string) ([]execution.InterventionTarget, error)
}

type RunStarter interface {
	Start(
		ctx context.Context,
		runID string,
		projectID string,
		featureID string,
		goal string,
		dialogueLimits project.DialogueLimits,
		agentProviders project.AgentProviders,
		mergePolicy project.MergePolicy,
		autonomyPolicy ...project.AutonomyPolicy,
	) (execution.Run, bool, error)
}

type ModelRunStarter interface {
	StartWithModels(
		ctx context.Context,
		runID string,
		projectID string,
		featureID string,
		goal string,
		dialogueLimits project.DialogueLimits,
		agentProviders project.AgentProviders,
		agentModels project.AgentModels,
		mergePolicy project.MergePolicy,
		autonomyPolicy ...project.AutonomyPolicy,
	) (execution.Run, bool, error)
}

type SessionController interface {
	SendCommand(
		ctx context.Context,
		sessionID string,
		command worker.Command,
	) (execution.Command, error)
}

type WorkspaceService interface {
	Get(ctx context.Context, projectID, featureID string) (workspace.Workspace, error)
	GetCompletedHandoff(ctx context.Context, projectID, featureID string) (workspace.Workspace, error)
	GetProjectHandoff(ctx context.Context, projectID string) (workspace.ProjectHandoff, error)
	MergedVersions(ctx context.Context, projectID string) (workspace.MergedVersions, error)
	Prepare(
		ctx context.Context,
		projectID string,
		featureID string,
	) (workspace.Workspace, bool, error)
}

type FeatureDeletionService interface {
	Delete(ctx context.Context, projectID, featureID string) (workorder.Result, error)
	ForceDelete(ctx context.Context, projectID, featureID, requestKey string) (workorder.Result, error)
}

type ProjectDeletionService interface {
	Delete(ctx context.Context, projectID, idempotencyKey string, force bool) (projectdeletion.Result, error)
}

type ModelCatalogService interface {
	List(context.Context) []modelcatalog.Catalog
	Refresh(context.Context) ([]modelcatalog.Catalog, error)
	ValidateSelection(context.Context, project.AgentProviders, project.AgentModels) error
}

type ToolchainService interface {
	Get(context.Context, string) (toolchain.Manifest, error)
	Configure(context.Context, string, toolchain.Manifest) (toolchain.Manifest, error)
	Detect(context.Context, string) (toolchain.Suggestion, error)
}

type ToolchainAssistantService interface {
	Start(context.Context, string, string, string, string, toolchain.AssistantPurpose, string) (toolchain.AssistantSession, bool, error)
	Get(context.Context, string, string) (toolchain.AssistantSession, error)
	Reply(context.Context, string, string, string, string) (toolchain.AssistantSession, bool, error)
	Apply(context.Context, string, string) (toolchain.Manifest, error)
}

type ProjectEnvironmentService interface {
	Get(context.Context, string) (projectenvironment.Request, error)
	ListByProject(context.Context, string) ([]projectenvironment.Request, error)
	Approve(context.Context, string) (projectenvironment.Request, bool, error)
	Reject(context.Context, string, string) (projectenvironment.Request, bool, error)
	BeginProvisioning(context.Context, string, string) (projectenvironment.Request, bool, error)
	Complete(context.Context, string, map[string]string) (projectenvironment.Request, bool, error)
	Fail(context.Context, string, string) (projectenvironment.Request, bool, error)
	ApprovedPackages(context.Context) ([]string, error)
}

// FeatureUsageService totals provider token usage for a work order.
type FeatureUsageService interface {
	FeatureAttemptUsage(ctx context.Context, featureID string) ([]execution.RoleAttemptUsage, error)
}

type ValidationService interface {
	Configure(context.Context, string, []string) (validation.Config, error)
	Disable(context.Context, string) (bool, error)
	GetConfig(context.Context, string) (validation.Config, error)
	GetJob(context.Context, string) (validation.Job, error)
	JobsForRun(context.Context, string) ([]validation.Job, error)
	Claim(context.Context, string) (validation.Job, bool, error)
	Complete(context.Context, string, []validation.CommandResult, string) (validation.Job, bool, error)
	Retry(context.Context, string) (validation.Job, bool, error)
}

type validationJobEnsurer interface {
	EnsureValidationJob(context.Context, string) (validation.Job, bool, error)
}

type RealWorkflowStarter interface {
	StartPlanningReview(
		ctx context.Context,
		runID string,
		idempotencyKey string,
	) (execution.Run, bool, error)
	StartPlanningRound(
		ctx context.Context,
		runID string,
		idempotencyKey string,
	) (execution.Run, bool, error)
	StartImplementation(
		ctx context.Context,
		runID string,
		idempotencyKey string,
	) (execution.Run, bool, error)
	Merge(ctx context.Context, runID string, idempotencyKey string) (execution.Run, bool, error)
	Pause(ctx context.Context, runID string, actionID string) (execution.Run, bool, error)
	Resume(ctx context.Context, runID string, actionID string) (execution.Run, bool, error)
	RecoverBlocker(ctx context.Context, runID string, actionID string) (execution.Run, bool, error)
	QueueIntervention(ctx context.Context, runID, interventionID string, target worker.Role, message string) (execution.Intervention, bool, error)
}

type API struct {
	// previewSetup serializes starting background preview setups and fixes.
	previewSetup sync.Mutex
	// How far the host's download of the voice service is (voice.go).
	voiceDownload voiceDownload
	// previewFixSessions serializes opening a session that fixes a preview
	// per Idempotency-Key, so a retry finds the session its first try opened.
	previewFixSessions keyedLocks
	// bringIns serializes bringing in one local commit, so a second click
	// finds the work order the first created.
	bringIns keyedLocks
	// buildsOn keeps what each work order builds on (TECH_TREE_PLAN.md, T1);
	// nil keeps nothing.
	buildsOn BuildsOnService
	// workspaceCards serializes approving one workspace card, so a double
	// click creates one workspace.
	workspaceCards keyedLocks
	// previewReports is the last commit the host reported failing, by
	// project and target (reportedBefore).
	previewReportsMu   sync.Mutex
	previewReports     map[string]string
	projects           ProjectService
	projectImporter    ProjectImporter
	features           FeatureService
	workflow           WorkflowService
	artifacts          FeatureArtifactService
	execution          ExecutionService
	controller         SessionController
	starter            RunStarter
	workspaces         WorkspaceService
	realWorkflow       RealWorkflowStarter
	featureDeletion    FeatureDeletionService
	projectDeletion    ProjectDeletionService
	modelCatalog       ModelCatalogService
	toolchains         ToolchainService
	toolchainAssistant ToolchainAssistantService
	environments       ProjectEnvironmentService
	validations        ValidationService
	previewChecks      PreviewCheckService
	usage              FeatureUsageService
	assistant          WorkOrderAssistant
	agents             AgentService
	visions            VisionService
	conversations      ConversationService
	modelGuide         ModelGuideService
	projectUsage       ProjectUsageService
	agentUsage         AgentUsageService
	marketplace        MarketplaceService
	releases           ReleaseService
	installs           InstallService
	documents          DocumentService
	outputs            OutputService
	testAccounts       TestAccountService
	testPreviews       TestPreviewService
	groups             GroupService
	// now is the API's clock; nil is time.Now.
	now func() time.Time
	// mux serves the API's own routes, for actions that reuse them.
	mux http.Handler
}

func New(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
) http.Handler {
	return newAPI(projects, features, workflow, executionService, controller, starter, nil, nil, nil, nil)
}

func NewWithWorkspaceService(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
	workspaces WorkspaceService,
) http.Handler {
	return newAPI(
		projects, features, workflow, executionService, controller, starter, workspaces, nil, nil, nil,
	)
}

func NewWithWorkspaceAndRealWorkflowService(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
	workspaces WorkspaceService,
	realWorkflow RealWorkflowStarter,
) http.Handler {
	return newAPI(
		projects, features, workflow, executionService, controller, starter,
		workspaces, realWorkflow, nil, nil,
	)
}

func NewWithWorkspaceRealWorkflowAndDeletionService(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
	workspaces WorkspaceService,
	realWorkflow RealWorkflowStarter,
	featureDeletion FeatureDeletionService,
) http.Handler {
	return newAPI(
		projects, features, workflow, executionService, controller, starter,
		workspaces, realWorkflow, featureDeletion, nil,
	)
}

func NewWithWorkspaceRealWorkflowDeletionAndModels(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
	workspaces WorkspaceService,
	realWorkflow RealWorkflowStarter,
	featureDeletion FeatureDeletionService,
	modelCatalog ModelCatalogService,
	toolchains ToolchainService,
	toolchainAssistant ToolchainAssistantService,
	additional ...any,
) http.Handler {
	extras := []any{toolchains, toolchainAssistant}
	extras = append(extras, additional...)
	return newAPI(
		projects, features, workflow, executionService, controller, starter,
		workspaces, realWorkflow, featureDeletion, modelCatalog, extras...,
	)
}

// BuildsOnService keeps what each work order builds on, as Mayka named it
// (TECH_TREE_PLAN.md, T1).
type BuildsOnService interface {
	SetBuildsOn(ctx context.Context, featureID string, entries []string) error
	BuildsOnByProject(ctx context.Context, projectID string) (map[string][]string, error)
}

func newAPI(
	projects ProjectService,
	features FeatureService,
	workflow WorkflowService,
	executionService ExecutionService,
	controller SessionController,
	starter RunStarter,
	workspaces WorkspaceService,
	realWorkflow RealWorkflowStarter,
	featureDeletion FeatureDeletionService,
	modelCatalog ModelCatalogService,
	extras ...any,
) http.Handler {
	var toolchainService ToolchainService
	var toolchainAssistant ToolchainAssistantService
	var projectDeletion ProjectDeletionService
	var environments ProjectEnvironmentService
	var validations ValidationService
	var previewChecks PreviewCheckService
	var usage FeatureUsageService
	var workOrderAssistant WorkOrderAssistant
	var agents AgentService
	var visions VisionService
	var assistantConversations ConversationService
	var agentUsage AgentUsageService
	var marketplaceService MarketplaceService
	var releaseService ReleaseService
	var installService InstallService
	var modelGuide ModelGuideService
	var projectUsage ProjectUsageService
	var documentService DocumentService
	var outputService OutputService
	var testAccountService TestAccountService
	var testPreviewService TestPreviewService
	var groupService GroupService
	var buildsOn BuildsOnService
	for _, extra := range extras {
		if typed, ok := extra.(ProjectUsageService); ok {
			projectUsage = typed
		}
		if typed, ok := extra.(BuildsOnService); ok {
			buildsOn = typed
		}
		switch typed := extra.(type) {
		case GroupService:
			groupService = typed
		case TestPreviewService:
			testPreviewService = typed
		case TestAccountService:
			testAccountService = typed
		case OutputService:
			outputService = typed
		case DocumentService:
			documentService = typed
		case ModelGuideService:
			modelGuide = typed
		case PreviewCheckService:
			previewChecks = typed
		case InstallService:
			installService = typed
		case ReleaseService:
			releaseService = typed
		case MarketplaceService:
			marketplaceService = typed
		case AgentUsageService:
			agentUsage = typed
		case ConversationService:
			assistantConversations = typed
		case VisionService:
			visions = typed
		case AgentService:
			agents = typed
		case WorkOrderAssistant:
			workOrderAssistant = typed
		case FeatureUsageService:
			usage = typed
		case ToolchainService:
			toolchainService = typed
		case ToolchainAssistantService:
			toolchainAssistant = typed
		case ProjectDeletionService:
			projectDeletion = typed
		case ProjectEnvironmentService:
			environments = typed
		case ValidationService:
			validations = typed
		}
	}
	api := &API{
		buildsOn:           buildsOn,
		projects:           projects,
		features:           features,
		workflow:           workflow,
		execution:          executionService,
		controller:         controller,
		starter:            starter,
		workspaces:         workspaces,
		realWorkflow:       realWorkflow,
		featureDeletion:    featureDeletion,
		projectDeletion:    projectDeletion,
		modelCatalog:       modelCatalog,
		toolchains:         toolchainService,
		toolchainAssistant: toolchainAssistant,
		environments:       environments,
		validations:        validations,
		previewChecks:      previewChecks,
		usage:              usage,
		assistant:          workOrderAssistant,
		agents:             agents,
		visions:            visions,
		conversations:      assistantConversations,
		modelGuide:         modelGuide,
		projectUsage:       projectUsage,
		agentUsage:         agentUsage,
		marketplace:        marketplaceService,
		releases:           releaseService,
		installs:           installService,
		documents:          documentService,
		outputs:            outputService,
		testAccounts:       testAccountService,
		testPreviews:       testPreviewService,
		groups:             groupService,
	}
	api.artifacts, _ = workflow.(FeatureArtifactService)
	api.projectImporter, _ = projects.(ProjectImporter)

	mux := http.NewServeMux()
	api.mux = mux
	mux.HandleFunc("GET /health", api.healthHandler)
	if marketplaceService != nil {
		api.registerMarketplaceRoutes(mux)
	}
	if releaseService != nil {
		api.registerReleaseRoutes(mux)
	}
	if documentService != nil {
		api.registerDocumentRoutes(mux)
	}
	if outputService != nil {
		api.registerOutputRoutes(mux)
	}
	if testPreviewService != nil {
		api.registerTestPreviewRoutes(mux)
	}
	if groupService != nil && projects != nil {
		api.registerGroupRoutes(mux)
	}
	if testAccountService != nil {
		api.registerTestAccountRoutes(mux)
	}
	if marketplaceService != nil && installService != nil {
		api.registerMarketplaceAppRoutes(mux)
	}
	if visions != nil && projects != nil && features != nil {
		mux.HandleFunc("GET /api/v1/projects/{id}/vision", api.getVisionHandler)
		mux.HandleFunc("PUT /api/v1/projects/{id}/vision", api.saveVisionHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/design", api.getDesignBriefHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/assistant", api.startVisionHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/vision/assistant", api.openVisionSessionHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/vision/assistant/{sessionID}", api.getVisionSessionHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/assistant/{sessionID}/messages", api.replyVisionHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/items/{itemID}/work-order", api.startVisionWorkOrderHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/items", api.addVisionItemHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/begin", api.beginVisionHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/vision/plans", api.getPlansHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/plans", api.writePlanHandler)
		mux.HandleFunc("PUT /api/v1/projects/{id}/vision/plans/{planID}", api.writePlanHandler)
		mux.HandleFunc("DELETE /api/v1/projects/{id}/vision/plans/{planID}", api.deletePlanHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/vision/plans/{planID}/build", api.buildPlanHandler)
	}
	if assistantConversations != nil && projects != nil && features != nil {
		mux.HandleFunc("GET /api/v1/assistant/settings", api.getAssistantSettingsHandler)
		mux.HandleFunc("PUT /api/v1/assistant/settings", api.saveAssistantSettingsHandler)
		mux.HandleFunc("GET /api/v1/assistant/conversations/{scope}", api.getConversationHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/messages", api.sendConversationHandler)
		mux.HandleFunc("POST /api/v1/voice/speech", api.speechHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/retry", api.retryConversationTurnHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/messages/{messageID}/questions/{questionID}/answer",
			api.answerQuestionHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/messages/{messageID}/answers", api.answerQuestionsHandler)
		mux.HandleFunc("PUT /api/v1/assistant/conversations/{scope}/notes", api.saveConversationNotesHandler)
		mux.HandleFunc("PUT /api/v1/assistant/conversations/{scope}/focus", api.setConversationFocusHandler)
		mux.HandleFunc("DELETE /api/v1/assistant/conversations/{scope}/focus", api.setConversationFocusHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/actions/{actionID}/approve", api.approveConversationActionHandler)
		mux.HandleFunc("POST "+actRoute, api.actHandler)
		mux.HandleFunc("POST "+lookupRoute, api.lookUpHandler)
		mux.HandleFunc("POST "+sayRoute, api.sayAloudHandler)
		mux.HandleFunc("POST /api/v1/voice/text", api.voiceTextHandler)
		mux.HandleFunc("GET /api/v1/voice", api.voiceChoiceHandler)
		mux.HandleFunc("GET /api/v1/voice/download", api.voiceDownloadHandler)
		mux.HandleFunc("POST /api/v1/voice/download", api.voiceDownloadHandler)
		mux.HandleFunc("GET /api/v1/voice/hearing", api.hearingHandler)
		mux.HandleFunc("POST /api/v1/voice/hearing", api.hearingHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/actions/{actionID}/dismiss", api.dismissConversationActionHandler)
		mux.HandleFunc("GET /api/v1/assistant/autopilot", api.listAutopilotHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/launch", api.startLaunchHandler)
		mux.HandleFunc("POST /api/v1/assistant/conversations/{scope}/autopilot", api.startAutopilotHandler)
		mux.HandleFunc("DELETE /api/v1/assistant/conversations/{scope}/autopilot", api.stopAutopilotHandler)
		mux.HandleFunc("PUT /api/v1/server/facts", api.reportServerFactsHandler)
		if actions, ok := assistantConversations.(ServerActionService); ok {
			api.registerServerActionRoutes(mux, actions)
		}
		api.registerChatRoutes(mux)
		api.registerMemoryRoutes(mux)
	}
	if toolchainService != nil && projects != nil && features != nil {
		mux.HandleFunc("POST /api/v1/projects/{id}/setup", api.setUpProjectHandler)
	}
	if projects != nil && features != nil && executionService != nil {
		mux.HandleFunc("GET /api/v1/attention", api.listAttentionHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/agents-at-work", api.agentsAtWorkHandler)
		mux.HandleFunc("GET /api/v1/agents-at-work", api.looseAgentsAtWorkHandler)
	}
	if modelGuide != nil {
		mux.HandleFunc("GET /api/v1/model-guide", api.getModelGuideHandler)
		mux.HandleFunc("PUT /api/v1/model-guide/overrides/{model}", api.setModelGuideTierHandler)
		mux.HandleFunc("DELETE /api/v1/model-guide/overrides/{model}", api.resetModelGuideTierHandler)
	}
	if modelCatalog != nil {
		mux.HandleFunc("GET /api/v1/models", api.listModelsHandler)
		mux.HandleFunc("POST /api/v1/models/refresh", api.refreshModelsHandler)
	}
	if toolchainService != nil {
		mux.HandleFunc("GET /api/v1/toolchain-presets", api.listToolchainPresetsHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/toolchain", api.getProjectToolchainHandler)
		mux.HandleFunc("PUT /api/v1/projects/{id}/toolchain", api.configureProjectToolchainHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/toolchain/detect", api.detectProjectToolchainHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/preview-setup", api.startPreviewSetupHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/preview-setup/failed", api.previewFailedHandler)
	}
	if projects != nil && features != nil {
		mux.HandleFunc("GET /api/v1/host/projects", api.hostProjectsHandler)
	}
	if projects != nil {
		mux.HandleFunc("POST /api/v1/projects/{id}/preview-failure", api.reportPreviewFailureHandler)
		mux.HandleFunc("PUT /api/v1/projects/{id}/deployment", api.reportDeploymentHandler)
	}
	if previewChecks != nil && features != nil && executionService != nil {
		mux.HandleFunc("GET /api/v1/preview-checks/pending", api.listPendingPreviewChecksHandler)
		mux.HandleFunc("POST /api/v1/preview-checks/{id}/claim", api.claimPreviewCheckHandler)
		mux.HandleFunc("POST /api/v1/preview-checks/{id}/complete", api.completePreviewCheckHandler)
		mux.HandleFunc("GET /api/v1/projects/{projectID}/features/{id}/preview-checks", api.listFeaturePreviewChecksHandler)
	}
	if toolchainAssistant != nil {
		mux.HandleFunc("POST /api/v1/projects/{id}/toolchain/assistant-sessions", api.startToolchainAssistantHandler)
		mux.HandleFunc("GET /api/v1/projects/{id}/toolchain/assistant-sessions/{sessionID}", api.getToolchainAssistantHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/toolchain/assistant-sessions/{sessionID}/messages", api.replyToolchainAssistantHandler)
		mux.HandleFunc("POST /api/v1/projects/{id}/toolchain/assistant-sessions/{sessionID}/apply", api.applyToolchainAssistantHandler)
	}
	if environments != nil {
		mux.HandleFunc("GET /api/v1/projects/{id}/environment-requests", api.listEnvironmentRequestsHandler)
		mux.HandleFunc("GET /api/v1/environment-requests/{id}", api.getEnvironmentRequestHandler)
		mux.HandleFunc("POST /api/v1/environment-requests/{id}/approve", api.approveEnvironmentRequestHandler)
		mux.HandleFunc("POST /api/v1/environment-requests/{id}/reject", api.rejectEnvironmentRequestHandler)
		mux.HandleFunc("POST /api/v1/environment-requests/{id}/provision", api.beginEnvironmentProvisioningHandler)
		mux.HandleFunc("POST /api/v1/environment-requests/{id}/complete", api.completeEnvironmentProvisioningHandler)
		mux.HandleFunc("POST /api/v1/environment-requests/{id}/fail", api.failEnvironmentProvisioningHandler)
		mux.HandleFunc("GET /api/v1/environment/approved-packages", api.approvedEnvironmentPackagesHandler)
	}
	if validations != nil {
		mux.HandleFunc("GET /api/v1/projects/{id}/validation", api.getValidationConfigHandler)
		mux.HandleFunc("PUT /api/v1/projects/{id}/validation", api.configureValidationHandler)
		mux.HandleFunc("DELETE /api/v1/projects/{id}/validation", api.disableValidationHandler)
		mux.HandleFunc("GET /api/v1/runs/{id}/validation-jobs", api.listValidationJobsHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/validation-jobs", api.ensureValidationJobHandler)
		mux.HandleFunc("GET /api/v1/validation-jobs/{id}", api.getValidationJobHandler)
		mux.HandleFunc("POST /api/v1/validation-jobs/{id}/claim", api.claimValidationJobHandler)
		mux.HandleFunc("POST /api/v1/validation-jobs/{id}/complete", api.completeValidationJobHandler)
		mux.HandleFunc("POST /api/v1/validation-jobs/{id}/retry", api.retryValidationJobHandler)
	}
	mux.HandleFunc(
		"POST /api/v1/projects",
		api.createProjectHandler,
	)
	if api.projectImporter != nil {
		mux.HandleFunc(
			"PUT /api/v1/project-imports/{importID}",
			api.importProjectHandler,
		)
	}
	mux.HandleFunc(
		"POST /api/v1/projects/{id}/first-look",
		api.firstLookHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects",
		api.listProjectsHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{id}",
		api.getProjectByIDHandler,
	)
	if projectDeletion != nil {
		mux.HandleFunc(
			"DELETE /api/v1/projects/{id}",
			api.deleteProjectHandler,
		)
	}
	mux.HandleFunc(
		"GET /api/v1/projects/{id}/repository-overview",
		api.getProjectRepositoryOverviewHandler,
	)
	mux.HandleFunc(
		"PUT /api/v1/projects/{id}/agent-providers",
		api.updateProjectAgentProvidersHandler,
	)
	mux.HandleFunc(
		"PUT /api/v1/projects/{id}/agent-settings",
		api.updateProjectAgentSettingsHandler,
	)
	mux.HandleFunc(
		"PUT /api/v1/projects/{id}/merge-policy",
		api.updateProjectMergePolicyHandler,
	)
	mux.HandleFunc(
		"PUT /api/v1/projects/{id}/autonomy-policy",
		api.updateProjectAutonomyPolicyHandler,
	)
	mux.HandleFunc("PUT /api/v1/projects/{id}/app", api.updateProjectAppHandler)
	mux.HandleFunc("PUT /api/v1/projects/{id}/assistant-mode", api.updateProjectAssistantModeHandler)
	mux.HandleFunc("PUT /api/v1/projects/{id}/name", api.renameProjectHandler)
	mux.HandleFunc(
		"PUT /api/v1/projects/{id}/forgejo-repository",
		api.bindForgejoRepositoryHandler,
	)
	if _, ok := projects.(ProjectRepositoryProvisioner); ok {
		mux.HandleFunc(
			"POST /api/v1/projects/{id}/forgejo-repository",
			api.provisionForgejoRepositoryHandler,
		)
	}
	mux.HandleFunc(
		"POST /api/v1/projects/{projectID}/features",
		api.createFeatureHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{projectID}/features",
		api.listFeaturesHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{projectID}/features/{id}",
		api.getFeatureByIDHandler,
	)
	mux.HandleFunc(
		"PATCH /api/v1/projects/{projectID}/features/{id}",
		api.renameFeatureHandler,
	)
	mux.HandleFunc(
		"POST /api/v1/projects/{projectID}/features/{id}/messages",
		api.sendSessionMessageHandler,
	)
	mux.HandleFunc(
		"POST /api/v1/projects/{projectID}/features/{id}/finish",
		api.finishSessionHandler,
	)
	mux.HandleFunc("POST /api/v1/projects/{id}/preview-fix-session", api.previewFixSessionHandler)
	if featureDeletion != nil {
		mux.HandleFunc(
			"DELETE /api/v1/projects/{projectID}/features/{id}",
			api.deleteFeatureHandler,
		)
		mux.HandleFunc(
			"POST /api/v1/projects/{projectID}/features/{id}/return-to-ready",
			api.returnToReadyHandler,
		)
		mux.HandleFunc(
			"POST /api/v1/projects/{projectID}/features/{id}/close",
			api.closeWorkOrderHandler,
		)
	}
	mux.HandleFunc(
		"POST /api/v1/projects/{projectID}/features/{id}/transitions",
		api.transitionFeatureHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{projectID}/features/{id}/events",
		api.getFeatureEventsHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{projectID}/features/{id}/events/stream",
		api.streamFeatureEventsHandler,
	)
	if api.artifacts != nil {
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/features/{id}/artifacts/{kind}",
			api.getFeatureArtifactHandler,
		)
		if _, ok := api.artifacts.(HandoffBriefService); ok {
			mux.HandleFunc(
				"PUT /api/v1/projects/{projectID}/features/{id}/artifacts/handoff_brief",
				api.putHandoffBriefArtifactHandler,
			)
		}
		mux.HandleFunc(
			"POST /api/v1/projects/{projectID}/features/{id}/implementation-plan/steps/{stepID}/transitions",
			api.transitionImplementationPlanStepHandler,
		)
	}
	mux.HandleFunc(
		"POST /api/v1/projects/{projectID}/features/{id}/runs",
		api.startRunHandler,
	)
	mux.HandleFunc(
		"GET /api/v1/projects/{projectID}/features/{id}/runs",
		api.listFeatureRunsHandler,
	)
	if agents != nil {
		mux.HandleFunc("GET /api/v1/agents", api.listAgentsHandler)
		mux.HandleFunc("GET /api/v1/agents/limits", api.agentLimitsHandler)
		mux.HandleFunc("GET /api/v1/agents/usage", api.agentUsageHandler)
		mux.HandleFunc("GET /api/v1/work-choice/suggestion", api.workSuggestionHandler)
		mux.HandleFunc("POST /api/v1/agents", api.createAgentHandler)
		mux.HandleFunc("PATCH /api/v1/agents/{id}", api.renameAgentHandler)
		mux.HandleFunc("DELETE /api/v1/agents/{id}", api.deleteAgentHandler)
	}
	if workOrderAssistant != nil {
		mux.HandleFunc("POST /api/v1/projects/{projectID}/features/{id}/assistant", api.startAssistantHandler)
		mux.HandleFunc("GET /api/v1/projects/{projectID}/features/{id}/assistant", api.getAssistantHandler)
		mux.HandleFunc("POST /api/v1/projects/{projectID}/features/{id}/assistant/messages", api.replyAssistantHandler)
		mux.HandleFunc("POST /api/v1/projects/{projectID}/features/{id}/accept", api.acceptBriefHandler)
		mux.HandleFunc("POST /api/v1/projects/{projectID}/features/{id}/reopen", api.reopenWorkOrderHandler)
	}
	if usage != nil {
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/features/{id}/usage",
			api.getFeatureUsageHandler,
		)
	}
	if projectUsage != nil {
		mux.HandleFunc("GET /api/v1/projects/{projectID}/usage", api.getProjectUsageHandler)
	}
	if workspaces != nil {
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/handoff",
			api.getProjectHandoffHandler,
		)
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/merged-versions",
			api.getMergedVersionsHandler,
		)
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/features/{id}/workspace",
			api.getWorkspaceHandler,
		)
		mux.HandleFunc(
			"GET /api/v1/projects/{projectID}/features/{id}/handoff",
			api.getCompletedHandoffHandler,
		)
		mux.HandleFunc(
			"PUT /api/v1/projects/{projectID}/features/{id}/workspace",
			api.prepareWorkspaceHandler,
		)
	}
	if realWorkflow != nil {
		mux.HandleFunc("POST /api/v1/runs/{id}/planning/reviewer", api.startPlanningReviewHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/planning/round", api.startPlanningRoundHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/implementation", api.startImplementationHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/merge", api.mergeRunHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/pause", api.pauseRunHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/models", api.changeRunModelsHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/resume", api.resumeRunHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/recover", api.recoverRunHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/reopen", api.reopenRunHandler)
		mux.HandleFunc("POST /api/v1/agents/{id}/logged-in", api.resumeAfterLoginHandler)
		mux.HandleFunc("POST /api/v1/runs/{id}/interventions", api.queueInterventionHandler)
	}
	mux.HandleFunc("GET /api/v1/runs/{id}", api.getRunHandler)
	mux.HandleFunc("GET /api/v1/runs/{id}/planning/messages", api.getPlanningMessagesHandler)
	mux.HandleFunc("GET /api/v1/runs/{id}/planning/messages/stream", api.streamPlanningMessagesHandler)
	mux.HandleFunc("GET /api/v1/sessions/{id}", api.getSessionHandler)
	mux.HandleFunc("GET /api/v1/sessions/{id}/events", api.getSessionEventsHandler)
	mux.HandleFunc("GET /api/v1/sessions/{id}/events/stream", api.streamSessionEventsHandler)
	mux.HandleFunc("POST /api/v1/sessions/{id}/commands", api.sendSessionCommandHandler)

	return mux
}
