// Package codexadapter translates Commitarium's provider-neutral worker
// contract to the local Codex app-server JSON protocol.
package codexadapter

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/processsupervisor"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

const (
	defaultExecutable      = "codex"
	defaultRequestTimeout  = 10 * time.Second
	defaultShutdownTimeout = 5 * time.Second
	defaultEventBuffer     = 64
)

var ErrInvalidConfig = errors.New("invalid Codex adapter configuration")

// Config describes the provider process itself. The worker resolves the
// per-attempt directory and environment before calling this adapter; the
// adapter deliberately does not read coordinator secrets or choose project
// mounts itself.
type Config struct {
	Supervisor      *processsupervisor.Supervisor
	Executable      string
	Arguments       []string
	Model           string
	ApprovalPolicy  string
	Sandbox         string
	RequestTimeout  time.Duration
	ShutdownTimeout time.Duration
	EventBuffer     int
}

type Adapter struct {
	supervisor      *processsupervisor.Supervisor
	executable      string
	arguments       []string
	approvalPolicy  string
	sandbox         string
	requestTimeout  time.Duration
	shutdownTimeout time.Duration
	eventBuffer     int
}

var _ worker.Adapter = (*Adapter)(nil)

func New(config Config) (*Adapter, error) {
	if config.Supervisor == nil {
		return nil, fmt.Errorf("%w: process supervisor is required", ErrInvalidConfig)
	}
	if config.RequestTimeout < 0 || config.ShutdownTimeout < 0 {
		return nil, fmt.Errorf("%w: timeouts cannot be negative", ErrInvalidConfig)
	}
	if config.EventBuffer < 0 {
		return nil, fmt.Errorf("%w: event buffer cannot be negative", ErrInvalidConfig)
	}
	if config.ApprovalPolicy != "" && config.ApprovalPolicy != "never" {
		return nil, fmt.Errorf(
			"%w: approval policy %q requires approval forwarding, which is not implemented yet",
			ErrInvalidConfig,
			config.ApprovalPolicy,
		)
	}
	if config.Sandbox != "" && !validSandbox(config.Sandbox) {
		return nil, fmt.Errorf("%w: sandbox %q is not supported", ErrInvalidConfig, config.Sandbox)
	}

	executable := strings.TrimSpace(config.Executable)
	if executable == "" {
		executable = defaultExecutable
	}
	arguments := append([]string(nil), config.Arguments...)
	if config.Arguments == nil {
		arguments = []string{"app-server", "--listen", "stdio://"}
	}
	requestTimeout := config.RequestTimeout
	if requestTimeout == 0 {
		requestTimeout = defaultRequestTimeout
	}
	shutdownTimeout := config.ShutdownTimeout
	if shutdownTimeout == 0 {
		shutdownTimeout = defaultShutdownTimeout
	}
	eventBuffer := config.EventBuffer
	if eventBuffer == 0 {
		eventBuffer = defaultEventBuffer
	}
	approvalPolicy := config.ApprovalPolicy
	if approvalPolicy == "" {
		approvalPolicy = "never"
	}
	sandbox := config.Sandbox
	if sandbox == "" {
		sandbox = "read-only"
	}
	return &Adapter{
		supervisor:      config.Supervisor,
		executable:      executable,
		arguments:       arguments,
		approvalPolicy:  approvalPolicy,
		sandbox:         sandbox,
		requestTimeout:  requestTimeout,
		shutdownTimeout: shutdownTimeout,
		eventBuffer:     eventBuffer,
	}, nil
}

func (adapter *Adapter) Start(
	ctx context.Context,
	request worker.SessionRequest,
) (worker.Session, error) {
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	if request.LaunchEnvironment.IsZero() {
		return nil, fmt.Errorf("%w: launch environment is required", worker.ErrInvalidLaunchEnvironment)
	}
	return adapter.launch(ctx, request, "", request.Instructions)
}

func (adapter *Adapter) Resume(
	ctx context.Context,
	request worker.ResumeRequest,
) (worker.Session, error) {
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	if request.LaunchEnvironment.IsZero() {
		return nil, fmt.Errorf("%w: launch environment is required", worker.ErrInvalidLaunchEnvironment)
	}
	prompt := request.Recovery.Briefing
	if strings.TrimSpace(prompt) == "" {
		prompt = request.Instructions
	}
	return adapter.launch(ctx, request.SessionRequest, request.ProviderSessionID, prompt)
}

type initializeParams struct {
	ClientInfo clientInfo `json:"clientInfo"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

type threadParams struct {
	ThreadID       string `json:"threadId,omitempty"`
	Model          string `json:"model,omitempty"`
	CWD            string `json:"cwd,omitempty"`
	ApprovalPolicy string `json:"approvalPolicy"`
	Sandbox        string `json:"sandbox"`
	ServiceName    string `json:"serviceName,omitempty"`
	// DeveloperInstructions are added to Codex's instructions for the
	// thread's turns (the system prompt).
	DeveloperInstructions string `json:"developerInstructions,omitempty"`
	// Config overrides Codex's config for the thread, as -c does.
	Config map[string]any `json:"config,omitempty"`
}

type threadResponse struct {
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
}

type Model struct {
	ID                        string
	DisplayName               string
	DefaultReasoningEffort    string
	SupportedReasoningEfforts []string
}

type modelListParams struct {
	Cursor        string `json:"cursor,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	IncludeHidden bool   `json:"includeHidden"`
}

type modelListResponse struct {
	Data []struct {
		ID                        string `json:"id"`
		Model                     string `json:"model"`
		DisplayName               string `json:"displayName"`
		Hidden                    bool   `json:"hidden"`
		DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
		SupportedReasoningEfforts []struct {
			ReasoningEffort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
	} `json:"data"`
	NextCursor string `json:"nextCursor"`
}

// withAppServer starts a short-lived, initialized Codex App Server in this
// worker container for a request that starts no thread or turn, and stops it.
func (adapter *Adapter) withAppServer(
	ctx context.Context, purpose, workingDirectory string, environment []string,
	use func(context.Context, *protocolClient) error,
) error {
	operationCtx, cancel := context.WithTimeout(ctx, adapter.requestTimeout)
	defer cancel()
	process, err := adapter.supervisor.Start(operationCtx, processsupervisor.StartRequest{
		AttemptID: purpose + "_" + rand.Text(), Executable: adapter.executable,
		Arguments: append([]string(nil), adapter.arguments...), Directory: workingDirectory,
		Environment: append([]string(nil), environment...),
	})
	if err != nil {
		return fmt.Errorf("start Codex app-server for %s: %w", purpose, err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), adapter.shutdownTimeout)
		defer stopCancel()
		if _, stopErr := process.Terminate(stopCtx); stopErr != nil {
			forceCtx, forceCancel := context.WithTimeout(context.Background(), adapter.shutdownTimeout)
			defer forceCancel()
			_, _ = process.ForceStop(forceCtx)
		}
	}()
	client := newProtocolClient(process)
	var initialized map[string]any
	if err := client.request(operationCtx, "initialize", initializeParams{ClientInfo: clientInfo{
		Name: "commitarium", Title: "Commitarium worker", Version: "0.29.2",
	}}, &initialized); err != nil {
		return fmt.Errorf("initialize Codex app-server for %s: %w", purpose, err)
	}
	if err := client.notify(operationCtx, "initialized", struct{}{}); err != nil {
		return err
	}
	return use(operationCtx, client)
}

// ReadUsage asks the Codex App Server for the account's usage limits, which
// starts no thread or turn, and records them for the Agents page.
func (adapter *Adapter) ReadUsage(ctx context.Context, workingDirectory string, environment []string) error {
	return adapter.withAppServer(ctx, "usage", workingDirectory, environment,
		func(ctx context.Context, client *protocolClient) error {
			var response struct {
				RateLimits struct {
					Primary   *rateLimitWindow `json:"primary"`
					Secondary *rateLimitWindow `json:"secondary"`
				} `json:"rateLimits"`
			}
			if err := client.request(ctx, "account/rateLimits/read", nil, &response); err != nil {
				return fmt.Errorf("read Codex usage: %w", err)
			}
			windows, names := limitWindows(response.RateLimits.Primary, response.RateLimits.Secondary)
			if len(windows) == 0 {
				return fmt.Errorf("read Codex usage: no usage limits in the answer")
			}
			recordUsage(windows, names)
			return nil
		})
}

// Models asks the authenticated Codex App Server in this worker container for
// its current exact model catalog. It starts no thread or turn.
func (adapter *Adapter) Models(ctx context.Context, workingDirectory string, environment []string) ([]Model, error) {
	var models []Model
	err := adapter.withAppServer(ctx, "models", workingDirectory, environment,
		func(operationCtx context.Context, client *protocolClient) error {
			var err error
			models, err = listModels(operationCtx, client)
			return err
		})
	return models, err
}

func listModels(operationCtx context.Context, client *protocolClient) ([]Model, error) {
	models := make([]Model, 0)
	cursor := ""
	for {
		var response modelListResponse
		if err := client.request(operationCtx, "model/list", modelListParams{
			Cursor: cursor, Limit: 100, IncludeHidden: false,
		}, &response); err != nil {
			return nil, fmt.Errorf("list Codex models: %w", err)
		}
		for _, item := range response.Data {
			if item.Hidden {
				continue
			}
			id := strings.TrimSpace(item.ID)
			if id == "" {
				id = strings.TrimSpace(item.Model)
			}
			if id == "" {
				continue
			}
			efforts := make([]string, 0, len(item.SupportedReasoningEfforts))
			for _, effort := range item.SupportedReasoningEfforts {
				if value := strings.TrimSpace(effort.ReasoningEffort); value != "" {
					efforts = append(efforts, value)
				}
			}
			displayName := strings.TrimSpace(item.DisplayName)
			if displayName == "" {
				displayName = id
			}
			models = append(models, Model{ID: id, DisplayName: displayName,
				DefaultReasoningEffort: item.DefaultReasoningEffort, SupportedReasoningEfforts: efforts})
		}
		cursor = strings.TrimSpace(response.NextCursor)
		if cursor == "" {
			break
		}
	}
	return models, nil
}

// userInput is a turn's text, or an image Codex reads from a local path.
type userInput struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Path string `json:"path,omitempty"`
}

// turnInput is the prompt followed by the turn's images, by absolute path.
func turnInput(prompt string, request worker.SessionRequest) []userInput {
	input := []userInput{{Type: "text", Text: prompt}}
	for _, image := range request.Images {
		input = append(input, userInput{
			Type: "localImage", Path: filepath.Join(request.LaunchEnvironment.WorkingDirectory, filepath.FromSlash(image)),
		})
	}
	return input
}

type turnStartParams struct {
	ThreadID     string          `json:"threadId"`
	Input        []userInput     `json:"input"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	// Effort overrides the reasoning effort for this turn and later ones.
	Effort string `json:"effort,omitempty"`
}

type turnResponse struct {
	Turn struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"turn"`
}

func (adapter *Adapter) launch(
	ctx context.Context,
	request worker.SessionRequest,
	resumeThreadID string,
	prompt string,
) (worker.Session, error) {
	operationCtx, cancel := context.WithTimeout(ctx, adapter.requestTimeout)
	defer cancel()
	process, err := adapter.supervisor.Start(operationCtx, processsupervisor.StartRequest{
		AttemptID:   request.AttemptID,
		Executable:  adapter.executable,
		Arguments:   append([]string(nil), adapter.arguments...),
		Directory:   request.LaunchEnvironment.WorkingDirectory,
		Environment: request.LaunchEnvironment.Clone().Variables,
	})
	if err != nil {
		return nil, fmt.Errorf("start Codex app-server: %w", err)
	}
	client := newProtocolClient(process)
	cleanupWithoutSession := func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), adapter.shutdownTimeout)
		defer stopCancel()
		if _, stopErr := process.Terminate(stopCtx); stopErr != nil {
			forceCtx, forceCancel := context.WithTimeout(context.Background(), adapter.shutdownTimeout)
			defer forceCancel()
			_, _ = process.ForceStop(forceCtx)
		}
	}

	var initialized map[string]any
	if err := client.request(operationCtx, "initialize", initializeParams{ClientInfo: clientInfo{
		Name: "commitarium", Title: "Commitarium worker", Version: "0.29.2",
	}}, &initialized); err != nil {
		cleanupWithoutSession()
		return nil, fmt.Errorf("initialize Codex app-server: %w", err)
	}
	if err := client.notify(operationCtx, "initialized", struct{}{}); err != nil {
		cleanupWithoutSession()
		return nil, fmt.Errorf("acknowledge Codex app-server initialization: %w", err)
	}

	method := "thread/start"
	model := strings.TrimSpace(request.Model)
	if model == "" {
		cleanupWithoutSession()
		return nil, fmt.Errorf("%w: exact model ID is required", worker.ErrInvalidSessionRequest)
	}
	params := threadParams{
		Model:          model,
		CWD:            request.LaunchEnvironment.WorkingDirectory,
		ApprovalPolicy: adapter.approvalPolicy,
		Sandbox:        adapter.sandboxFor(request.WorkspaceAccess),
		ServiceName:    "commitarium",
		Config:         threadConfig(request),
	}
	if request.SystemPrompt != "" {
		// Sent on resume too, so it holds however the thread was compacted.
		params.DeveloperInstructions = request.SystemPrompt
	}
	if resumeThreadID != "" {
		method = "thread/resume"
		params.ThreadID = resumeThreadID
	}
	var threadStarted threadResponse
	if err := client.request(operationCtx, method, params, &threadStarted); err != nil {
		var rejected *protocolError
		if !errors.As(err, &rejected) {
			partial := newSession(client, process, "", request.LaunchEnvironment.WorkingDirectory, adapter.shutdownTimeout, adapter.eventBuffer, request.OutputContract)
			partial.stopAfterFailedLaunch()
			return partial, fmt.Errorf("%s Codex thread: %w", strings.TrimPrefix(method, "thread/"), err)
		}
		cleanupWithoutSession()
		return nil, fmt.Errorf("%s Codex thread: %w", strings.TrimPrefix(method, "thread/"), err)
	}
	threadID := strings.TrimSpace(threadStarted.Thread.ID)
	if threadID == "" {
		partial := newSession(client, process, "", request.LaunchEnvironment.WorkingDirectory, adapter.shutdownTimeout, adapter.eventBuffer, request.OutputContract)
		partial.stopAfterFailedLaunch()
		return partial, fmt.Errorf("%w: %s response omitted the thread ID", ErrProtocol, method)
	}
	if resumeThreadID != "" && threadID != resumeThreadID {
		cleanupWithoutSession()
		return nil, fmt.Errorf(
			"%w: resumed thread %q does not match requested thread %q",
			ErrProtocol,
			threadID,
			resumeThreadID,
		)
	}

	providerSession := newSession(
		client,
		process,
		threadID,
		request.LaunchEnvironment.WorkingDirectory,
		adapter.shutdownTimeout,
		adapter.eventBuffer,
		request.OutputContract,
	)
	providerSession.setBilling(readBilling(operationCtx, client))
	var turnStarted turnResponse
	outputSchema, err := worker.OutputJSONSchemaText(request.OutputContract)
	if err != nil {
		providerSession.stopAfterFailedLaunch()
		return nil, fmt.Errorf("encode Codex output schema: %w", err)
	}
	if err := client.request(operationCtx, "turn/start", turnStartParams{
		ThreadID:     threadID,
		Input:        turnInput(prompt, request),
		OutputSchema: outputSchema,
		Effort:       strings.TrimSpace(request.Effort),
	}, &turnStarted); err != nil {
		providerSession.stopAfterFailedLaunch()
		return providerSession, fmt.Errorf("start Codex turn: %w", err)
	}
	turnID := strings.TrimSpace(turnStarted.Turn.ID)
	if turnID == "" || turnStarted.Turn.Status != "inProgress" {
		providerSession.stopAfterFailedLaunch()
		return providerSession, fmt.Errorf(
			"%w: turn/start returned ID %q with status %q",
			ErrProtocol,
			turnID,
			turnStarted.Turn.Status,
		)
	}
	providerSession.start(turnID)
	return providerSession, nil
}

// threadConfig is the thread's config: Mayka's act tool, and Codex's own
// memory and AGENTS.md files left out when Commitarium keeps the memory
// (MAYKA_MEMORY_PLAN.md, Decision 2).
func threadConfig(request worker.SessionRequest) map[string]any {
	config := toolConfig(request)
	if request.NoProviderMemory {
		if config == nil {
			config = map[string]any{}
		}
		config["features.memories"] = false
		config["memories.use_memories"] = false
		config["memories.generate_memories"] = false
		config["project_doc_max_bytes"] = 0
	}
	return config
}

// toolConfig gives Mayka's turn her act tool: an MCP server Codex starts
// with the turn's credential and coordinator address, its tool approved
// without asking (it is marked read-only too).
func toolConfig(request worker.SessionRequest) map[string]any {
	if !request.Tools {
		return nil
	}
	server := "mcp_servers." + worker.ActToolName + "."
	return map[string]any{
		server + "command":                     worker.ActToolPath,
		server + "env_vars":                    []string{"COMMITARIUM_TURN_CREDENTIAL", "COMMITARIUM_COORDINATOR_URL"},
		server + "default_tools_approval_mode": "approve",
		// Longer than act waits for an apply, so act always answers first.
		server + "tool_timeout_sec": 90,
	}
}

func (adapter *Adapter) sandboxFor(access worker.WorkspaceAccess) string {
	if access == worker.WorkspaceAccessReadOnly {
		return "read-only"
	}
	return adapter.sandbox
}

func validSandbox(value string) bool {
	return value == "read-only" || value == "workspace-write" || value == "danger-full-access"
}

type accountReadResponse struct {
	Account *struct {
		Type string `json:"type"`
	} `json:"account"`
}

// readBilling asks the App Server how the account pays: "apiKey" is billed
// per token, "chatgpt" by subscription. It is advisory: a failure, or another
// account type, leaves it unknown.
func readBilling(ctx context.Context, client *protocolClient) worker.Billing {
	var response accountReadResponse
	if err := client.request(ctx, "account/read", struct{}{}, &response); err != nil || response.Account == nil {
		return ""
	}
	return billingOf(response.Account.Type)
}

func billingOf(accountType string) worker.Billing {
	switch accountType {
	case "apiKey":
		return worker.BillingAPIKey
	case "chatgpt":
		return worker.BillingSubscription
	}
	return ""
}
