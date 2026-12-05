package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testServer(t *testing.T, handler http.HandlerFunc) *server {
	t.Helper()
	coordinator := httptest.NewServer(handler)
	t.Cleanup(coordinator.Close)
	env := map[string]string{"COMMITARIUM_COORDINATOR_URL": coordinator.URL + "/", "COMMITARIUM_TURN_CREDENTIAL": "turn.att_1.abc"}
	server, err := newServer(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func session(t *testing.T, server *server, lines ...string) []map[string]any {
	t.Helper()
	var output strings.Builder
	if err := server.serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &output); err != nil {
		t.Fatal(err)
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var reply map[string]any
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("reply %q: %v", line, err)
		}
		replies = append(replies, reply)
	}
	return replies
}

func TestActSpeaksMCPAndSendsTheAction(t *testing.T) {
	var got struct{ auth, path, body string }
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.auth, got.path, got.body = r.Header.Get("Authorization"), r.URL.Path, string(body)
		_, _ = w.Write([]byte(`{"result":"Applied: create work order “Dark mode”. Work order fea_9."}`))
	})
	replies := session(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"act","arguments":{"type":"create_work_order","title":"Dark mode","reason":"asked","take":true}}}`,
	)
	if len(replies) != 3 {
		t.Fatalf("replies = %v", replies)
	}
	if version := replies[0]["result"].(map[string]any)["protocolVersion"]; version != "2025-03-26" {
		t.Fatalf("protocol version = %v", version)
	}
	tools := replies[1]["result"].(map[string]any)["tools"].([]any)
	act := tools[0].(map[string]any)
	if act["name"] != "act" || act["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Fatalf("tool = %v", act)
	}
	called := replies[2]["result"].(map[string]any)
	text := called["content"].([]any)[0].(map[string]any)["text"]
	if called["isError"] != false || !strings.Contains(text.(string), "fea_9") {
		t.Fatalf("call = %v", called)
	}
	if got.auth != "Bearer turn.att_1.abc" || got.path != actRoute || !strings.Contains(got.body, `"title":"Dark mode"`) {
		t.Fatalf("sent %+v", got)
	}
}

func TestActSaysWhatWentWrong(t *testing.T) {
	server := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"not_running_turn","message":"this turn has ended; list what is left at the end of your turn"}}`))
	})
	if text, failed := server.act(json.RawMessage(`{"type":"close_work_order"}`)); !failed || !strings.Contains(text, "turn has ended") {
		t.Fatalf("act = %q, %v", text, failed)
	}
	release := make(chan struct{})
	slow := testServer(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	slow.within = 50 * time.Millisecond
	if text, failed := slow.act(json.RawMessage(`{"type":"close_work_order"}`)); failed || !strings.HasPrefix(text, "Still being applied") {
		t.Fatalf("slow act = %q, %v", text, failed)
	}
}

func TestActNeedsItsTurnsCredential(t *testing.T) {
	if _, err := newServer(func(name string) string {
		return map[string]string{"COMMITARIUM_COORDINATOR_URL": "http://coordinator:8080"}[name]
	}); err == nil {
		t.Fatal("started without a credential")
	}
}
