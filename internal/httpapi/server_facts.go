package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
)

// serverFactsRecorder keeps what the host reports about where Commitarium
// runs (THIN_CLIENT_PLAN.md, T1), so Mayka knows it with no app open.
type serverFactsRecorder interface {
	SetServerFacts(facts conversations.ServerFacts) error
}

// reportServerFactsHandler records the host's description of its server, or
// of this computer. It changes nothing on the host.
func (api *API) reportServerFactsHandler(w http.ResponseWriter, r *http.Request) {
	var body conversations.ServerFacts
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	recorder, ok := api.conversations.(serverFactsRecorder)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	if err := recorder.SetServerFacts(body); err != nil {
		if errors.Is(err, conversations.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid_server_facts", err.Error())
			return
		}
		log.Printf("record the server's facts: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
