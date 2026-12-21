// Command commitarium-act is Mayka's tool server (ONE_MAYKA_PLAN.md,
// Decision 2). Her provider CLI starts it over stdio as an MCP server for one
// turn. Its tool act takes one of her actions and sends it to the
// coordinator with the turn's token; the answer says what became of it. Its
// tool look_up (MAYKA_MEMORY_PLAN.md, Decision 7) searches what she
// remembers and what was said in her chats.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

// answerWithin bounds one call: a provider gives up on a tool that does not
// answer (Codex after its tool timeout, 60 seconds unless set), so a slow
// apply is reported as still running well before that.
const answerWithin = 45 * time.Second

const (
	actRoute       = "/api/v1/assistant/act"
	lookupRoute    = "/api/v1/assistant/look-up"
	sayRoute       = "/api/v1/assistant/say"
	sayName        = "say"
	sayDescription = "Only on a voice call: say one short sentence aloud to the user right now, while you go on working. " +
		"What you are about to look at or start, or what you just found. Your message is said as well once you finish, " +
		"so do not repeat there what you said here."
	protocolVersion   = "2025-06-18"
	toolName          = "act"
	lookupName        = "look_up"
	lookupDescription = "Search what you remember and what the user and you said in your chats, archived ones included, " +
		"for what your turn does not show: an earlier decision, why something was dropped, what the user said before. " +
		"Give a few distinctive words; it answers the best matches with their chat and date."
	toolDescription = "Do one of your actions in Commitarium now, during this turn, and hear what became of it: " +
		"applied (with the work order's ID), queued and why, failed and why, or waiting as a card for the user's approval. " +
		"Takes one action, in the same shape as an item of your turn's actions list; call it once per action. " +
		"An action you already did with this tool needs no place in your turn's actions list."
)

func main() {
	server, err := newServer(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "commitarium-act:", err)
		os.Exit(1)
	}
	if err := server.serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "commitarium-act:", err)
		os.Exit(1)
	}
}

type server struct {
	endpoint   string
	lookup     string
	say        string
	credential string
	client     *http.Client
	within     time.Duration
}

func newServer(getenv func(string) string) (*server, error) {
	base := strings.TrimRight(strings.TrimSpace(getenv("COMMITARIUM_COORDINATOR_URL")), "/")
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("the worker did not provide a safe coordinator URL")
	}
	credential := strings.TrimSpace(getenv("COMMITARIUM_TURN_CREDENTIAL"))
	if credential == "" {
		return nil, errors.New("the worker did not provide this turn's credential")
	}
	return &server{endpoint: base + actRoute, lookup: base + lookupRoute, say: base + sayRoute, credential: credential, client: &http.Client{},
		within: answerWithin}, nil
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// serve answers MCP requests, one JSON-RPC message a line, until input ends.
func (server *server) serve(input io.Reader, output io.Writer) error {
	reader := bufio.NewReader(input)
	encoder := json.NewEncoder(output)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if reply, ok := server.handle(line); ok {
				if err := encoder.Encode(reply); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// handle answers one message; notifications get no answer.
func (server *server) handle(line []byte) (rpcReply, bool) {
	var message rpcMessage
	if err := json.Unmarshal(line, &message); err != nil {
		return rpcReply{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}}, true
	}
	if len(message.ID) == 0 || string(message.ID) == "null" {
		return rpcReply{}, false
	}
	reply := rpcReply{JSONRPC: "2.0", ID: message.ID}
	switch message.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(message.Params, &params)
		version := params.ProtocolVersion
		if version == "" {
			version = protocolVersion
		}
		reply.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "commitarium", "version": "1"},
		}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		reply.Result = map[string]any{"tools": []any{tool(), lookupTool(), sayTool()}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(message.Params, &params); err != nil || (params.Name != toolName && params.Name != lookupName && params.Name != sayName) {
			reply.Error = &rpcError{Code: -32602, Message: "unknown tool"}
			break
		}
		var text string
		var failed bool
		switch params.Name {
		case lookupName:
			text, failed = server.lookUp(params.Arguments)
		case sayName:
			text, failed = server.sayAloud(params.Arguments)
		default:
			text, failed = server.act(params.Arguments)
		}
		reply.Result = map[string]any{
			"content": []any{map[string]any{"type": "text", "text": text}},
			"isError": failed,
		}
	default:
		reply.Error = &rpcError{Code: -32601, Message: "method not found"}
	}
	return reply, true
}

// tool is act's description. It never edits the checkout, so it is marked
// read-only: Claude Code's plan mode and Codex's read-only sandbox let it
// run.
func tool() map[string]any {
	schema := worker.AssistantActionSchema()
	// A tool call fills in what its action needs; the rest is empty.
	schema["required"] = []string{"type", "reason", "take"}
	return map[string]any{
		"name":        toolName,
		"title":       "Act in Commitarium",
		"description": toolDescription,
		"inputSchema": schema,
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
	}
}

// lookupTool is look_up's description; it only reads.
func lookupTool() map[string]any {
	return map[string]any{
		"name":        lookupName,
		"title":       "Look up in your memory and chats",
		"description": lookupDescription,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "A few distinctive words to look for."},
			},
			"required":             []string{"query"},
			"additionalProperties": false,
		},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
	}
}

// sayTool is say's description; it changes nothing.
func sayTool() map[string]any {
	return map[string]any{
		"name":        sayName,
		"title":       "Say aloud on a call",
		"description": sayDescription,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "One short sentence, as you would say it."},
			},
			"required":             []string{"text"},
			"additionalProperties": false,
		},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
	}
}

// sayAloud hands the coordinator a sentence for the call, and returns its
// answer and whether the call failed.
func (server *server) sayAloud(arguments json.RawMessage) (string, bool) {
	if len(bytes.TrimSpace(arguments)) == 0 {
		return "Say what to say.", true
	}
	text, status, err := server.post(server.say, arguments)
	if err != nil {
		return "Commitarium could not be reached; go on without it.", true
	}
	return text, status != http.StatusOK
}

// lookUp asks the coordinator, and returns its answer and whether the call
// failed.
func (server *server) lookUp(arguments json.RawMessage) (string, bool) {
	if len(bytes.TrimSpace(arguments)) == 0 {
		return "Say what to look for.", true
	}
	text, status, err := server.post(server.lookup, arguments)
	if err != nil {
		return "Commitarium could not be reached; go on without it.", true
	}
	if status != http.StatusOK {
		return text, true
	}
	return text, false
}

// post sends a body with the turn's token and returns the answer's result,
// or its error message.
func (server *server) post(endpoint string, body []byte) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), server.within)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+server.credential)
	response, err := server.client.Do(request)
	if err != nil {
		return "", 0, err
	}
	defer response.Body.Close()
	var answer struct {
		Result string `json:"result"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	_ = json.Unmarshal(raw, &answer)
	if response.StatusCode == http.StatusOK && answer.Result != "" {
		return answer.Result, response.StatusCode, nil
	}
	if answer.Error.Message != "" {
		return answer.Error.Message, response.StatusCode, nil
	}
	return fmt.Sprintf("Commitarium refused it (HTTP %d).", response.StatusCode), response.StatusCode, nil
}

// act sends one action to the coordinator and returns its answer, and
// whether the call failed.
func (server *server) act(arguments json.RawMessage) (string, bool) {
	if len(bytes.TrimSpace(arguments)) == 0 {
		return "The action is missing.", true
	}
	ctx, cancel := context.WithTimeout(context.Background(), server.within)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.endpoint, bytes.NewReader(arguments))
	if err != nil {
		return "Commitarium could not be reached.", true
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+server.credential)
	response, err := server.client.Do(request)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "Still being applied: Commitarium shows what became of it after your turn. Do not do it again.", false
	}
	if err != nil {
		return "Commitarium could not be reached; list the action at the end of your turn instead.", true
	}
	defer response.Body.Close()
	var body struct {
		Result string `json:"result"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	_ = json.Unmarshal(raw, &body)
	if response.StatusCode == http.StatusOK && body.Result != "" {
		return body.Result, false
	}
	if body.Error.Message != "" {
		return body.Error.Message, true
	}
	return fmt.Sprintf("Commitarium refused the action (HTTP %d).", response.StatusCode), true
}
