package claudeadapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/processsupervisor"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

const maxProtocolLineBytes = 8 * 1024 * 1024

var (
	ErrUnsupportedCommand = errors.New("Claude adapter command is unsupported")
	ErrSessionFinished    = errors.New("Claude session is already finished")
	ErrEventBackpressure  = errors.New("Claude activity consumer fell behind")
)

type session struct {
	process           *processsupervisor.Process
	providerSessionID string
	workingDirectory  string
	expectedModel     string
	outputContract    worker.OutputContract
	shutdownTimeout   time.Duration
	events            chan worker.Event
	done              chan struct{}
	// previews carries the reply as Claude writes it: the prose field of its
	// StructuredOutput call, read from partial stream events. Only the
	// translating goroutine adds to previewBuffer and the open blocks.
	previews      chan worker.MessagePreview
	previewBuffer *worker.MessagePreviewAccumulator
	// replyBlocks are the stream's open StructuredOutput blocks, by index,
	// with their tool call ID.
	replyBlocks map[int]string
	// asides are the stream's open text blocks, by index: what the
	// assistant writes in plain words before it turns to a tool. In her
	// turns they are previews too, so the user reads or hears "I'll look at
	// the plan first" at once and not after the work it announces.
	asides    map[int]*aside
	asideSeen int
	// replied is set once the reply itself has begun.
	replied bool

	mu            sync.Mutex
	finished      bool
	stopRequested bool
	forced        bool
	initialized   bool
	// billing is how the session pays, from its init.
	billing          worker.Billing
	lastAgentMessage string
	agentMessages    int
	tools            map[string]pendingTool
	result           worker.Result
	waitErr          error
	// limitRejected and limitResetsAt are the latest usage-limit state Claude
	// Code reported: whether the account's limit was reached, and when it
	// resets.
	limitRejected bool
	limitResetsAt *time.Time
}

var _ worker.ForceStoppableSession = (*session)(nil)

func newSession(
	process *processsupervisor.Process,
	providerSessionID string,
	workingDirectory string,
	expectedModel string,
	outputContract worker.OutputContract,
	shutdownTimeout time.Duration,
	eventBuffer int,
) *session {
	return &session{
		process: process, providerSessionID: providerSessionID,
		workingDirectory: workingDirectory, expectedModel: expectedModel, outputContract: outputContract,
		shutdownTimeout: shutdownTimeout,
		events:          make(chan worker.Event, eventBuffer),
		done:            make(chan struct{}),
		previews:        make(chan worker.MessagePreview, 1),
		previewBuffer:   worker.NewMessagePreviewAccumulator(outputContract, messagePreviewInterval),
		replyBlocks:     map[int]string{},
		asides:          map[int]*aside{},
		tools:           make(map[string]pendingTool),
	}
}

func (session *session) start() {
	go session.run()
}

func (session *session) ProviderSessionID() string {
	if session == nil {
		return ""
	}
	return session.providerSessionID
}

func (session *session) Events() <-chan worker.Event {
	if session == nil {
		return nil
	}
	return session.events
}

// Previews streams the reply while Claude writes it, for contracts with a
// prose field.
func (session *session) Previews() <-chan worker.MessagePreview {
	if session == nil {
		return nil
	}
	return session.previews
}

func (session *session) Send(ctx context.Context, command worker.Command) error {
	if session == nil {
		return errors.New("Claude session is required")
	}
	if ctx == nil {
		return errors.New("context is required")
	}
	if err := command.Validate(); err != nil {
		return err
	}
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return ErrSessionFinished
	}
	if command.Type != worker.CommandStop {
		session.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrUnsupportedCommand, command.Type)
	}
	session.stopRequested = true
	session.mu.Unlock()
	if _, err := session.process.Terminate(ctx); err != nil {
		return fmt.Errorf("stop Claude Code: %w", err)
	}
	return nil
}

func (session *session) Wait(ctx context.Context) (worker.Result, error) {
	if session == nil {
		return worker.Result{}, errors.New("Claude session is required")
	}
	if ctx == nil {
		return worker.Result{}, errors.New("context is required")
	}
	select {
	case <-session.done:
		session.mu.Lock()
		defer session.mu.Unlock()
		return session.result, session.waitErr
	case <-ctx.Done():
		return worker.Result{}, ctx.Err()
	}
}

func (session *session) ForceStop(ctx context.Context, _ string) error {
	if session == nil {
		return errors.New("Claude session is required")
	}
	if ctx == nil {
		return errors.New("context is required")
	}
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return nil
	}
	session.forced = true
	session.mu.Unlock()
	if _, err := session.process.ForceStop(ctx); err != nil {
		return fmt.Errorf("force-stop Claude Code: %w", err)
	}
	return nil
}

func (session *session) run() {
	var stdout []byte
	var terminal *worker.Result
	var protocolErr error
	for output := range session.process.Output() {
		if output.Stream != processsupervisor.StreamStdout || protocolErr != nil {
			continue
		}
		stdout = append(stdout, output.Data...)
		for {
			newline := bytes.IndexByte(stdout, '\n')
			if newline < 0 {
				break
			}
			line := bytes.TrimSpace(stdout[:newline])
			stdout = stdout[newline+1:]
			if len(line) == 0 {
				continue
			}
			if len(line) > maxProtocolLineBytes {
				protocolErr = fmt.Errorf("%w: message exceeds the size limit", ErrProtocol)
				session.abortProcess()
				break
			}
			if terminal != nil {
				if trailingInformationalRecord(line) {
					continue
				}
				protocolErr = fmt.Errorf("%w: output followed the terminal result", ErrProtocol)
				session.abortProcess()
				break
			}
			events, result, err := session.translate(line)
			if err != nil {
				protocolErr = err
				session.abortProcess()
				break
			}
			if !session.publish(events) {
				protocolErr = ErrEventBackpressure
				session.abortProcess()
				break
			}
			terminal = result
		}
		if len(stdout) > maxProtocolLineBytes && protocolErr == nil {
			protocolErr = fmt.Errorf("%w: message exceeds the size limit", ErrProtocol)
			session.abortProcess()
		}
	}
	if protocolErr == nil && len(bytes.TrimSpace(stdout)) > 0 {
		if terminal != nil {
			if !trailingInformationalRecord(bytes.TrimSpace(stdout)) {
				protocolErr = fmt.Errorf("%w: output followed the terminal result", ErrProtocol)
			}
		} else {
			events, result, err := session.translate(bytes.TrimSpace(stdout))
			if err != nil {
				protocolErr = err
			} else if !session.publish(events) {
				protocolErr = ErrEventBackpressure
			} else {
				terminal = result
			}
		}
	}

	exit, waitErr := session.process.Wait(context.Background())
	stopped, forced := session.stopState()
	if stopped || forced {
		summary := "Claude Code was stopped."
		if forced {
			summary = "Claude Code was force-stopped."
		}
		session.complete(worker.Result{
			Outcome:           worker.OutcomeStopped,
			ProviderSessionID: session.providerSessionID,
			Summary:           summary,
		}, nil)
		return
	}
	if protocolErr != nil {
		session.complete(worker.Result{}, protocolErr)
		return
	}
	if waitErr != nil {
		session.complete(worker.Result{}, fmt.Errorf("wait for Claude Code: %w", waitErr))
		return
	}
	if terminal == nil {
		session.complete(worker.Result{}, fmt.Errorf(
			"%w: Claude Code exited before returning a result (exit code %d, signal %q)",
			ErrProtocol, exit.ExitCode, exit.Signal,
		))
		return
	}
	if terminal.Outcome == worker.OutcomeCompleted && exit.ExitCode != 0 {
		session.complete(worker.Result{}, fmt.Errorf(
			"%w: successful result exited with code %d", ErrProtocol, exit.ExitCode,
		))
		return
	}
	if err := terminal.Validate(); err != nil {
		session.complete(worker.Result{}, fmt.Errorf("%w: invalid terminal result: %v", ErrProtocol, err))
		return
	}
	session.complete(*terminal, nil)
}

// trailingInformationalRecord reports whether a record after the terminal
// result is informational. Claude Code writes summaries such as
// system/task_summary after its result; they cannot change the outcome. A
// second result or any further conversation still fails the turn.
func trailingInformationalRecord(line []byte) bool {
	var record struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &record); err != nil {
		return false
	}
	switch record.Type {
	case "system", "rate_limit_event", "stream_event", "tool_progress", "auth_status":
		return true
	default:
		return false
	}
}

type streamMessage struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	SessionID        string          `json:"session_id"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	CWD              string          `json:"cwd"`
	Model            string          `json:"model"`
	Message          json.RawMessage `json:"message"`
	ToolUseResult    json.RawMessage `json:"tool_use_result"`
	Event            json.RawMessage `json:"event"`
	Usage            *resultUsage    `json:"usage"`
	RateLimitInfo    json.RawMessage `json:"rate_limit_info"`
	// APIKeySource, on init, says where the session's credentials come from:
	// "none" for a subscription login, otherwise an API key.
	APIKeySource string `json:"apiKeySource"`
	// TotalCostUSD, on result, is Claude Code's cost for the turn at API
	// prices.
	TotalCostUSD *float64 `json:"total_cost_usd"`
}

func (session *session) currentBilling() worker.Billing {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.billing
}

// billingOf reads how a Claude Code session pays from its init's
// apiKeySource.
func billingOf(apiKeySource string) worker.Billing {
	switch strings.TrimSpace(apiKeySource) {
	case "":
		return ""
	case "none":
		return worker.BillingSubscription
	default:
		return worker.BillingAPIKey
	}
}

// rateLimitInfo is the account's usage-limit state on a rate_limit_event.
type rateLimitInfo struct {
	Status   string `json:"status"`
	ResetsAt int64  `json:"resetsAt"`
	// RateLimitType names the window ("five_hour", "seven_day", …) and
	// Utilization how much of it is used (0–1), when Claude Code says.
	RateLimitType string   `json:"rateLimitType"`
	Utilization   *float64 `json:"utilization"`
	// UnifiedWindows is where Claude Code reports every window's use: the
	// top-level Utilization is usually missing.
	UnifiedWindows map[string]unifiedWindow `json:"unifiedWindows"`
}

type unifiedWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
}

// Usage is the account's usage limits as the adapter's sessions last saw
// them, for the Agents page.
var Usage worker.UsageTracker

// usageWindows is every window the event reports, the one it is about
// marked limited when Claude Code rejected the turn.
func (info rateLimitInfo) usageWindows() []worker.UsageWindow {
	if len(info.UnifiedWindows) == 0 {
		return []worker.UsageWindow{usageWindow(info.RateLimitType, info.Utilization, info.ResetsAt, info.Status == "rejected")}
	}
	types := make([]string, 0, len(info.UnifiedWindows))
	for rateLimitType := range info.UnifiedWindows {
		types = append(types, rateLimitType)
	}
	sort.Strings(types)
	windows := make([]worker.UsageWindow, 0, len(types))
	for _, rateLimitType := range types {
		unified := info.UnifiedWindows[rateLimitType]
		utilization, resetsAt := unified.Utilization, unified.ResetsAt
		if rateLimitType == info.RateLimitType {
			if utilization == nil {
				utilization = info.Utilization
			}
			if resetsAt == 0 {
				resetsAt = info.ResetsAt
			}
		}
		limited := info.Status == "rejected" && rateLimitType == info.RateLimitType
		windows = append(windows, usageWindow(rateLimitType, utilization, resetsAt, limited))
	}
	return windows
}

func usageWindow(rateLimitType string, utilization *float64, resetsAt int64, limited bool) worker.UsageWindow {
	names := map[string]string{"five_hour": "5-hour", "seven_day": "Weekly", "seven_day_opus": "Weekly (Opus)",
		"seven_day_sonnet": "Weekly (Sonnet)"}
	name := names[rateLimitType]
	if name == "" {
		name = strings.ReplaceAll(rateLimitType, "_", " ")
	}
	if name == "" {
		name = "Usage"
	}
	window := worker.UsageWindow{Name: name, Limited: limited}
	if utilization != nil {
		used := *utilization * 100
		window.UsedPercent = &used
	}
	if resetsAt > 0 {
		at := time.Unix(resetsAt, 0).UTC()
		window.ResetsAt = &at
	}
	return window
}

// resultUsage is the turn total Claude Code reports on its result record.
type resultUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

func (usage *resultUsage) tokenUsage(billing worker.Billing, cost *float64) *worker.TokenUsage {
	if usage == nil {
		return nil
	}
	return &worker.TokenUsage{
		InputTokens:       usage.InputTokens,
		CachedInputTokens: usage.CacheReadInputTokens,
		CacheWriteTokens:  usage.CacheCreationInputTokens,
		OutputTokens:      usage.OutputTokens,
		Billing:           billing,
		CostUSD:           cost,
	}
}

type partialStreamEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
}

type messageBody struct {
	Role    string         `json:"role"`
	Content []contentBlock `json:"content"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Input     json.RawMessage `json:"input"`
}

type pendingTool struct {
	Name string
	// Target is what a read, search, or web tool looks at, for its
	// activity line.
	Target    string
	Command   string
	Path      string
	Operation worker.FileOperation
	Additions *int
	Deletions *int
}

func (session *session) translate(raw []byte) ([]worker.Event, *worker.Result, error) {
	var message streamMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		return nil, nil, fmt.Errorf("%w: decode JSONL message", ErrProtocol)
	}
	if strings.TrimSpace(message.Type) == "" {
		return nil, nil, fmt.Errorf("%w: message omitted its type", ErrProtocol)
	}
	switch message.Type {
	case "system":
		if message.Subtype != "init" {
			return nil, nil, nil
		}
		// Claude Code emits another init when the agent starts a subagent,
		// which may run on a different model. Only the first init describes
		// this session; later ones are ignored.
		session.mu.Lock()
		initialized := session.initialized
		session.mu.Unlock()
		if initialized {
			return nil, nil, nil
		}
		if err := session.verifyScope(message.SessionID); err != nil {
			return nil, nil, err
		}
		if message.CWD != session.workingDirectory {
			return nil, nil, fmt.Errorf(
				"%w: init working directory %q does not match %q",
				ErrProtocol, message.CWD, session.workingDirectory,
			)
		}
		if strings.TrimSpace(message.Model) != session.expectedModel {
			return nil, nil, fmt.Errorf(
				"%w: initialized model %q does not match requested model %q",
				ErrProtocol, message.Model, session.expectedModel,
			)
		}
		session.mu.Lock()
		session.initialized = true
		session.billing = billingOf(message.APIKeySource)
		session.mu.Unlock()
		return []worker.Event{{Type: worker.EventActivity, Text: "Claude started working."}}, nil, nil

	case "assistant", "user":
		if err := session.requireInitialized(message.SessionID); err != nil {
			return nil, nil, err
		}
		var body messageBody
		if err := json.Unmarshal(message.Message, &body); err != nil {
			return nil, nil, fmt.Errorf("%w: decode %s message", ErrProtocol, message.Type)
		}
		if body.Role != message.Type {
			return nil, nil, fmt.Errorf("%w: %s message used role %q", ErrProtocol, message.Type, body.Role)
		}
		if message.Type == "assistant" {
			return session.assistantEvents(body.Content), nil, nil
		}
		return session.userEvents(body.Content, message.ToolUseResult), nil, nil

	case "result":
		if err := session.requireInitialized(message.SessionID); err != nil {
			return nil, nil, err
		}
		return session.translateResult(message)

	case "stream_event":
		if err := session.requireInitialized(message.SessionID); err != nil {
			return nil, nil, err
		}
		// Claude Code exposes partial text and tool-input blocks here, but its
		// structured result is available only on the terminal result record.
		// Completed assistant and tool records remain the durable source of truth.
		var partial partialStreamEvent
		if err := json.Unmarshal(message.Event, &partial); err != nil {
			return nil, nil, fmt.Errorf("%w: decode stream event", ErrProtocol)
		}
		return session.partialEvents(partial), nil, nil
	case "rate_limit_event":
		// Advisory: kept to tell a failed turn's reached limit and its reset.
		var info rateLimitInfo
		if len(message.RateLimitInfo) > 0 && json.Unmarshal(message.RateLimitInfo, &info) == nil {
			for _, window := range info.usageWindows() {
				Usage.Merge(window)
			}
			session.mu.Lock()
			session.limitRejected = info.Status == "rejected"
			if info.ResetsAt > 0 {
				resetsAt := time.Unix(info.ResetsAt, 0).UTC()
				session.limitResetsAt = &resetsAt
			}
			session.mu.Unlock()
		}
		return nil, nil, nil
	case "tool_progress", "auth_status":
		return nil, nil, nil
	default:
		// Claude Code uses semantic versioning for this stream. Unknown records
		// are ignored unless they claim to be one of the state-bearing types above.
		return nil, nil, nil
	}
}

func (session *session) assistantEvents(blocks []contentBlock) []worker.Event {
	events := make([]worker.Event, 0)
	hasToolUse := false
	for _, block := range blocks {
		if block.Type == "tool_use" || block.Type == "server_tool_use" {
			hasToolUse = true
			break
		}
	}
	for _, block := range blocks {
		switch block.Type {
		case "text":
			text := strings.TrimSpace(block.Text)
			if text == "" {
				continue
			}
			if session.outputContract != "" && isStructuredEnvelope(session.outputContract, text) {
				// A validated structured result arrives separately on the terminal
				// result record. Suppress only a duplicate protocol envelope here.
				continue
			}
			if hasToolUse || session.outputContract != "" {
				events = append(events, worker.Event{
					Type: worker.EventActivity, Text: text,
					Activity: &worker.Activity{Kind: worker.ActivityKindNarration},
				})
				continue
			}
			session.mu.Lock()
			session.lastAgentMessage = text
			session.agentMessages++
			session.mu.Unlock()
			events = append(events, worker.Event{Type: worker.EventMessage, Text: text})
		case "tool_use", "server_tool_use":
			name := strings.TrimSpace(block.Name)
			id := strings.TrimSpace(block.ID)
			if name == "" || id == "" {
				continue
			}
			tool := session.describeTool(name, block.Input)
			session.mu.Lock()
			session.tools[id] = tool
			session.mu.Unlock()
			// With partial events on, the reply's start was announced as it began.
			announced := name == structuredOutputTool && worker.PreviewProseField(session.outputContract) != ""
			if tool.Command == "" && tool.Path == "" && !announced {
				events = append(events, worker.Event{Type: worker.EventActivity, Text: startedToolText(name, tool.Target)})
			}
		}
	}
	return events
}

// messagePreviewInterval bounds how often the reply preview updates.
const messagePreviewInterval = 50 * time.Millisecond

// partialEvents reads Claude Code's partial stream (asked for only when the
// contract has a prose field): a thinking block starting is announced, since
// its text stays hidden, and the StructuredOutput call's input, which is the
// reply, becomes previews as it is written. Everything else in it is left to
// the completed records.
func (session *session) partialEvents(partial partialStreamEvent) []worker.Event {
	switch partial.Type {
	case "message_start":
		clear(session.replyBlocks)
		clear(session.asides)
	case "content_block_start":
		switch partial.ContentBlock.Type {
		case "text":
			// Only what comes before the reply: words after it ("Done.")
			// would be taken for a new start and the reply said twice.
			if !session.replied && (session.outputContract == worker.OutputContractAssistantTurn ||
				session.outputContract == worker.OutputContractAssistantPlanningTurn) {
				session.asideSeen++
				session.asides[partial.Index] = &aside{stream: fmt.Sprintf("aside:%d", session.asideSeen)}
			}
		case "thinking", "redacted_thinking":
			return []worker.Event{{Type: worker.EventActivity, Text: "Claude started thinking."}}
		case "tool_use":
			if partial.ContentBlock.Name == structuredOutputTool && strings.TrimSpace(partial.ContentBlock.ID) != "" {
				session.replyBlocks[partial.Index] = partial.ContentBlock.ID
				session.replied = true
				return []worker.Event{{Type: worker.EventActivity, Text: startedToolText(structuredOutputTool, "")}}
			}
		}
	case "content_block_delta":
		id, ok := session.replyBlocks[partial.Index]
		if ok && partial.Delta.Type == "input_json_delta" {
			session.offerPreview(id, partial.Delta.PartialJSON)
		}
		if said, ok := session.asides[partial.Index]; ok && partial.Delta.Type == "text_delta" {
			said.text.WriteString(partial.Delta.Text)
			if now := time.Now(); !said.envelope() && now.Sub(said.shown) >= messagePreviewInterval {
				said.shown = now
				session.showPreview(worker.MessagePreview{StreamID: said.stream, Text: said.text.String()})
			}
		}
	case "content_block_stop":
		delete(session.replyBlocks, partial.Index)
		if said, ok := session.asides[partial.Index]; ok {
			// Whole, whatever the last update left out.
			if strings.TrimSpace(said.text.String()) != "" && !said.envelope() {
				session.showPreview(worker.MessagePreview{StreamID: said.stream, Text: said.text.String()})
			}
			delete(session.asides, partial.Index)
		}
	}
	return nil
}

// aside is a text block as it is written.
type aside struct {
	stream string
	text   strings.Builder
	shown  time.Time
}

// envelope reports whether the text is the reply's own form written out as
// text, which is not for anyone's ears.
func (said *aside) envelope() bool {
	return strings.HasPrefix(strings.TrimSpace(said.text.String()), "{")
}

// offerPreview shows the reply so far, when there is more of it to show.
func (session *session) offerPreview(streamID, delta string) {
	preview, emit := session.previewBuffer.Add(streamID, delta, time.Now().UTC())
	if !emit {
		return
	}
	session.showPreview(preview)
}

// showPreview keeps only the newest preview waiting: a reader that falls
// behind skips to the latest text rather than holding up the stream.
func (session *session) showPreview(preview worker.MessagePreview) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.finished {
		return
	}
	select {
	case session.previews <- preview:
		return
	default:
	}
	select {
	case <-session.previews:
	default:
	}
	select {
	case session.previews <- preview:
	default:
	}
}

func isStructuredEnvelope(contract worker.OutputContract, text string) bool {
	field := worker.PreviewProseField(contract)
	if field == "" {
		return false
	}
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &object) != nil {
		return false
	}
	if _, ok := object[field]; !ok {
		return false
	}
	discriminator := "action"
	switch contract {
	case worker.OutputContractIntervention:
		discriminator = "effect"
	case worker.OutputContractSessionOpening:
		discriminator = "title"
	case worker.OutputContractAssistantTurn, worker.OutputContractAssistantPlanningTurn:
		discriminator = "actions"
	}
	_, ok := object[discriminator]
	return ok
}

func (session *session) userEvents(blocks []contentBlock, toolUseResult json.RawMessage) []worker.Event {
	events := make([]worker.Event, 0)
	if len(blocks) != 1 {
		// Claude's top-level tool_use_result describes one tool. Do not attach
		// ambiguous execution facts when several results share a message.
		toolUseResult = nil
	}
	for _, block := range blocks {
		if block.Type != "tool_result" || strings.TrimSpace(block.ToolUseID) == "" {
			continue
		}
		session.mu.Lock()
		tool := session.tools[block.ToolUseID]
		delete(session.tools, block.ToolUseID)
		session.mu.Unlock()
		if tool.Command != "" {
			events = append(events, commandToolEvent(tool, block.IsError, toolUseResult))
			continue
		}
		if tool.Path != "" && !block.IsError {
			events = append(events, fileToolEvent(tool))
			continue
		}
		text := finishedToolText(tool.Name, block.IsError)
		events = append(events, worker.Event{Type: worker.EventActivity, Text: text})
	}
	return events
}

func (session *session) describeTool(name string, input json.RawMessage) pendingTool {
	tool := pendingTool{Name: name}
	var fields struct {
		Command   string `json:"command"`
		FilePath  string `json:"file_path"`
		Path      string `json:"path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		Pattern   string `json:"pattern"`
		Query     string `json:"query"`
		URL       string `json:"url"`
	}
	if json.Unmarshal(input, &fields) != nil {
		return tool
	}
	switch name {
	case "Read":
		if publicPath, _, err := session.resolveFilePath(fields.FilePath); err == nil {
			tool.Target = publicPath
		}
		return tool
	case "Grep", "Glob":
		tool.Target = strings.TrimSpace(fields.Pattern)
		return tool
	case "WebSearch":
		tool.Target = strings.TrimSpace(fields.Query)
		return tool
	case "WebFetch":
		tool.Target = strings.TrimSpace(fields.URL)
		return tool
	}
	if name == "Bash" && strings.TrimSpace(fields.Command) != "" {
		tool.Command = strings.TrimSpace(fields.Command)
		return tool
	}
	if name != "Edit" && name != "Write" && name != "NotebookEdit" {
		return tool
	}
	path := fields.FilePath
	if path == "" {
		path = fields.Path
	}
	publicPath, fullPath, err := session.resolveFilePath(path)
	if err != nil {
		return tool
	}
	tool.Path = publicPath
	tool.Operation = worker.FileOperationModified
	if name == "Write" {
		if _, err := os.Lstat(fullPath); os.IsNotExist(err) {
			tool.Operation = worker.FileOperationCreated
		}
		additions := textLineCount(fields.Content)
		tool.Additions = &additions
		if tool.Operation == worker.FileOperationModified {
			if deletions, err := fileLineCount(fullPath); err == nil {
				tool.Deletions = &deletions
			}
		} else {
			deletions := 0
			tool.Deletions = &deletions
		}
	} else if name == "Edit" {
		additions := textLineCount(fields.NewString)
		deletions := textLineCount(fields.OldString)
		tool.Additions = &additions
		tool.Deletions = &deletions
	}
	return tool
}

func (session *session) resolveFilePath(path string) (string, string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "." || cleaned == "" {
		return "", "", errors.New("file path is required")
	}
	fullPath := cleaned
	if !filepath.IsAbs(fullPath) {
		fullPath = filepath.Join(session.workingDirectory, fullPath)
	}
	relative, err := filepath.Rel(session.workingDirectory, fullPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", "", errors.New("file path is outside the workspace")
	}
	return filepath.ToSlash(relative), fullPath, nil
}

func commandToolEvent(tool pendingTool, failed bool, rawResult json.RawMessage) worker.Event {
	exitCode, durationMS := commandResultFacts(rawResult)
	text := "Claude ran command: " + tool.Command
	if exitCode != nil {
		text = fmt.Sprintf("Claude ran command with exit code %d: %s", *exitCode, tool.Command)
	} else if failed {
		text = "Claude reported a failed command: " + tool.Command
	}
	return worker.Event{
		Type: worker.EventActivity, Text: text,
		Activity: &worker.Activity{
			Kind: worker.ActivityKindCommand, Command: tool.Command,
			ExitCode: exitCode, DurationMS: durationMS,
		},
	}
}

func commandResultFacts(raw json.RawMessage) (*int, *int64) {
	if len(raw) == 0 {
		return nil, nil
	}
	var result struct {
		ExitCode      *int   `json:"exit_code"`
		CamelExitCode *int   `json:"exitCode"`
		DurationMS    *int64 `json:"duration_ms"`
		CamelDuration *int64 `json:"durationMs"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil, nil
	}
	if result.ExitCode == nil {
		result.ExitCode = result.CamelExitCode
	}
	if result.DurationMS == nil {
		result.DurationMS = result.CamelDuration
	}
	return result.ExitCode, result.DurationMS
}

func fileToolEvent(tool pendingTool) worker.Event {
	stats := ""
	if tool.Additions != nil && tool.Deletions != nil {
		stats = fmt.Sprintf(" (+%d/-%d)", *tool.Additions, *tool.Deletions)
	}
	return worker.Event{
		Type: worker.EventActivity,
		Text: fmt.Sprintf("Claude %s %s%s.", tool.Operation, tool.Path, stats),
		Activity: &worker.Activity{
			Kind: worker.ActivityKindFileChange, Operation: tool.Operation,
			Path: tool.Path, Additions: tool.Additions, Deletions: tool.Deletions,
		},
	}
}

func textLineCount(text string) int {
	if text == "" {
		return 0
	}
	lines := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		lines++
	}
	return lines
}

func fileLineCount(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	// Counting lines does not need to retain their content, and SplitLines
	// handles a final line without a trailing newline.
	scanner.Split(bufio.ScanLines)
	lines := 0
	for scanner.Scan() {
		lines++
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	return lines, nil
}

func (session *session) translateResult(
	message streamMessage,
) ([]worker.Event, *worker.Result, error) {
	if message.Subtype != "success" || message.IsError {
		summary := strings.TrimSpace(message.Result)
		if summary == "" {
			summary = "Claude reported that the turn failed."
		}
		login := worker.IsLoginFailure(summary)
		session.mu.Lock()
		limited := session.limitRejected || worker.IsUsageLimit(summary)
		resetsAt := session.limitResetsAt
		session.mu.Unlock()
		if limited && resetsAt == nil {
			resetsAt = legacyLimitReset(summary)
		}
		return nil, &worker.Result{
			Outcome:           worker.OutcomeFailed,
			ProviderSessionID: session.providerSessionID,
			Summary:           summary,
			Usage:             message.Usage.tokenUsage(session.currentBilling(), message.TotalCostUSD),
			LoginRequired:     login,
			UsageLimited:      limited && !login,
			LimitResetsAt:     resetsAt,
		}, nil
	}
	if session.outputContract != "" {
		if len(message.StructuredOutput) == 0 || bytes.Equal(bytes.TrimSpace(message.StructuredOutput), []byte("null")) {
			return nil, nil, fmt.Errorf("%w: structured turn omitted structured_output", ErrProtocol)
		}
		resolved, err := worker.ResolveStructuredOutput(session.outputContract, message.StructuredOutput)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrProtocol, err)
		}
		session.mu.Lock()
		session.lastAgentMessage = resolved.Event.Text
		session.mu.Unlock()
		return []worker.Event{resolved.Event}, &worker.Result{
			Outcome: worker.OutcomeCompleted, Disposition: resolved.Disposition,
			ProviderSessionID: session.providerSessionID, Summary: resolved.Event.Text,
			Publication: resolved.Publication, Review: resolved.Review,
			InterventionEffect: resolved.InterventionEffect,
			ToolchainProposal:  resolved.ToolchainProposal,
			GoalDraft:          resolved.GoalDraft,
			ImplementationPlan: resolved.ImplementationPlan,
			EnvironmentRequest: resolved.EnvironmentRequest,
			HandoffBrief:       resolved.HandoffBrief,
			SessionTitle:       resolved.SessionTitle,
			VisionPlan:         resolved.VisionPlan,
			AssistantTurn:      resolved.AssistantTurn,
			Usage:              message.Usage.tokenUsage(session.currentBilling(), message.TotalCostUSD),
		}, nil
	}

	text := strings.TrimSpace(message.Result)
	session.mu.Lock()
	lastMessage := session.lastAgentMessage
	messageCount := session.agentMessages
	if text != "" && lastMessage == "" {
		session.lastAgentMessage = text
		lastMessage = text
	}
	session.mu.Unlock()
	events := make([]worker.Event, 0, 1)
	if text != "" && messageCount == 0 {
		// Claude normally repeats its final assistant text in the result record.
		// Emit the result only when the stream did not already carry an assistant
		// message, so API consumers never see the same answer twice.
		events = append(events, worker.Event{Type: worker.EventMessage, Text: text})
	}
	if lastMessage == "" {
		lastMessage = "Claude completed the turn."
	}
	return events, &worker.Result{
		Outcome: worker.OutcomeCompleted, Disposition: worker.DispositionSucceeded,
		ProviderSessionID: session.providerSessionID, Summary: lastMessage,
		Usage: message.Usage.tokenUsage(session.currentBilling(), message.TotalCostUSD),
	}, nil
}

func (session *session) verifyScope(providerSessionID string) error {
	if providerSessionID != session.providerSessionID {
		return fmt.Errorf(
			"%w: message session %q does not match %q",
			ErrProtocol, providerSessionID, session.providerSessionID,
		)
	}
	return nil
}

func (session *session) requireInitialized(providerSessionID string) error {
	if err := session.verifyScope(providerSessionID); err != nil {
		return err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if !session.initialized {
		return fmt.Errorf("%w: message arrived before init", ErrProtocol)
	}
	return nil
}

func (session *session) publish(events []worker.Event) bool {
	for _, event := range events {
		select {
		case session.events <- event:
		default:
			return false
		}
	}
	return true
}

func (session *session) abortProcess() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), session.shutdownTimeout)
		defer cancel()
		_, _ = session.process.ForceStop(ctx)
	}()
}

func (session *session) stopState() (bool, bool) {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.stopRequested, session.forced
}

func (session *session) complete(result worker.Result, err error) {
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return
	}
	session.finished = true
	session.result = result
	session.waitErr = err
	close(session.events)
	close(session.previews)
	close(session.done)
	session.mu.Unlock()
}

// structuredOutputTool is the tool Claude Code gives the model for a
// --json-schema reply: calling it is writing the reply.
const structuredOutputTool = "StructuredOutput"

// startedToolText announces a tool starting, naming its target when it has
// one; the assistant's activity line reads these (conversations).
func startedToolText(name, target string) string {
	if target = strings.Join(strings.Fields(target), " "); len(target) > 200 {
		target = strings.ToValidUTF8(target[:200], "") + "…"
	}
	switch {
	case name == "Read" && target != "":
		return "Claude started reading " + target + "."
	case (name == "Grep" || name == "Glob") && target != "":
		return "Claude started searching the workspace for " + target + "."
	case name == "WebSearch" && target != "":
		return "Claude started a web search: " + target + "."
	case name == "WebFetch" && target != "":
		return "Claude started a web request: " + target + "."
	}
	switch name {
	case structuredOutputTool:
		return "Claude started writing its reply."
	case "TodoWrite":
		return "Claude updated its plan."
	case "ToolSearch":
		return "Claude started looking for a tool."
	case "Edit", "Write", "NotebookEdit":
		return "Claude started a file change."
	case "WebSearch", "WebFetch":
		return "Claude started a web request."
	case "Task", "Agent":
		return "Claude started delegated agent work."
	case "Read", "Glob", "Grep":
		return "Claude started inspecting the workspace."
	default:
		return "Claude started a command or tool."
	}
}

func finishedToolText(name string, failed bool) string {
	result := "finished"
	if failed {
		result = "failed"
	}
	switch name {
	case "Edit", "Write", "NotebookEdit":
		return "Claude " + result + " a file change."
	case "WebSearch", "WebFetch":
		return "Claude " + result + " a web request."
	case "Task", "Agent":
		return "Claude " + result + " delegated agent work."
	case "Read", "Glob", "Grep":
		return "Claude " + result + " inspecting the workspace."
	default:
		return "Claude " + result + " a command or tool."
	}
}

// legacyLimitReset reads the reset time from Claude Code's older limit
// message, "Claude AI usage limit reached|<unix seconds>".
func legacyLimitReset(summary string) *time.Time {
	_, after, found := strings.Cut(summary, "|")
	if !found {
		return nil
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(after), 10, 64)
	if err != nil || seconds <= 0 {
		return nil
	}
	resetsAt := time.Unix(seconds, 0).UTC()
	return &resetsAt
}
