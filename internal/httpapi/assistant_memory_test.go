package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// The memory page adds, changes, lists, and deletes what Mayka remembers.
func TestTheMemoryRoutesKeepWhatMaykaRemembers(t *testing.T) {
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}
	agents := testAgents()
	service, err := conversations.NewService(conversations.Config{
		Root: t.TempDir(), WorkspaceRoot: t.TempDir(), Projects: projects, Agents: agents,
		Describer: chatDescriber{},
		Workers:   func(string) (workerhttp.Service, error) { return chatWorker{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{}, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, service, agents)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		answer := map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
		return recorder.Code, answer
	}
	const you = "/api/v1/assistant/memory/you"

	if code, listed := call(http.MethodGet, you, ""); code != http.StatusOK || len(listed["memories"].([]any)) != 0 {
		t.Fatalf("empty list: %d %v", code, listed)
	}
	code, added := call(http.MethodPost, you, `{"title":"Prefers short replies","detail":"Reads on the phone."}`)
	if code != http.StatusOK || added["by"] != "user" || added["id"] == "" {
		t.Fatalf("add: %d %v", code, added)
	}
	id := added["id"].(string)
	if code, _ := call(http.MethodPost, you, `{"title":"  "}`); code != http.StatusBadRequest {
		t.Fatalf("a memory without a title: %d", code)
	}
	if code, changed := call(http.MethodPut, you+"/"+id, `{"title":"Prefers very short replies"}`); code != http.StatusOK ||
		changed["title"] != "Prefers very short replies" {
		t.Fatalf("change: %d %v", code, changed)
	}
	if code, _ := call(http.MethodPut, you+"/mem_none", `{"title":"x"}`); code != http.StatusNotFound {
		t.Fatalf("changing a memory that is not kept: %d", code)
	}
	if code, listed := call(http.MethodGet, "/api/v1/assistant/memory/prj_test", ""); code != http.StatusOK ||
		len(listed["memories"].([]any)) != 0 {
		t.Fatalf("the project's memory holds the user's: %d %v", code, listed)
	}
	if code, _ := call(http.MethodGet, "/api/v1/assistant/memory/elsewhere", ""); code != http.StatusNotFound {
		t.Fatalf("an unknown scope: %d", code)
	}
	if code, _ := call(http.MethodDelete, you+"/"+id, ""); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := call(http.MethodDelete, you+"/"+id, ""); code != http.StatusNotFound {
		t.Fatalf("delete again: %d", code)
	}
}
