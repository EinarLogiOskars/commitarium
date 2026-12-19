package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
)

// Mayka's memory (MAYKA_MEMORY_PLAN.md, Decision 8): the user sees and fixes
// what she keeps, per scope: "you", a workspace's, or a project's.

type memoryKeeper interface {
	Memories(ctx context.Context, scope string) ([]conversations.Memory, error)
	SaveMemory(ctx context.Context, scope, id, title, detail string) (conversations.Memory, error)
	DeleteMemory(ctx context.Context, scope, id string) error
}

func (api *API) registerMemoryRoutes(mux *http.ServeMux) {
	const memory = "/api/v1/assistant/memory/{scope}"
	mux.HandleFunc("GET "+memory, api.listMemoriesHandler)
	mux.HandleFunc("POST "+memory, api.saveMemoryHandler)
	mux.HandleFunc("PUT "+memory+"/{id}", api.saveMemoryHandler)
	mux.HandleFunc("DELETE "+memory+"/{id}", api.deleteMemoryHandler)
}

func (api *API) memoryKeeper(w http.ResponseWriter) (memoryKeeper, bool) {
	keeper, ok := api.conversations.(memoryKeeper)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "Mayka's memory is unavailable")
	}
	return keeper, ok
}

func (api *API) listMemoriesHandler(w http.ResponseWriter, r *http.Request) {
	keeper, ok := api.memoryKeeper(w)
	if !ok {
		return
	}
	memories, err := keeper.Memories(r.Context(), r.PathValue("scope"))
	if err != nil {
		writeMemoryError(w, err)
		return
	}
	if memories == nil {
		memories = []conversations.Memory{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": memories}, "assistant memories")
}

type memoryRequest struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// saveMemoryHandler adds a memory (POST) or changes one (PUT .../{id}).
func (api *API) saveMemoryHandler(w http.ResponseWriter, r *http.Request) {
	keeper, ok := api.memoryKeeper(w)
	if !ok {
		return
	}
	var body memoryRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodPut && id == "" {
		writeError(w, http.StatusBadRequest, "invalid_memory", "name the memory to change")
		return
	}
	saved, err := keeper.SaveMemory(r.Context(), r.PathValue("scope"), id, body.Title, body.Detail)
	if err != nil {
		writeMemoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved, "assistant memory")
}

func (api *API) deleteMemoryHandler(w http.ResponseWriter, r *http.Request) {
	keeper, ok := api.memoryKeeper(w)
	if !ok {
		return
	}
	if err := keeper.DeleteMemory(r.Context(), r.PathValue("scope"), r.PathValue("id")); err != nil {
		writeMemoryError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeMemoryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conversations.ErrMemoryNotFound):
		writeError(w, http.StatusNotFound, "not_found", "memory not found")
	case errors.Is(err, conversations.ErrInvalidMemory):
		writeError(w, http.StatusBadRequest, "invalid_memory", err.Error())
	default:
		writeConversationError(w, err)
	}
}

type lookerUp interface {
	LookUp(ctx context.Context, attemptID, query string) (string, error)
}

// lookUpHandler is Mayka's look_up tool: what she remembers and what was
// said in her chats, for the words she asks about, during her turn.
func (api *API) lookUpHandler(w http.ResponseWriter, r *http.Request) {
	attemptID, ok := turnAttemptOf(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "this needs a turn's token")
		return
	}
	looker, ok := api.conversations.(lookerUp)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "looking up is unavailable")
		return
	}
	var body struct {
		Query string `json:"query"`
	}
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	result, err := looker.LookUp(r.Context(), attemptID, body.Query)
	switch {
	case errors.Is(err, conversations.ErrNotHerTurn):
		writeError(w, http.StatusConflict, "not_running_turn", "this turn has ended")
	case errors.Is(err, conversations.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_lookup", err.Error())
	case err != nil:
		log.Printf("look up for attempt %q: %v", attemptID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "the look-up failed")
	default:
		writeJSON(w, http.StatusOK, map[string]string{"result": result}, "look up")
	}
}
