package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
)

// "Fix with an agent" on a preview that fails (THIN_CLIENT_PLAN.md, T3): the
// coordinator picks the agents, opens a session, and sends its first message
// from its own preview rules. The session is the user's to continue.

type previewFixSessionResponse struct {
	FeatureID string `json:"feature_id"`
}

var commitIDPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// previewFixMessage is the first message of a session that fixes a preview
// with the user.
func previewFixMessage(body previewFailureRequest) string {
	opening := "The preview fails to start."
	if commit := strings.ToLower(strings.TrimSpace(body.CommitID)); commitIDPattern.MatchString(commit) {
		opening = "The preview of commit " + commit + " fails to start."
	}
	message := opening + " Let's fix the compose setup or the app together so it starts, keeping these rules:\n\n" +
		previewRules
	if failure := strings.TrimSpace(body.Error); failure != "" {
		message += "\n\nError and recent output:\n\n```\n" + failure + "\n```"
	}
	if body.Evidence != nil && len(body.Evidence.Services) > 0 {
		message += "\n\nWhat each container did:\n\n" + boundedText(body.Evidence.Technical(), 24*1024)
	}
	return message
}

// previewFixSessionHandler opens a session that fixes the project's preview
// with the user, on the suggested agents, and sends its first message. The
// Idempotency-Key makes a retry answer the same session; a session whose
// first message could not be sent is removed, so none is left empty.
func (api *API) previewFixSessionHandler(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
		return
	}
	var body previewFailureRequest
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	body.bound()
	projectID := r.PathValue("id")
	messenger, ok := api.realWorkflow.(sessionMessenger)
	if !ok || api.starter == nil {
		writeError(w, http.StatusServiceUnavailable, "sessions_unavailable", "sessions need real agents")
		return
	}
	ctx := r.Context()
	startKey := "preview-fix-session:" + key
	command := worker.Command{ID: startKey, Type: worker.CommandMessage, Message: previewFixMessage(body)}

	unlock := api.previewFixSessions.lock(startKey)
	defer unlock()

	// A retry: the first try opened the session; its message is sent again
	// under the same command, which the session takes once.
	if run, err := api.execution.GetRun(ctx, runIDForKey(startKey)); err == nil {
		if _, err := api.features.GetByID(ctx, projectID, run.FeatureID); err != nil {
			if errors.Is(err, feature.ErrNotFound) {
				writeError(w, http.StatusConflict, "idempotency_conflict",
					"this Idempotency-Key was used for a session that is gone; send a new one")
				return
			}
			log.Printf("load the preview fix session %q: %v", run.FeatureID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			return
		}
		if _, err := messenger.SendSessionMessage(ctx, run.ID, command); err != nil {
			writeSessionError(w, run.FeatureID, "send the first message to", err)
			return
		}
		writeJSON(w, http.StatusOK, previewFixSessionResponse{FeatureID: run.FeatureID}, "preview fix session")
		return
	}

	choice, err := api.runnableSuggestion(ctx)
	if err != nil {
		if !writeChoiceError(w, err) {
			log.Printf("suggest agents to fix the preview of project %q: %v", projectID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}
	if !api.toolchainReady(w, r, projectID) {
		return
	}
	created, err := api.features.Create(ctx, projectID, "", "", feature.SettingsOverrides{
		Kind: feature.KindSession, AgentProviders: &choice.providers, AgentModels: &choice.models,
	})
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			writeError(w, http.StatusNotFound, "project_not_found", "project not found")
			return
		}
		log.Printf("create the preview fix session of project %q: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	// Starting writes its own refusals; they reach the caller only after the
	// session is removed.
	started := &capturedResponse{header: http.Header{}}
	run, ok := api.startFeature(started, r, created, startKey, nil)
	if !ok {
		api.discardSession(ctx, created, startKey)
		started.copyTo(w)
		return
	}
	if _, err := messenger.SendSessionMessage(ctx, run.ID, command); err != nil {
		api.discardSession(ctx, created, startKey)
		writeSessionError(w, created.ID, "send the first message to", err)
		return
	}
	writeJSON(w, http.StatusCreated, previewFixSessionResponse{FeatureID: created.ID}, "preview fix session")
}

// discardSession removes a session that never got its first message,
// stopping its agent first.
func (api *API) discardSession(ctx context.Context, session feature.Feature, key string) {
	if api.featureDeletion == nil {
		log.Printf("remove the empty session %q: deletion is unavailable", session.ID)
		return
	}
	ctx = context.WithoutCancel(ctx)
	if _, err := api.featureDeletion.ForceDelete(ctx, session.ProjectID, session.ID, key+":discard"); err != nil {
		log.Printf("remove the empty session %q: %v", session.ID, err)
	}
}

// keyedLocks serializes work per key, so a retry waits for its first try
// while other keys go on.
type keyedLocks struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
	// toldAt is when Mayka was last asked about a key (bring-in).
	toldAt map[string]time.Time
}

type keyedLock struct {
	sync.Mutex
	users int
}

// lock takes the key's lock and returns its release.
func (locks *keyedLocks) lock(key string) func() {
	locks.mu.Lock()
	if locks.locks == nil {
		locks.locks = map[string]*keyedLock{}
	}
	held, ok := locks.locks[key]
	if !ok {
		held = &keyedLock{}
		locks.locks[key] = held
	}
	held.users++
	locks.mu.Unlock()
	held.Lock()
	return func() {
		held.Unlock()
		locks.mu.Lock()
		held.users--
		if held.users == 0 {
			delete(locks.locks, key)
		}
		locks.mu.Unlock()
	}
}

// capturedResponse holds a response a step wrote, to send it only later.
type capturedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (response *capturedResponse) Header() http.Header { return response.header }

func (response *capturedResponse) WriteHeader(status int) {
	if response.status == 0 {
		response.status = status
	}
}

func (response *capturedResponse) Write(data []byte) (int, error) {
	if response.status == 0 {
		response.status = http.StatusOK
	}
	return response.body.Write(data)
}

func (response *capturedResponse) copyTo(w http.ResponseWriter) {
	for name, values := range response.header {
		w.Header()[name] = values
	}
	status := response.status
	if status == 0 {
		status = http.StatusInternalServerError
	}
	w.WriteHeader(status)
	_, _ = w.Write(response.body.Bytes())
}
