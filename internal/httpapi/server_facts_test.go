package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
)

type serverFactsStub struct {
	conversationStub
	kept []conversations.ServerFacts
}

func (stub *serverFactsStub) SetServerFacts(facts conversations.ServerFacts) error {
	if facts.Place != conversations.PlaceServer && facts.Place != conversations.PlaceComputer {
		return fmt.Errorf("%w: place", conversations.ErrInvalid)
	}
	stub.kept = append(stub.kept, facts)
	return nil
}

// The host reports what its server is like; a report the coordinator does
// not know is refused.
func TestTheHostReportsTheServersFacts(t *testing.T) {
	for _, test := range []struct {
		body string
		code int
	}{
		{`{"place":"server","text":"Homelab: off","apps":[{"project_id":"prj_a","address":"a.example.com"}]}`, http.StatusNoContent},
		{`{"place":"computer","text":"No server"}`, http.StatusNoContent},
		{`{"place":"moon","text":"x"}`, http.StatusBadRequest},
		{`{"place":"server","text":"x","extra":1}`, http.StatusBadRequest},
	} {
		stub := &serverFactsStub{}
		api := &API{conversations: stub}
		request := httptest.NewRequest(http.MethodPut, "/api/v1/server/facts", strings.NewReader(test.body))
		recorder := httptest.NewRecorder()
		api.reportServerFactsHandler(recorder, request)
		if recorder.Code != test.code || (test.code == http.StatusNoContent) != (len(stub.kept) == 1) {
			t.Fatalf("%s: %d, kept %v", test.body, recorder.Code, stub.kept)
		}
	}
}
