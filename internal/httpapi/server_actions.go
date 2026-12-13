package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
)

// The server's cards run on its host (THIN_CLIENT_PLAN.md, T1). The host
// asks for the cards waiting for it, waiting a while when there are none,
// claims one, applies it and reports how it went. Only the owner token
// reaches these routes, as every route but a turn's and a run's.

// hostApplier queues a server card the user approved for the host.
type hostApplier interface {
	ApplyOnHost(ctx context.Context, scope, actionID string) (conversations.Conversation, error)
}

// ServerActionService is what the host's routes need.
type ServerActionService interface {
	PendingServerActions(ctx context.Context, hostRun string, wait time.Duration) ([]serveractions.Job, error)
	ClaimServerAction(ctx context.Context, id, hostRun string) (serveractions.Job, error)
	BeatServerAction(ctx context.Context, id, hostRun string) error
	FinishServerAction(ctx context.Context, id, hostRun string, result serveractions.Result) error
}

const (
	// maxServerActionWait bounds how long the host's request waits for a
	// card.
	maxServerActionWait = 30 * time.Second
	maxHostRun          = 100
)

type serverActionClaim struct {
	HostRun string `json:"host_run"`
}

type serverActionDone struct {
	HostRun       string `json:"host_run"`
	Outcome       string `json:"outcome"`
	Failed        bool   `json:"failed,omitempty"`
	NeedsApproval bool   `json:"needs_approval,omitempty"`
}

func (api *API) registerServerActionRoutes(mux *http.ServeMux, actions ServerActionService) {
	mux.HandleFunc("GET /api/v1/server-actions", func(w http.ResponseWriter, r *http.Request) {
		hostRun := r.URL.Query().Get("host_run")
		if !validHostRun(hostRun) {
			writeError(w, http.StatusBadRequest, "invalid_host_run", "host_run names the host's run")
			return
		}
		wait := time.Duration(0)
		if asked := r.URL.Query().Get("wait"); asked != "" {
			seconds, err := strconv.Atoi(asked)
			if err != nil || seconds < 0 {
				writeError(w, http.StatusBadRequest, "invalid_wait", "wait is a number of seconds")
				return
			}
			wait = min(time.Duration(seconds)*time.Second, maxServerActionWait)
		}
		jobs, err := actions.PendingServerActions(r.Context(), hostRun, wait)
		if err != nil {
			writeConversationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"actions": jobs}, "server actions")
	})
	mux.HandleFunc("POST /api/v1/server-actions/{id}/claim", func(w http.ResponseWriter, r *http.Request) {
		var body serverActionClaim
		if !decodeSingleJSON(w, r, &body) {
			return
		}
		if !validHostRun(body.HostRun) {
			writeError(w, http.StatusBadRequest, "invalid_host_run", "host_run names the host's run")
			return
		}
		job, err := actions.ClaimServerAction(r.Context(), r.PathValue("id"), body.HostRun)
		if err != nil {
			writeConversationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, job, "claimed server action")
	})
	// The run that claimed a card says about once a minute that it still
	// applies it; one silent for five minutes fails it.
	mux.HandleFunc("POST /api/v1/server-actions/{id}/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var body serverActionClaim
		if !decodeSingleJSON(w, r, &body) {
			return
		}
		if !validHostRun(body.HostRun) {
			writeError(w, http.StatusBadRequest, "invalid_host_run", "host_run names the host's run")
			return
		}
		if err := actions.BeatServerAction(r.Context(), r.PathValue("id"), body.HostRun); err != nil {
			writeConversationError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/server-actions/{id}/done", func(w http.ResponseWriter, r *http.Request) {
		var body serverActionDone
		if !decodeSingleJSON(w, r, &body) {
			return
		}
		if !validHostRun(body.HostRun) {
			writeError(w, http.StatusBadRequest, "invalid_host_run", "host_run names the host's run")
			return
		}
		err := actions.FinishServerAction(r.Context(), r.PathValue("id"), body.HostRun, serveractions.Result{
			Outcome: body.Outcome, Failed: body.Failed, NeedsApproval: body.NeedsApproval,
		})
		if err != nil {
			writeConversationError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func validHostRun(hostRun string) bool {
	return hostRun != "" && len(hostRun) <= maxHostRun && strings.TrimSpace(hostRun) == hostRun
}
