package orchestration

import (
	"context"
	"log"

	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// SiblingDelivery brings a role's checkout of a workspace's read-only
// checkouts of its project's sibling projects up to date and answers those
// that are ready (workspace.Siblings).
type SiblingDelivery func(ctx context.Context, projectID string, role worker.Role, workspaceID string) ([]workspace.Sibling, error)

// DeliverSiblings has the turns of a project in a workspace read the
// workspace's other projects.
func (starter *RemoteLeadStarter) DeliverSiblings(deliver SiblingDelivery) {
	starter.siblings = deliver
}

// withSiblings refreshes the turn's sibling checkouts at its start and
// tells the agent where they are. A project moved out of the workspace is
// neither checked out nor named; one that cannot be read costs only itself.
func (starter *RemoteLeadStarter) withSiblings(ctx context.Context, request *workerhttp.PutAttemptRequest) {
	if starter.siblings == nil {
		return
	}
	assignment := request.Assignment
	ready, err := starter.siblings(ctx, assignment.ProjectID, worker.Role(assignment.Role), assignment.WorkspaceID)
	if err != nil {
		log.Printf("sibling checkouts of workspace %q: %v", assignment.WorkspaceID, err)
	}
	// A turn sent again has its note replaced, for the projects now.
	request.Instructions = workspace.WithoutSiblingsNote(request.Instructions)
	note := workspace.SiblingsNote(ready)
	if note != "" && len(request.Instructions)+len(note) <= workerhttp.MaxInstructionsBytes {
		request.Instructions += note
	}
}
