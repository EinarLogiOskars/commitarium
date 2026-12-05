package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

type deploymentConversationStub struct {
	conversationStub
	recorded []string
}

func (stub *deploymentConversationStub) RecordDeployment(projectID, commitID string, live bool) error {
	state := "down"
	if live {
		state = "live"
	}
	stub.recorded = append(stub.recorded, projectID+" "+commitID+" "+state)
	return nil
}

// The host reports each deployment that came up, failed or stopped; one
// that names no full commit, or is live at none, is refused.
func TestTheHostReportsDeployments(t *testing.T) {
	commit := strings.Repeat("b", 40)
	for _, test := range []struct {
		body string
		code int
		want string
	}{
		{`{"commit_id":"` + commit + `","live":true}`, http.StatusNoContent, "prj_test " + commit + " live"},
		{`{"commit_id":"","live":false}`, http.StatusNoContent, "prj_test  down"},
		{`{"commit_id":"main","live":true}`, http.StatusBadRequest, ""},
		{`{"commit_id":"","live":true}`, http.StatusBadRequest, ""},
	} {
		stub := &deploymentConversationStub{}
		api := &API{projects: &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}}, conversations: stub}
		request := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(test.body))
		request.SetPathValue("id", "prj_test")
		recorder := httptest.NewRecorder()
		api.reportDeploymentHandler(recorder, request)
		if recorder.Code != test.code || (test.want == "") != (len(stub.recorded) == 0) ||
			(test.want != "" && stub.recorded[0] != test.want) {
			t.Fatalf("%s: %d, recorded %v", test.body, recorder.Code, stub.recorded)
		}
	}
}
