package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

type environmentDecisionRequest struct {
	Reason string `json:"reason"`
}
type environmentCompletionRequest struct {
	ResolvedPackages map[string]string `json:"resolved_packages"`
}

// environmentProvisioningClaim names the host run that asks to provision.
type environmentProvisioningClaim struct {
	HostRun string `json:"host_run"`
}

// environmentRejectionResumer gets the lead going again after a rejection,
// even when its conversation cannot take the message as a reply.
type environmentRejectionResumer interface {
	ResumeAfterEnvironmentRejection(context.Context, projectenvironment.Request, string) error
}

func (api *API) listEnvironmentRequestsHandler(w http.ResponseWriter, r *http.Request) {
	requests, err := api.environments.ListByProject(r.Context(), r.PathValue("id"))
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": requests}, "environment requests")
}

func (api *API) getEnvironmentRequestHandler(w http.ResponseWriter, r *http.Request) {
	request, err := api.environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, request, "environment request")
}

func (api *API) approveEnvironmentRequestHandler(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	request, _, err := api.environments.Approve(r.Context(), r.PathValue("id"))
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, request, "approved environment request")
}

func (api *API) rejectEnvironmentRequestHandler(w http.ResponseWriter, r *http.Request) {
	var body environmentDecisionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	request, resumeErr, err := api.rejectEnvironmentRequest(r.Context(), r.PathValue("id"), body.Reason, byUser)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	if resumeErr != nil {
		log.Printf("resume run after environment rejection %q: %v", request.ID, resumeErr)
		writeError(w, http.StatusConflict, "environment_resume_failed", "the request was rejected but the agent conversation could not resume yet; retry this operation")
		return
	}
	writeJSON(w, http.StatusOK, request, "rejected environment request")
}

// Who declined a package request, as its lead is told.
const (
	byUser  = "The user"
	byMayka = "Mayka, the assistant who runs this work for the user,"
)

// rejectEnvironmentRequest declines a package request and gets its lead
// going again without the packages, for whoever declined it: the user with
// their button, or Mayka for work that is hers (assistant_packages.go). by
// opens what the lead is told ("The user", or who she is). It answers the
// request, and apart from that why the lead could not be resumed: the
// request is declined either way, and declining again resumes again.
func (api *API) rejectEnvironmentRequest(
	ctx context.Context, id, reason, by string,
) (request projectenvironment.Request, resumeErr, err error) {
	request, _, err = api.environments.Reject(ctx, id, reason)
	if err != nil {
		return projectenvironment.Request{}, nil, err
	}
	message := by + " declined the requested system packages. Continue in the existing managed environment, choose an alternative that does not require them, or explain why the work remains blocked."
	if request.Error != "" && request.Error != projectenvironment.DefaultRejectionReason {
		whose := "Her reason: "
		if by == byUser {
			whose = "The user's reason: "
		}
		message += " " + whose + request.Error
	}
	if resumer, ok := api.controller.(environmentRejectionResumer); ok {
		resumeErr = resumer.ResumeAfterEnvironmentRejection(ctx, request, message)
	} else {
		_, resumeErr = api.controller.SendCommand(ctx, request.SessionID, worker.Command{
			ID: request.ID + ":rejected", Type: worker.CommandMessage, Message: message,
		})
	}
	return request, resumeErr, nil
}

// beginEnvironmentProvisioningHandler hands an approved request to the
// host run that asks, once (THIN_CLIENT_PLAN.md, T2); anyone else gets 409.
func (api *API) beginEnvironmentProvisioningHandler(w http.ResponseWriter, r *http.Request) {
	var body environmentProvisioningClaim
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	if !validHostRun(body.HostRun) {
		writeError(w, http.StatusBadRequest, "invalid_host_run", "host_run names the host's run")
		return
	}
	request, _, err := api.environments.BeginProvisioning(r.Context(), r.PathValue("id"), body.HostRun)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	packages, err := api.environments.ApprovedPackages(r.Context())
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request": request, "approved_packages": packages}, "environment provisioning specification")
}

// approvedEnvironmentPackagesHandler returns the installation-wide approved
// package union without touching any request, so trusted Tauri can rebuild the
// derivative images when their base worker images change.
func (api *API) approvedEnvironmentPackagesHandler(w http.ResponseWriter, r *http.Request) {
	packages, err := api.environments.ApprovedPackages(r.Context())
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approved_packages": packages}, "approved environment packages")
}

func (api *API) completeEnvironmentProvisioningHandler(w http.ResponseWriter, r *http.Request) {
	var body environmentCompletionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	request, _, err := api.environments.Complete(r.Context(), r.PathValue("id"), body.ResolvedPackages)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	if _, err := api.controller.SendCommand(r.Context(), request.SessionID, worker.Command{
		ID: request.ID + ":ready", Type: worker.CommandMessage,
		Message: "The requested system packages were approved and Commitarium provisioned them for the managed agent and validation environments. Reconcile the workspace, confirm the required tools are now available, and continue the same implementation turn without repeating completed work.",
	}); err != nil {
		log.Printf("resume run after environment provisioning %q: %v", request.ID, err)
		writeError(w, http.StatusConflict, "environment_resume_failed", "the environment is ready but the agent conversation could not resume yet; retry this operation")
		return
	}
	writeJSON(w, http.StatusOK, request, "completed environment provisioning")
}

func (api *API) failEnvironmentProvisioningHandler(w http.ResponseWriter, r *http.Request) {
	var body environmentDecisionRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	request, _, err := api.environments.Fail(r.Context(), r.PathValue("id"), body.Reason)
	if err != nil {
		api.writeEnvironmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, request, "failed environment provisioning")
}

func (api *API) writeEnvironmentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projectenvironment.ErrNotFound):
		writeError(w, http.StatusNotFound, "environment_request_not_found", "environment request not found")
	case errors.Is(err, projectenvironment.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_environment_request", "the environment request is invalid")
	case errors.Is(err, projectenvironment.ErrConflict):
		writeError(w, http.StatusConflict, "environment_request_conflict", "the environment request is not in the required state")
	default:
		log.Printf("project environment request: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func decodeSingleJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1024*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one valid JSON object with no unknown fields")
		return false
	}
	return true
}

func emptyBody(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		writeError(w, http.StatusBadRequest, "invalid_body", "request body must be empty")
		return false
	}
	return true
}
