package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
)

func actServer(t *testing.T, stub *conversationStub) (Callers, http.Handler) {
	t.Helper()
	callers, err := NewCallers(testOwnerToken)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{conversations: stub}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+actRoute, api.actHandler)
	mux.HandleFunc("GET /api/v1/projects", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return callers, callers.Guard(mux)
}

func act(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// A turn token reaches the act route for its own attempt, and nothing else.
func TestATurnTokenOpensOnlyActForItsAttempt(t *testing.T) {
	stub := &conversationStub{actResult: "Applied: create work order “Dark mode”."}
	callers, handler := actServer(t, stub)
	token := callers.TurnToken("chat_prj_x_main_t3")

	response := act(handler, http.MethodPost, actRoute, token, `{"type":"create_work_order","title":"Dark mode"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("act = %d %s", response.Code, response.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["result"] != stub.actResult {
		t.Fatalf("body = %s", response.Body)
	}
	if got := stub.acted["chat_prj_x_main_t3"]; len(got) != 1 || got[0].Title != "Dark mode" {
		t.Fatalf("acted = %+v", stub.acted)
	}

	if response := act(handler, http.MethodGet, "/api/v1/projects", token, ""); response.Code != http.StatusUnauthorized {
		t.Errorf("a turn token listed projects: %d", response.Code)
	}
	forged := strings.Replace(token, "chat_prj_x_main_t3", "chat_prj_y_main_t3", 1)
	if response := act(handler, http.MethodPost, actRoute, forged, `{"type":"close_work_order"}`); response.Code != http.StatusUnauthorized {
		t.Errorf("a token moved to another attempt was let in: %d", response.Code)
	}
	if response := act(handler, http.MethodPost, actRoute, callers.RunToken("prj_x", "fea_x"), `{"type":"close_work_order"}`); response.Code != http.StatusUnauthorized {
		t.Errorf("a run token reached act: %d", response.Code)
	}
	if response := act(handler, http.MethodPost, actRoute, testOwnerToken, `{"type":"close_work_order"}`); response.Code != http.StatusUnauthorized {
		t.Errorf("the owner token acted without a turn: %d", response.Code)
	}
	if len(stub.acted) != 1 {
		t.Fatalf("refused calls acted: %+v", stub.acted)
	}
}

func TestActSaysWhenTheTurnHasEnded(t *testing.T) {
	stub := &conversationStub{actErr: conversations.ErrNotHerTurn}
	callers, handler := actServer(t, stub)
	response := act(handler, http.MethodPost, actRoute, callers.TurnToken("att_1"), `{"type":"start_work_order","work_order_id":"fea_1"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "turn has ended") {
		t.Fatalf("act = %d %s", response.Code, response.Body)
	}
	if response := act(handler, http.MethodPost, actRoute, callers.TurnToken("att_1"), `{}`); response.Code != http.StatusBadRequest {
		t.Fatalf("an action without a type = %d", response.Code)
	}
}
