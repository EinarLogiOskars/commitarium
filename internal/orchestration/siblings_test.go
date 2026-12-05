package orchestration

import (
	"context"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// A turn's brief names the sibling checkouts its role's checkout was given
// for the projects in its workspace now: sent again, the note is replaced,
// and once the project left the workspace it is gone.
func TestTurnsNameTheirSiblingCheckouts(t *testing.T) {
	var asked []string
	current := []workspace.Sibling{{ProjectID: "prj_api", ProjectName: "API", RepositoryName: "api"}}
	starter := &RemoteLeadStarter{}
	starter.DeliverSiblings(func(_ context.Context, projectID string, role worker.Role, workspaceID string) ([]workspace.Sibling, error) {
		asked = append(asked, projectID+" "+string(role)+" "+workspaceID)
		return current, nil
	})
	request := workerhttp.PutAttemptRequest{
		Assignment:   workerhttp.Assignment{ProjectID: "prj_ui", Role: workerhttp.Role(worker.RoleReviewer), WorkspaceID: "wsp_fea_ui"},
		Instructions: "Review the change.",
	}
	starter.withSiblings(t.Context(), &request)
	if asked[0] != "prj_ui reviewer wsp_fea_ui" ||
		!strings.Contains(request.Instructions, ".commitarium/siblings/api/: API") ||
		!strings.Contains(request.Instructions, "OpenAPI contract") {
		t.Fatalf("asked %v, brief:\n%s", asked, request.Instructions)
	}
	starter.withSiblings(t.Context(), &request)
	if strings.Count(request.Instructions, ".commitarium/siblings/api/") != 1 {
		t.Fatalf("the note is doubled:\n%s", request.Instructions)
	}
	current = nil
	starter.withSiblings(t.Context(), &request)
	if request.Instructions != "Review the change." {
		t.Fatalf("a former workspace's note stays:\n%s", request.Instructions)
	}
}
