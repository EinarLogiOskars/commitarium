package forgejo

import (
	"net/http"
	"strings"
	"testing"
)

// A deployed commit holds a merge when Forgejo's compare of the two lists
// no commits the deployed one lacks; a failed compare is an error, never a
// guess.
func TestClientTellsWhetherACommitHoldsAnother(t *testing.T) {
	deployed, merged := strings.Repeat("c", 40), strings.Repeat("b", 40)
	for _, test := range []struct {
		name     string
		status   int
		body     string
		contains bool
		fails    bool
	}{
		{"holds it", http.StatusOK, `{"total_commits":0,"commits":[]}`, true, false},
		{"lacks it", http.StatusOK, `{"total_commits":3,"commits":[{},{},{}]}`, false, false},
		{"unknown commit", http.StatusNotFound, `{}`, false, true},
		{"unavailable", http.StatusBadGateway, `{}`, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newBranchTestClient(t, func(request *http.Request) (*http.Response, error) {
				if request.Method != http.MethodGet ||
					request.URL.Path != "/api/v1/repos/owner/repository/compare/"+deployed+"..."+merged {
					t.Fatalf("unexpected request %s %s", request.Method, request.URL)
				}
				return jsonResponse(test.status, test.body), nil
			})
			contains, err := client.CommitContains(t.Context(), "owner", "repository", deployed, merged)
			if contains != test.contains || (err != nil) != test.fails {
				t.Fatalf("contains=%t err=%v", contains, err)
			}
		})
	}
	same, err := (&Client{}).CommitContains(t.Context(), "owner", "repository", merged, merged)
	if err != nil || !same {
		t.Fatalf("a commit holds itself: %t %v", same, err)
	}
	if _, err := (&Client{}).CommitContains(t.Context(), "owner", "repository", "main", merged); err == nil {
		t.Fatal("a branch name was accepted as a commit")
	}
}
