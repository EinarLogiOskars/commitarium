//go:build darwin || linux

package claudeadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/processsupervisor"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

const (
	testSessionID              = "123e4567-e89b-42d3-a456-426614174000"
	helperModeEnvironment      = "COMMITARIUM_CLAUDE_ADAPTER_HELPER"
	helperPromptEnvironment    = "COMMITARIUM_CLAUDE_ADAPTER_PROMPT"
	helperDirectoryEnvironment = "COMMITARIUM_CLAUDE_ADAPTER_DIRECTORY"
	helperVisibleEnvironment   = "COMMITARIUM_CLAUDE_ADAPTER_VISIBLE"
)

func TestSessionRejectsClaudeModelSubstitution(t *testing.T) {
	directory := t.TempDir()
	session := newSession(nil, testSessionID, directory, "claude-pinned-20260914", "", time.Second, 1)
	encoded, err := json.Marshal(map[string]any{
		"type": "system", "subtype": "init", "session_id": testSessionID,
		"cwd": directory, "model": "claude-different-20260914",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := session.translate(encoded); !errors.Is(err, ErrProtocol) {
		t.Fatalf("model substitution error = %v, want ErrProtocol", err)
	}
}

func TestAdapterStartsClaudeAndTranslatesObservableActivity(t *testing.T) {
	adapter := testAdapter(t, "success", "Implement the approved change")
	session, err := adapter.Start(t.Context(), adapter.request("att_claude_start", "Implement the approved change"))
	if err != nil {
		t.Fatalf("start Claude adapter: %v", err)
	}
	if session.ProviderSessionID() != testSessionID {
		t.Fatalf("provider session ID = %q, want %q", session.ProviderSessionID(), testSessionID)
	}
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil {
		t.Fatalf("wait for Claude adapter: %v", err)
	}
	if result.Outcome != worker.OutcomeCompleted ||
		result.Disposition != worker.DispositionSucceeded ||
		result.ProviderSessionID != testSessionID ||
		result.Summary != "Implemented and verified the change." {
		t.Fatalf("Claude result = %+v", result)
	}
	wantEvents := []worker.Event{
		{Type: worker.EventActivity, Text: "Claude started working."},
		{
			Type: worker.EventActivity, Text: "I’ll run the test suite before editing.",
			Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
		},
		{
			Type: worker.EventActivity,
			Text: "Claude ran command with exit code 0: go test ./...",
			Activity: &worker.Activity{
				Kind: worker.ActivityKindCommand, Command: "go test ./...",
				ExitCode: intPointer(0), DurationMS: int64Pointer(3210),
			},
		},
		{
			Type: worker.EventActivity, Text: "The tests pass, so I’ll update the README.",
			Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
		},
		{
			Type: worker.EventActivity,
			Text: "Claude modified README.md (+2/-1).",
			Activity: &worker.Activity{
				Kind: worker.ActivityKindFileChange, Operation: worker.FileOperationModified,
				Path: "README.md", Additions: intPointer(2), Deletions: intPointer(1),
			},
		},
		{Type: worker.EventMessage, Text: "Implemented and verified the change."},
	}
	if observed := <-events; !reflect.DeepEqual(observed, wantEvents) {
		t.Fatalf("observable events = %+v, want %+v", observed, wantEvents)
	}
}

func TestAssistantPublishesNarrationForInterventionTurns(t *testing.T) {
	session := &session{
		outputContract: worker.OutputContractIntervention,
		tools:          make(map[string]pendingTool),
	}
	events := session.assistantEvents([]contentBlock{
		{Type: "text", Text: "I’ll inspect the project first."},
		{Type: "tool_use", ID: "tool_read", Name: "Read", Input: json.RawMessage(`{"file_path":"README.md"}`)},
	})
	wantNarration := worker.Event{
		Type: worker.EventActivity, Text: "I’ll inspect the project first.",
		Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
	}
	if len(events) == 0 || !reflect.DeepEqual(events[0], wantNarration) {
		t.Fatalf("intervention assistant events = %+v, want narration first", events)
	}
}

func TestAssistantPublishesStandaloneNarrationDuringStructuredTurn(t *testing.T) {
	session := &session{
		outputContract: worker.OutputContractImplementationReview,
		tools:          make(map[string]pendingTool),
	}
	events := session.assistantEvents([]contentBlock{{
		Type: "text", Text: "I’ll inspect the implementation and run its tests.",
	}})
	want := []worker.Event{{
		Type:     worker.EventActivity,
		Text:     "I’ll inspect the implementation and run its tests.",
		Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
	}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("standalone structured-turn text events = %+v, want %+v", events, want)
	}
}

func TestAssistantSuppressesStructuredEnvelopeDuringStructuredTurn(t *testing.T) {
	session := &session{
		outputContract: worker.OutputContractPlanningLead,
		tools:          make(map[string]pendingTool),
	}
	events := session.assistantEvents([]contentBlock{{
		Type: "text",
		Text: `{"action":"submit_plan","content":"Final plan","plan_title":"Plan","plan_subtitle":"Ship it","steps":[]}`,
	}})
	if len(events) != 0 {
		t.Fatalf("structured envelope events = %+v, want none", events)
	}
}

func TestDescribeToolKeepsFilePathsInsideWorkspace(t *testing.T) {
	workspace := t.TempDir()
	session := &session{workingDirectory: workspace}
	created := session.describeTool("Write", json.RawMessage(
		`{"file_path":"docs/new.md","content":"one\ntwo\n"}`,
	))
	if created.Path != "docs/new.md" || created.Operation != worker.FileOperationCreated ||
		created.Additions == nil || *created.Additions != 2 ||
		created.Deletions == nil || *created.Deletions != 0 {
		t.Fatalf("created-file tool = %+v", created)
	}
	outside := session.describeTool("Write", json.RawMessage(
		`{"file_path":"../outside.md","content":"no"}`,
	))
	if outside.Path != "" {
		t.Fatalf("outside tool exposed path %+v", outside)
	}
}

func TestAdapterExposesGeneratedIdentityBeforeClaudeInitializes(t *testing.T) {
	adapter := testAdapter(t, "identity-before-init", "Wait before initialization")
	providerSession, err := adapter.Start(t.Context(), adapter.request(
		"att_claude_early_identity",
		"Wait before initialization",
	))
	if err != nil {
		t.Fatalf("start Claude adapter: %v", err)
	}
	if providerSession.ProviderSessionID() != testSessionID {
		t.Fatalf("early provider session ID = %q, want %q", providerSession.ProviderSessionID(), testSessionID)
	}
	session := providerSession.(worker.ForceStoppableSession)
	go func() {
		for range session.Events() {
		}
	}()
	if err := session.ForceStop(timeoutContext(t, 3*time.Second), "end identity test"); err != nil {
		t.Fatalf("force-stop identity test: %v", err)
	}
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Outcome != worker.OutcomeStopped || result.ProviderSessionID != testSessionID {
		t.Fatalf("identity test result=%+v error=%v", result, err)
	}
}

func TestAdapterEmitsResultTextWhenAssistantRecordIsMissing(t *testing.T) {
	adapter := testAdapter(t, "result-only", "Return one answer")
	session, err := adapter.Start(t.Context(), adapter.request("att_claude_result_only", "Return one answer"))
	if err != nil {
		t.Fatalf("start result-only Claude adapter: %v", err)
	}
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Summary != "Result-only answer." {
		t.Fatalf("result-only result=%+v error=%v", result, err)
	}
	wantUsage := worker.TokenUsage{InputTokens: 12, CachedInputTokens: 4000, CacheWriteTokens: 300, OutputTokens: 56,
		Billing: worker.BillingSubscription}
	if result.Usage == nil || result.Usage.CostUSD == nil || *result.Usage.CostUSD != 0.0125 {
		t.Fatalf("result-only cost = %+v", result.Usage)
	}
	got := *result.Usage
	got.CostUSD = nil
	if got != wantUsage {
		t.Fatalf("result-only usage = %+v, want %+v", got, wantUsage)
	}
	if observed := <-events; !slices.Equal(observed, []worker.Event{
		{Type: worker.EventActivity, Text: "Claude started working."},
		{Type: worker.EventMessage, Text: "Result-only answer."},
	}) {
		t.Fatalf("result-only events = %+v", observed)
	}
}

func TestAdapterIgnoresSubagentInitAndTrailingSummary(t *testing.T) {
	adapter := testAdapter(t, "subagent-init", "Delegate to a subagent")
	session, err := adapter.Start(t.Context(), adapter.request("att_claude_subagent", "Delegate to a subagent"))
	if err != nil {
		t.Fatalf("start subagent Claude adapter: %v", err)
	}
	_ = collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Outcome != worker.OutcomeCompleted || result.Summary != "Finished after a subagent." {
		t.Fatalf("subagent init result=%+v error=%v", result, err)
	}
}

func TestAdapterResumesExactClaudeSessionWithRecoveryBriefing(t *testing.T) {
	adapter := testAdapter(t, "resume", "Inspect durable state before continuing")
	session, err := adapter.Resume(t.Context(), worker.ResumeRequest{
		SessionRequest:    adapter.request("att_claude_resume", "original instructions"),
		ProviderSessionID: testSessionID,
		Recovery: worker.RecoveryContext{
			Briefing: "Inspect durable state before continuing",
		},
	})
	if err != nil {
		t.Fatalf("resume Claude adapter: %v", err)
	}
	go func() {
		for range session.Events() {
		}
	}()
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.ProviderSessionID != testSessionID {
		t.Fatalf("resumed result=%+v error=%v", result, err)
	}
}

func TestAdapterPublishesStructuredPlanningSubmission(t *testing.T) {
	adapter := testAdapter(t, "structured-plan", "Consider the reviewer's response")
	request := adapter.request("att_claude_plan", "Consider the reviewer's response")
	request.Role = worker.RoleLead
	request.LaunchEnvironment.Role = worker.RoleLead
	request.OutputContract = worker.OutputContractPlanningLead
	session, err := adapter.Start(t.Context(), request)
	if err != nil {
		t.Fatalf("start structured Claude planning turn: %v", err)
	}
	previewSession, ok := session.(worker.PreviewSession)
	if !ok {
		t.Fatal("structured Claude session does not stream its reply")
	}
	previews := make(chan []worker.MessagePreview, 1)
	go func() {
		var seen []worker.MessagePreview
		for preview := range previewSession.Previews() {
			seen = append(seen, preview)
		}
		previews <- seen
	}()
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Summary != "Final agreed plan" {
		t.Fatalf("structured planning result=%+v error=%v", result, err)
	}
	if observed := <-events; !reflect.DeepEqual(observed, []worker.Event{
		{Type: worker.EventActivity, Text: "Claude started working."},
		{Type: worker.EventActivity, Text: "Claude started thinking."},
		{
			Type: worker.EventActivity, Text: "I’ll turn the review into a concrete plan.",
			Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
		},
		{Type: worker.EventActivity, Text: "Claude started writing its reply."},
		{Type: worker.EventPlanSubmitted, Text: "Final agreed plan"},
	}) {
		t.Fatalf("structured planning events = %+v", observed)
	}
	seen := <-previews
	if len(seen) == 0 || seen[0].StreamID != "toolu_reply" || !strings.HasPrefix("Final agreed plan", seen[0].Text) {
		t.Fatalf("reply previews = %+v", seen)
	}
}

func TestAdapterReturnsASessionTitle(t *testing.T) {
	adapter := testAdapter(t, "structured-session", "Open the session")
	request := adapter.request("att_claude_session", "Open the session")
	request.Role = worker.RoleLead
	request.LaunchEnvironment.Role = worker.RoleLead
	request.OutputContract = worker.OutputContractSessionOpening
	session, err := adapter.Start(t.Context(), request)
	if err != nil {
		t.Fatalf("start session opening: %v", err)
	}
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Disposition != worker.DispositionSucceeded ||
		result.SessionTitle != "Fix the Icelandic copy" || result.Summary != "Sure. Which page first?" {
		t.Fatalf("session opening result=%+v error=%v", result, err)
	}
	<-events
}

func TestAdapterReturnsStructuredImplementationReview(t *testing.T) {
	adapter := testAdapter(t, "structured-review", "Review the exact implementation commit")
	request := adapter.request("att_claude_review", "Review the exact implementation commit")
	request.Role = worker.RoleReviewer
	request.LaunchEnvironment.Role = worker.RoleReviewer
	request.OutputContract = worker.OutputContractImplementationReview
	session, err := adapter.Start(t.Context(), request)
	if err != nil {
		t.Fatalf("start structured Claude review: %v", err)
	}
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Disposition != worker.DispositionChangesRequested || result.Review == nil ||
		result.Review.CommitID != "0123456789abcdef0123456789abcdef01234567" ||
		result.Review.PullRequestNumber != 7 || result.Review.ReviewID != 11 {
		t.Fatalf("structured review result=%+v error=%v", result, err)
	}
	if observed := <-events; !slices.Equal(observed, []worker.Event{
		{Type: worker.EventActivity, Text: "Claude started working."},
		{Type: worker.EventMessage, Text: "The implementation misses the documented failure case."},
	}) {
		t.Fatalf("structured review events = %+v", observed)
	}
}

func TestAdapterReturnsStructuredToolchainProposal(t *testing.T) {
	adapter := testAdapter(t, "structured-toolchain", "Help choose a project stack")
	request := adapter.request("att_claude_toolchain", "Help choose a project stack")
	request.Role = worker.RoleLead
	request.LaunchEnvironment.Role = worker.RoleLead
	request.OutputContract = worker.OutputContractToolchainSetup
	session, err := adapter.Start(t.Context(), request)
	if err != nil {
		t.Fatalf("start structured Claude toolchain turn: %v", err)
	}
	events := collectEvents(session)
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Summary != "Use Python and Node." ||
		result.Disposition != worker.DispositionSucceeded || result.ToolchainProposal == nil ||
		!reflect.DeepEqual(result.ToolchainProposal.Tools, map[string]string{
			"python": "3.14.7", "node": "24.21.0",
		}) || result.ToolchainProposal.Run == nil || result.ToolchainProposal.Run.Open.Service != "web" {
		t.Fatalf("structured toolchain result=%+v error=%v", result, err)
	}
	if observed := <-events; !slices.Equal(observed, []worker.Event{
		{Type: worker.EventActivity, Text: "Claude started working."},
		{Type: worker.EventMessage, Text: "Use Python and Node."},
	}) {
		t.Fatalf("structured toolchain events = %+v", observed)
	}
}

func TestAdapterMapsExplicitTurnFailure(t *testing.T) {
	adapter := testAdapter(t, "failed", "Fail deterministically")
	session, err := adapter.Start(t.Context(), adapter.request("att_claude_failed", "Fail deterministically"))
	if err != nil {
		t.Fatalf("start failing Claude adapter: %v", err)
	}
	go func() {
		for range session.Events() {
		}
	}()
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Outcome != worker.OutcomeFailed || result.Summary != "controlled failure" {
		t.Fatalf("failed result=%+v error=%v", result, err)
	}
}

func TestAdapterFailsClosedOnInvalidClaudeProtocol(t *testing.T) {
	for _, mode := range []string{"malformed", "mismatch", "missing-structured-output"} {
		t.Run(mode, func(t *testing.T) {
			adapter := testAdapter(t, mode, "Observe invalid output")
			request := adapter.request("att_claude_"+strings.ReplaceAll(mode, "-", "_"), "Observe invalid output")
			if mode == "missing-structured-output" {
				request.Role = worker.RoleLead
				request.LaunchEnvironment.Role = worker.RoleLead
				request.OutputContract = worker.OutputContractPlanningLead
			}
			session, err := adapter.Start(t.Context(), request)
			if err != nil {
				t.Fatalf("start invalid Claude adapter: %v", err)
			}
			go func() {
				for range session.Events() {
				}
			}()
			if _, err := session.Wait(timeoutContext(t, 3*time.Second)); !errors.Is(err, ErrProtocol) {
				t.Fatalf("invalid protocol error = %v, want ErrProtocol", err)
			}
		})
	}
}

func TestAdapterSupportsStopAndRejectsLiveSteering(t *testing.T) {
	adapter := testAdapter(t, "wait", "Keep working")
	providerSession, err := adapter.Start(t.Context(), adapter.request("att_claude_stop", "Keep working"))
	if err != nil {
		t.Fatalf("start stoppable Claude adapter: %v", err)
	}
	go func() {
		for range providerSession.Events() {
		}
	}()
	if err := providerSession.Send(t.Context(), worker.Command{
		ID: "cmd_message", Type: worker.CommandMessage, Message: "New guidance",
	}); !errors.Is(err, ErrUnsupportedCommand) {
		t.Fatalf("message error = %v, want ErrUnsupportedCommand", err)
	}
	if err := providerSession.Send(t.Context(), worker.Command{
		ID: "cmd_stop", Type: worker.CommandStop,
	}); err != nil {
		t.Fatalf("stop Claude adapter: %v", err)
	}
	result, err := providerSession.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Outcome != worker.OutcomeStopped {
		t.Fatalf("stopped result=%+v error=%v", result, err)
	}
}

func TestAdapterForceStopsExactClaudeProcess(t *testing.T) {
	adapter := testAdapter(t, "force-stop", "Keep working")
	providerSession, err := adapter.Start(t.Context(), adapter.request("att_claude_force", "Keep working"))
	if err != nil {
		t.Fatalf("start force-stoppable Claude adapter: %v", err)
	}
	session := providerSession.(worker.ForceStoppableSession)
	go func() {
		for range session.Events() {
		}
	}()
	if err := session.ForceStop(timeoutContext(t, 3*time.Second), "test force stop"); err != nil {
		t.Fatalf("force-stop Claude adapter: %v", err)
	}
	result, err := session.Wait(timeoutContext(t, 3*time.Second))
	if err != nil || result.Outcome != worker.OutcomeStopped {
		t.Fatalf("force-stopped result=%+v error=%v", result, err)
	}
}

func TestNewAdapterValidatesConfigurationAndSessionIdentity(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("missing supervisor error = %v", err)
	}
	for _, config := range []Config{
		{Supervisor: processsupervisor.New(), StartTimeout: -time.Second},
		{Supervisor: processsupervisor.New(), ShutdownTimeout: -time.Second},
		{Supervisor: processsupervisor.New(), EventBuffer: -1},
		{Supervisor: processsupervisor.New(), PermissionMode: "unrestricted"},
	} {
		if _, err := New(config); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("config %+v error = %v, want ErrInvalidConfig", config, err)
		}
	}
	adapter, err := New(Config{Supervisor: processsupervisor.New()})
	if err != nil {
		t.Fatalf("default adapter config: %v", err)
	}
	if adapter.executable != "claude" || adapter.permissionMode != "plan" {
		t.Fatalf("unexpected defaults: %+v", adapter)
	}
	request := worker.SessionRequest{
		SessionID: "ses_claude_test", AttemptID: "att_claude_test", FeatureID: "fea_claude_test",
		Role: worker.RoleReviewer, Instructions: "test",
	}
	if _, err := adapter.Start(nil, request); err == nil {
		t.Fatal("expected nil start context to fail")
	}
	if _, err := adapter.Start(t.Context(), request); !errors.Is(err, worker.ErrInvalidLaunchEnvironment) {
		t.Fatalf("missing launch environment error = %v", err)
	}
	request.LaunchEnvironment = worker.LaunchEnvironment{
		AgentProfileID: "profile_test", ProjectID: "prj_test", FeatureID: request.FeatureID,
		Role: request.Role, WorkspaceID: "workspace_test", WorkingDirectory: t.TempDir(), Variables: []string{},
	}
	if _, err := adapter.Resume(t.Context(), worker.ResumeRequest{
		SessionRequest: request, ProviderSessionID: "not-a-uuid",
	}); !errors.Is(err, ErrProtocol) {
		t.Fatalf("invalid resume identity error = %v, want ErrProtocol", err)
	}
}

func TestReadOnlyWorkspaceOverridesClaudePermissionMode(t *testing.T) {
	adapter := &Adapter{permissionMode: "bypassPermissions"}
	if actual := adapter.permissionModeFor(worker.WorkspaceAccessReadOnly); actual != "plan" {
		t.Fatalf("read-only turn permission mode = %q", actual)
	}
	if actual := adapter.permissionModeFor(worker.WorkspaceAccessReadWrite); actual != "bypassPermissions" {
		t.Fatalf("writable turn permission mode = %q", actual)
	}
}

func TestClaudeCLIHelper(t *testing.T) {
	mode := os.Getenv(helperModeEnvironment)
	if mode == "" {
		return
	}
	if mode == "force-stop" {
		signal.Ignore(syscall.SIGTERM)
	}
	directory, err := os.Getwd()
	if err != nil || directory != os.Getenv(helperDirectoryEnvironment) ||
		os.Getenv(helperVisibleEnvironment) != "assigned" {
		os.Exit(80)
	}
	arguments := helperArguments()
	wantPrompt := os.Getenv(helperPromptEnvironment)
	if !helperHasPair(arguments, "--output-format", "stream-json") ||
		!helperHasPair(arguments, "--prompt-suggestions", "false") ||
		!helperHasPair(arguments, "--permission-mode", "plan") ||
		!helperHasPair(arguments, "--model", "test-model") ||
		arguments[len(arguments)-1] != wantPrompt {
		os.Exit(81)
	}
	if strings.HasPrefix(mode, "resume") {
		if !helperHasPair(arguments, "--resume", testSessionID) || slices.Contains(arguments, "--session-id") {
			os.Exit(82)
		}
	} else if !helperHasPair(arguments, "--session-id", testSessionID) || slices.Contains(arguments, "--resume") {
		os.Exit(83)
	}
	schemaPresent := slices.Contains(arguments, "--json-schema")
	if (mode == "structured-plan" || mode == "structured-review" || mode == "structured-toolchain" || mode == "structured-session" || mode == "missing-structured-output") != schemaPresent {
		os.Exit(84)
	}
	// Partial events are asked for only with a reply that has a prose field.
	if slices.Contains(arguments, "--include-partial-messages") && !schemaPresent {
		os.Exit(85)
	}
	if mode == "identity-before-init" {
		helperWaitForever()
	}

	writer := json.NewEncoder(os.Stdout)
	sessionID := testSessionID
	if mode == "mismatch" {
		sessionID = "223e4567-e89b-42d3-a456-426614174000"
	}
	helperWrite(writer, map[string]any{
		"type": "system", "subtype": "init", "session_id": sessionID, "cwd": directory,
		"model": "test-model", "apiKeySource": "none",
	})
	if mode == "malformed" || mode == "mismatch" {
		if mode == "malformed" {
			fmt.Fprintln(os.Stdout, "not-json")
		}
		helperWaitForever()
	}

	switch mode {
	case "success", "resume":
		helperWrite(writer, map[string]any{
			"type": "assistant", "session_id": sessionID,
			"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": "must stay private"},
				map[string]any{"type": "text", "text": "I’ll run the test suite before editing."},
				map[string]any{"type": "tool_use", "id": "tool_test", "name": "Bash", "input": map[string]any{"command": "go test ./..."}},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "user", "session_id": sessionID,
			"tool_use_result": map[string]any{"exitCode": 0, "durationMs": 3210},
			"message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "tool_test", "content": "ok", "is_error": false},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "assistant", "session_id": sessionID,
			"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": "The tests pass, so I’ll update the README."},
				map[string]any{
					"type": "tool_use", "id": "tool_edit", "name": "Edit",
					"input": map[string]any{
						"file_path": "README.md", "old_string": "old", "new_string": "new\nmore",
					},
				},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "user", "session_id": sessionID,
			"message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "tool_edit", "content": "updated", "is_error": false},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "assistant", "session_id": sessionID,
			"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": "Implemented and verified the change."},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false, "result": "Implemented and verified the change.",
		})
	case "subagent-init":
		helperWrite(writer, map[string]any{
			"type": "system", "subtype": "init", "session_id": sessionID, "cwd": directory,
			"model": "subagent-model",
		})
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false, "result": "Finished after a subagent.",
		})
		// Claude Code reports a summary after its result.
		helperWrite(writer, map[string]any{
			"type": "system", "subtype": "task_summary", "session_id": sessionID,
		})
	case "result-only":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false, "result": "Result-only answer.", "total_cost_usd": 0.0125,
			"usage": map[string]any{
				"input_tokens": 12, "cache_creation_input_tokens": 300,
				"cache_read_input_tokens": 4000, "output_tokens": 56,
			},
		})
	case "structured-plan":
		partial := func(event map[string]any) {
			helperWrite(writer, map[string]any{"type": "stream_event", "session_id": sessionID, "event": event})
		}
		partial(map[string]any{"type": "message_start"})
		partial(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking"}})
		partial(map[string]any{"type": "content_block_stop", "index": 0})
		helperWrite(writer, map[string]any{
			"type": "assistant", "session_id": sessionID,
			"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": ""},
				map[string]any{"type": "text", "text": "I’ll turn the review into a concrete plan."},
			}},
		})
		partial(map[string]any{"type": "content_block_start", "index": 2, "content_block": map[string]any{
			"type": "tool_use", "id": "toolu_reply", "name": "StructuredOutput",
		}})
		partial(map[string]any{"type": "content_block_delta", "index": 2, "delta": map[string]any{
			"type": "input_json_delta", "partial_json": `{"action":"submit_plan","content":"Final agr`,
		}})
		partial(map[string]any{"type": "content_block_delta", "index": 2, "delta": map[string]any{
			"type": "input_json_delta", "partial_json": `eed plan"}`,
		}})
		partial(map[string]any{"type": "content_block_stop", "index": 2})
		helperWrite(writer, map[string]any{
			"type": "assistant", "session_id": sessionID,
			"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "tool_use", "id": "toolu_reply", "name": "StructuredOutput", "input": map[string]any{}},
			}},
		})
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error":          false,
			"structured_output": map[string]any{"action": "submit_plan", "content": "Final agreed plan", "plan_title": "Backend plan", "plan_subtitle": "Ship safely", "steps": []map[string]any{{"id": "store", "title": "Persist state", "subtitle": "Add storage", "details_markdown": "Create the durable store.", "verification": []string{"go test ./..."}, "commit_subject": "Add artifact storage"}}},
		})
	case "structured-review":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false,
			"structured_output": map[string]any{
				"action": "changes_requested", "summary": "The implementation misses the documented failure case.",
				"commit_id": "0123456789abcdef0123456789abcdef01234567", "pull_request_number": 7, "review_id": 11,
			},
		})
	case "structured-session":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error":          false,
			"structured_output": map[string]any{"title": "Fix the Icelandic copy", "message": "Sure. Which page first?"},
		})
	case "structured-toolchain":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false,
			"structured_output": map[string]any{
				"action": "propose", "message": "Use Python and Node.",
				"tools": []any{
					map[string]any{"name": "python", "version": "3.14.7"},
					map[string]any{"name": "node", "version": "24.21.0"},
				},
				"services": []any{},
				"run": map[string]any{
					"open": map[string]any{"service": "web", "port": 5173},
				},
			},
		})
	case "failed":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "error_during_execution", "session_id": sessionID,
			"is_error": true, "result": "controlled failure",
		})
	case "missing-structured-output":
		helperWrite(writer, map[string]any{
			"type": "result", "subtype": "success", "session_id": sessionID,
			"is_error": false, "result": "plain result",
		})
	case "wait", "force-stop":
		helperWaitForever()
	default:
		os.Exit(85)
	}
	os.Exit(0)
}

type adapterHarness struct {
	*Adapter
	directory   string
	environment []string
}

func testAdapter(t *testing.T, mode, prompt string) *adapterHarness {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve test workspace: %v", err)
	}
	environment := append(os.Environ(),
		helperModeEnvironment+"="+mode,
		helperPromptEnvironment+"="+prompt,
		helperDirectoryEnvironment+"="+directory,
		helperVisibleEnvironment+"=assigned",
	)
	adapter, err := New(Config{
		Supervisor: processsupervisor.New(), Executable: os.Args[0],
		Arguments: []string{"-test.run=^TestClaudeCLIHelper$", "--"},
		Model:     "test-model", PermissionMode: "plan",
		StartTimeout: 2 * time.Second, ShutdownTimeout: time.Second,
		GenerateSessionID: func() (string, error) { return testSessionID, nil },
	})
	if err != nil {
		t.Fatalf("create test Claude adapter: %v", err)
	}
	return &adapterHarness{Adapter: adapter, directory: directory, environment: environment}
}

func (harness *adapterHarness) request(attemptID, instructions string) worker.SessionRequest {
	return worker.SessionRequest{
		SessionID: "ses_claude_test", AttemptID: attemptID, FeatureID: "fea_claude_test",
		Role: worker.RoleReviewer, Model: "test-model", Instructions: instructions,
		LaunchEnvironment: worker.LaunchEnvironment{
			AgentProfileID: "profile_claude_test", ProjectID: "prj_claude_test",
			FeatureID: "fea_claude_test", Role: worker.RoleReviewer,
			WorkspaceID: "workspace_claude_test", WorkingDirectory: harness.directory,
			Variables: append([]string(nil), harness.environment...),
		},
	}
}

func collectEvents(session worker.Session) <-chan []worker.Event {
	collected := make(chan []worker.Event, 1)
	go func() {
		var events []worker.Event
		for event := range session.Events() {
			events = append(events, event)
		}
		collected <- events
	}()
	return collected
}

func intPointer(value int) *int { return &value }

func int64Pointer(value int64) *int64 { return &value }

func timeoutContext(t *testing.T, duration time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), duration)
	t.Cleanup(cancel)
	return ctx
}

func helperArguments() []string {
	for index, argument := range os.Args {
		if argument == "--" {
			return os.Args[index+1:]
		}
	}
	os.Exit(86)
	return nil
}

func helperHasPair(arguments []string, name, value string) bool {
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == name && arguments[index+1] == value {
			return true
		}
	}
	return false
}

func helperWrite(writer *json.Encoder, value any) {
	if writer.Encode(value) != nil {
		os.Exit(87)
	}
}

func helperWaitForever() {
	for {
		time.Sleep(time.Hour)
	}
}

func TestClaudeUsageLimitFailsTheTurnWithItsResetTime(t *testing.T) {
	session := &session{providerSessionID: "ses_limit", initialized: true}
	if _, _, err := session.translate([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1791810000,"rateLimitType":"five_hour"}}`)); err != nil {
		t.Fatal(err)
	}
	_, result, err := session.translate([]byte(`{"type":"result","subtype":"error_during_execution","session_id":"ses_limit","is_error":true,"result":"Claude usage limit reached."}`))
	if err != nil || result == nil {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	if !result.UsageLimited || result.LimitResetsAt == nil || result.LimitResetsAt.Unix() != 1791810000 {
		t.Fatalf("limit result = %+v", result)
	}
	if reset := legacyLimitReset("Claude AI usage limit reached|1791810000"); reset == nil || reset.Unix() != 1791810000 {
		t.Fatalf("legacy reset = %v", reset)
	}
}

func TestARateLimitEventBecomesUsageWindows(t *testing.T) {
	utilization := 0.375
	windows := rateLimitInfo{Status: "allowed_warning", ResetsAt: 1791810000, RateLimitType: "five_hour", Utilization: &utilization}.usageWindows()
	if len(windows) != 1 || windows[0].Name != "5-hour" || windows[0].UsedPercent == nil || *windows[0].UsedPercent != 37.5 || windows[0].Limited || windows[0].ResetsAt == nil {
		t.Fatalf("windows = %+v", windows)
	}
	if rejected := (rateLimitInfo{Status: "rejected"}).usageWindows(); len(rejected) != 1 || !rejected[0].Limited || rejected[0].Name != "Usage" {
		t.Fatalf("rejected windows = %+v", rejected)
	}
}

func TestUnifiedWindowsGiveEveryWindowItsUse(t *testing.T) {
	// As Claude Code sends it: no top-level utilization, each window's use nested.
	raw := `{"status":"rejected","resetsAt":1792003200,"rateLimitType":"five_hour","unifiedWindows":{"five_hour":{"utilization":0.14,"resetsAt":1792003200},"seven_day":{"utilization":0.25,"resetsAt":1792389600}}}`
	var info rateLimitInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatal(err)
	}
	windows := info.usageWindows()
	if len(windows) != 2 {
		t.Fatalf("windows = %+v", windows)
	}
	fiveHour, weekly := windows[0], windows[1]
	if fiveHour.Name != "5-hour" || fiveHour.UsedPercent == nil || math.Abs(*fiveHour.UsedPercent-14) > 1e-9 || !fiveHour.Limited || fiveHour.ResetsAt.Unix() != 1792003200 {
		t.Fatalf("5-hour = %+v", fiveHour)
	}
	if weekly.Name != "Weekly" || weekly.UsedPercent == nil || math.Abs(*weekly.UsedPercent-25) > 1e-9 || weekly.Limited || weekly.ResetsAt.Unix() != 1792389600 {
		t.Fatalf("weekly = %+v", weekly)
	}
}

func TestClaudeTurnsPassTheirEffort(t *testing.T) {
	adapter := &Adapter{permissionMode: "default"}
	arguments, err := adapter.commandArguments(
		"claude-sonnet-5-5", "high", worker.OutputContract(""), worker.WorkspaceAccessReadWrite, false, false, testSessionID, false, "Go.", "",
	)
	if err != nil || !helperHasPair(arguments, "--effort", "high") {
		t.Fatalf("arguments = %v err=%v", arguments, err)
	}
	arguments, err = adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContract(""), worker.WorkspaceAccessReadWrite, false, false, testSessionID, false, "Go.", "",
	)
	if err != nil || slices.Contains(arguments, "--effort") || slices.Contains(arguments, "--allowedTools=WebSearch,WebFetch") {
		t.Fatalf("default effort arguments = %v err=%v", arguments, err)
	}
}

// A research turn reads the web without asking; it stays read-only.
func TestClaudeResearchTurnsMayUseTheWeb(t *testing.T) {
	adapter := &Adapter{permissionMode: "default"}
	arguments, err := adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContract(""), worker.WorkspaceAccessReadOnly, true, false, testSessionID, false, "Go.", "",
	)
	if err != nil || !slices.Contains(arguments, "--allowedTools=WebSearch,WebFetch") ||
		!helperHasPair(arguments, "--permission-mode", "plan") {
		t.Fatalf("arguments = %v err=%v", arguments, err)
	}
	// The prompt stays the last argument, not a value of the tools flag:
	// with no schema in between, a separate flag would take it as a tool.
	if arguments[len(arguments)-1] != "Go." || slices.Contains(arguments, "--allowedTools") {
		t.Fatalf("the prompt is not on its own: %v", arguments)
	}
}

func TestClaudeBillingComesFromTheKeySource(t *testing.T) {
	for source, want := range map[string]worker.Billing{
		"none": worker.BillingSubscription, "apiKeyHelper": worker.BillingAPIKey,
		"ANTHROPIC_API_KEY": worker.BillingAPIKey, "": "",
	} {
		if got := billingOf(source); got != want {
			t.Errorf("billingOf(%q) = %q, want %q", source, got, want)
		}
	}
}

// Claude Code sees a turn's images by reading them with its Read tool, which
// every permission mode allows: the prompt names each by absolute path.
func TestATurnsImagesAreReadByPath(t *testing.T) {
	request := worker.SessionRequest{
		Images:            []string{".commitarium/documents/screenshot-2026-10-28-1612.png"},
		LaunchEnvironment: worker.LaunchEnvironment{WorkingDirectory: "/workspaces/asc_1"},
	}
	prompt := withImages("What is wrong here?", request)
	if !strings.HasPrefix(prompt, "What is wrong here?\n\n") || !strings.Contains(prompt, "Read tool") ||
		!strings.HasSuffix(prompt, "\n- /workspaces/asc_1/.commitarium/documents/screenshot-2026-10-28-1612.png") {
		t.Fatalf("prompt = %q", prompt)
	}
	if got := withImages("Hi", worker.SessionRequest{}); got != "Hi" {
		t.Fatalf("a turn without images = %q", got)
	}
}

// Mayka's turn gets her act tool and no other MCP server; the prompt stays
// on its own after the joined config flag.
func TestClaudeToolTurnsGetTheActTool(t *testing.T) {
	adapter := &Adapter{permissionMode: "default"}
	arguments, err := adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContractAssistantTurn, worker.WorkspaceAccessReadOnly, false, true, testSessionID, false, "Go.", "",
	)
	if err != nil || !slices.Contains(arguments, "--strict-mcp-config") ||
		!slices.Contains(arguments, `--mcp-config={"mcpServers":{"commitarium":{"command":"/usr/local/bin/commitarium-act","type":"stdio"}}}`) ||
		!helperHasPair(arguments, "--permission-mode", "plan") || arguments[len(arguments)-1] != "Go." {
		t.Fatalf("arguments = %v err=%v", arguments, err)
	}
	arguments, _ = adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContractAssistantTurn, worker.WorkspaceAccessReadOnly, false, false, testSessionID, false, "Go.", "",
	)
	if slices.ContainsFunc(arguments, func(argument string) bool { return strings.Contains(argument, "mcp") }) {
		t.Fatalf("a turn without tools got MCP flags: %v", arguments)
	}
}

// A system prompt is appended to Claude Code's on every call, and a session
// whose memory Commitarium keeps loads no auto memory or CLAUDE.md
// (MAYKA_MEMORY_PLAN.md).
func TestClaudeGetsTheSystemPromptAndNoOwnMemory(t *testing.T) {
	adapter := &Adapter{permissionMode: "default"}
	arguments, err := adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContractAssistantTurn, worker.WorkspaceAccessReadOnly, false, true, testSessionID, true, "Go.", "Be Mayka.",
	)
	if err != nil || !helperHasPair(arguments, "--append-system-prompt", "Be Mayka.") || arguments[len(arguments)-1] != "Go." {
		t.Fatalf("arguments = %v err=%v", arguments, err)
	}
	arguments, _ = adapter.commandArguments(
		"claude-sonnet-5-5", "", worker.OutputContractAssistantTurn, worker.WorkspaceAccessReadOnly, false, true, testSessionID, true, "Go.", "",
	)
	if slices.Contains(arguments, "--append-system-prompt") {
		t.Fatalf("an empty system prompt was passed: %v", arguments)
	}
	environment := withoutOwnMemory([]string{"HOME=/home/agent"}, true)
	if !slices.Contains(environment, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1") ||
		!slices.Contains(environment, "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1") || !slices.Contains(environment, "HOME=/home/agent") {
		t.Fatalf("environment = %v", environment)
	}
	if environment := withoutOwnMemory([]string{"HOME=/home/agent"}, false); len(environment) != 1 {
		t.Fatalf("a work order's session lost its own memory: %v", environment)
	}
}
