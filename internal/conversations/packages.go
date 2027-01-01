package conversations

import (
	"context"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
)

// Package requests: a lead whose work needs a system package its container
// lacks asks for it and waits. In work the user handed Mayka that answer is
// hers (approve_packages, decline_packages), through the same approval the
// user's buttons run, so handed work does not stop on it until the user is
// back. She is shown the request as what it is, and hears when installing
// failed.

// PackageRequestReader reads a project's package requests.
type PackageRequestReader interface {
	ListByProject(ctx context.Context, projectID string) ([]projectenvironment.Request, error)
}

// How the packages a waiting run asked for stand, for the watcher.
const (
	packagesInstalling = "installing"
	packagesFailed     = "failed"
)

// packageRequest is the request a run waits on, when it waits on one.
func packageRequest(
	ctx context.Context, reader PackageRequestReader, projectID string, run execution.Run,
) (projectenvironment.Request, bool) {
	if reader == nil || !execution.AwaitsEnvironment(run.Reason) {
		return projectenvironment.Request{}, false
	}
	requests, err := reader.ListByProject(ctx, projectID)
	if err != nil {
		return projectenvironment.Request{}, false
	}
	// Newest first: the run's latest request is the one it waits on.
	for _, request := range requests {
		if request.RunID == run.ID {
			return request, true
		}
	}
	return projectenvironment.Request{}, false
}

// packagesState is how a waiting run's package request stands once it was
// answered: being installed, or failed and why. Empty while it is only
// asked for, which the run's own wait already says.
func packagesState(ctx context.Context, reader PackageRequestReader, projectID string, run execution.Run) (string, string) {
	request, found := packageRequest(ctx, reader, projectID, run)
	if !found {
		return "", ""
	}
	switch request.Status {
	case projectenvironment.StatusApproved, projectenvironment.StatusProvisioning:
		return packagesInstalling, ""
	case projectenvironment.StatusFailed:
		return packagesFailed, request.Error
	}
	return "", ""
}

// packageNote describes, for a run that waits on a package request, what
// was asked for and why, how it stands, and whose it is to answer.
func (describer StateDescriber) packageNote(ctx context.Context, projectID string, run execution.Run) string {
	request, found := packageRequest(ctx, describer.Packages, projectID, run)
	if !found {
		return ""
	}
	note := "\n    Package request: its lead asks for the system packages " + strings.Join(request.SystemPackages, ", ") +
		" (Debian) in the agents' containers. The lead's reason: " + clip(request.Reason, 600)
	switch request.Status {
	case projectenvironment.StatusRequested:
		note += packageBrief
	case projectenvironment.StatusApproved, projectenvironment.StatusProvisioning:
		note += "\n    They are approved and being installed; the lead goes on by itself once they are. Nothing to do."
	case projectenvironment.StatusFailed:
		note += "\n    Installing them failed: " + clip(request.Error, 600) +
			"\n    Where the work is yours to finish: decline_packages has the lead go on without them (say in reason " +
			"what failed), or approve_packages tries once more when the failure looks passing, such as an interrupted " +
			"install; a second try is the user's. A package that does not exist will fail again. Otherwise tell the user plainly."
	case projectenvironment.StatusReady:
		note += "\n    They are installed, and the lead has yet to go on: continue it."
	case projectenvironment.StatusRejected:
		note += "\n    They were declined, and the lead has yet to go on: continue it."
	}
	return note
}

// packageBrief tells her the answer is hers where the work is. It is said
// with the request rather than in her system prompt, which has no room to
// spare (TestTheSystemPromptKeepsRoomInEveryChat).
const packageBrief = "\n    This is a request to answer, not a failure to recover. Where the work is yours to finish, the " +
	"answer is yours, so the work does not wait for the user: approve_packages (work_order_id, take true) when the " +
	"work reasonably needs them, and Commitarium installs them and the lead goes on; decline_packages (and why in " +
	"reason) when they look unrelated to the work or unsafe, and the lead goes on without. Say in your message what " +
	"you decided. Where the work is not yours to finish, ask the user."

// maxPackageRetries is how often Mayka approves again a request whose
// install failed: once more, for a failure that was passing. After that
// the next try is the user's, so a package that cannot be installed is not
// built, failed and announced for ever.
const maxPackageRetries = 1

// RetryPackages counts one more try of hers at a project's package request
// whose install failed, and reports whether she still had one.
func (service *Service) RetryPackages(_ context.Context, projectID, requestID string) bool {
	allowed := false
	if err := service.updateShared(projectID, func(shared *sharedState) bool {
		if shared.PackageRetries[requestID] >= maxPackageRetries {
			return false
		}
		if shared.PackageRetries == nil {
			shared.PackageRetries = map[string]int{}
		}
		shared.PackageRetries[requestID]++
		allowed = true
		return true
	}); err != nil {
		// Uncounted, it waits for the user: the bound is what holds.
		return false
	}
	return allowed
}
