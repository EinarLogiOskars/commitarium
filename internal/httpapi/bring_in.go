package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Bring in (THIN_CLIENT_PLAN.md, T3 slice 5): the app prepares a patch of
// the commits on the user's computer and confirms it with the user; the
// coordinator stores it and creates and starts the work order that applies
// it, once for each local head commit. The work order's title carries the
// commit, which the app's Pull looks for to know the work has merged.

// BringInTitlePrefix starts the title of the work order that brings local
// changes in; the first 12 characters of the local head commit follow.
const BringInTitlePrefix = "Bring in local changes "

// maxBringInBody is the patch at its largest as base64, with room for the
// rest of the request.
const maxBringInBody = documents.MaxBytes*4/3 + 64<<10

var bringInCommitPattern = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

type bringInRequest struct {
	HeadCommitID string   `json:"head_commit_id"`
	Commits      int      `json:"commits"`
	Files        []string `json:"files"`
	PatchBase64  string   `json:"patch_base64"`
	// Chat is the chat the user brought the changes in from, where Mayka
	// hears of it; empty is the project's most recently used one.
	Chat string `json:"chat,omitempty"`
}

type bringInResponse struct {
	Document    documents.Document `json:"document"`
	WorkOrderID string             `json:"work_order_id,omitempty"`
	Started     bool               `json:"started"`
	Chat        string             `json:"chat,omitempty"`
	Message     string             `json:"message"`
}

// bringInNames are the document and the work order title of a local head
// commit.
func bringInNames(head string) (string, string) {
	short := head[:12]
	return "local-changes-" + short + ".patch", BringInTitlePrefix + short
}

// bringInBrief is the work order's description: what to apply, and how.
func bringInBrief(commits int, files []string) string {
	brief := fmt.Sprintf("Apply the attached patch, %d commit%s made on the user's computer, onto the current "+
		"default branch, for example with `git apply --3way`. Resolve any conflicts keeping the intent of both "+
		"sides. Build nothing else.", commits, map[bool]string{true: "", false: "s"}[commits == 1])
	listed := make([]string, 0, 30)
	for _, file := range files {
		file = strings.TrimSpace(file)
		if file == "" || len(file) > 300 || strings.ContainsAny(file, "\n\r") {
			continue
		}
		if len(listed) == cap(listed) {
			brief += fmt.Sprintf("\n\nIt changes %s, and more.", strings.Join(listed, ", "))
			return brief
		}
		listed = append(listed, file)
	}
	if len(listed) > 0 {
		brief += "\n\nIt changes " + strings.Join(listed, ", ") + "."
	}
	return brief
}

// bringInHandler stores the patch and creates and starts the work order
// that applies it. A retry or a second click for the same head commit
// answers the same document and work order.
func (api *API) bringInHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if api.documents == nil || api.features == nil || api.starter == nil {
		writeError(w, http.StatusServiceUnavailable, "bring_in_unavailable", "bringing changes in needs real agents")
		return
	}
	var body bringInRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBringInBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeBringInTooLarge(w)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_json",
			"the request must be JSON with head_commit_id, commits, files and patch_base64")
		return
	}
	head := strings.ToLower(strings.TrimSpace(body.HeadCommitID))
	if !bringInCommitPattern.MatchString(head) || body.Commits < 1 {
		writeError(w, http.StatusBadRequest, "invalid_bring_in", "the changes need their local commit and how many commits they hold")
		return
	}
	patch, err := base64.StdEncoding.DecodeString(body.PatchBase64)
	if err != nil || len(patch) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_bring_in", "the patch must be base64 and not empty")
		return
	}
	if len(patch) > documents.MaxBytes {
		writeBringInTooLarge(w)
		return
	}
	ctx := r.Context()
	if _, err := api.projects.GetByID(ctx, projectID); err != nil {
		writeDocumentError(w, projectID, err)
		return
	}

	lockKey := "bring-in:" + projectID + ":" + head
	unlock := api.bringIns.lock(lockKey)
	defer unlock()

	listed, err := api.features.List(ctx, projectID)
	if err != nil {
		log.Printf("list the work orders of project %q to bring changes in: %v", projectID, err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	name, title := bringInNames(head)
	api.removeDoneBringIns(ctx, projectID, name, listed)
	// The same name for the same commit: a retry replaces the document.
	stored, err := api.documents.Add(ctx, projectID, name, patch)
	if errors.Is(err, documents.ErrTooMany) {
		writeError(w, http.StatusConflict, "too_many_documents",
			fmt.Sprintf("The project already holds %d documents, the most it can. Remove some on its Documents "+
				"page, then bring the changes in again.", documents.MaxDocuments))
		return
	}
	if err != nil {
		writeDocumentError(w, projectID, err)
		return
	}
	response := bringInResponse{Document: stored, Chat: api.bringInChat(ctx, projectID, body.Chat)}

	existing, started := api.bringInWorkOrder(ctx, title, listed)
	if started {
		response.WorkOrderID, response.Started = existing.ID, true
		response.Message = "Mayka is bringing your changes in. Pull once that work order merges."
		writeJSON(w, http.StatusOK, response, "bring in")
		return
	}

	workOrder := existing
	created := existing.ID == ""
	if created {
		if !api.toolchainReady(w, r, projectID) {
			return
		}
		choice, err := api.runnableSuggestion(ctx)
		if err != nil {
			if !writeChoiceError(w, err) {
				log.Printf("suggest agents to bring changes into project %q: %v", projectID, err)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
			return
		}
		// Mayka sees it through to the merge, as when she created it.
		workOrder, err = api.features.Create(ctx, projectID, title,
			documents.WithAttached(bringInBrief(body.Commits, body.Files), []string{name}),
			feature.SettingsOverrides{
				AgentProviders: &choice.providers, AgentModels: &choice.models, CreatedBy: feature.CreatedByAssistant,
			})
		if err != nil {
			if errors.Is(err, project.ErrNotFound) {
				writeError(w, http.StatusNotFound, "project_not_found", "project not found")
				return
			}
			log.Printf("create the bring-in work order of project %q: %v", projectID, err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			return
		}
	}
	response.WorkOrderID = workOrder.ID

	// A refused start leaves the work order for Mayka or the user to start;
	// the changes are in either way.
	clarification := false
	refusal := &capturedResponse{header: http.Header{}}
	_, response.Started = api.startFeature(refusal, r, workOrder, bringInStartKey(workOrder), &startRunRequest{
		Steps: &workStepsRequest{Clarification: &clarification},
	})
	reason := ""
	if response.Started {
		response.Message = "Mayka is bringing your changes in. Pull once that work order merges."
	} else {
		reason = refusalReason(refusal)
		response.Message = "Your changes are in the work order “" + workOrder.Title + "”, but it could not start " +
			"yet. Mayka will start it, or you can start it from the work order."
	}
	// Mayka hears of a new work order, and of one a retry started; a retry
	// that could not start it either tells her nothing new.
	if created || response.Started {
		tellIn := ""
		if body.Chat != "" && response.Chat == body.Chat {
			tellIn = body.Chat
		}
		api.tellOfBringIn(ctx, projectID, tellIn, workOrder, name, body.Commits, created, reason)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, response, "bring in")
}

func writeBringInTooLarge(w http.ResponseWriter) {
	writeError(w, http.StatusRequestEntityTooLarge, "bring_in_too_large",
		fmt.Sprintf("These changes are larger than %d MB, too large to bring in. Push them to a repository, "+
			"link the project to it, and Pull instead.", documents.MaxBytes/1024/1024))
}

// bringInStartKey starts one work order once; a work order made after
// another for the same commit was cancelled starts under its own key.
func bringInStartKey(workOrder feature.Feature) string {
	return "bring-in:" + workOrder.ProjectID + ":" + workOrder.ID
}

// bringInWorkOrder finds the work order an earlier try created for the
// same commit, and whether it has started. A cancelled one does not count:
// the changes get a new one.
func (api *API) bringInWorkOrder(ctx context.Context, title string, listed []feature.Feature) (feature.Feature, bool) {
	for _, candidate := range listed {
		if candidate.Title != title || candidate.State == feature.StateCancelled {
			continue
		}
		// One still a draft or ready waits for its start, unless its run
		// already began; any other has started, by Mayka or the user.
		if candidate.State != feature.StateDraft && candidate.State != feature.StateReady {
			return candidate, true
		}
		if api.execution != nil {
			if _, err := api.execution.GetRun(ctx, runIDForKey(bringInStartKey(candidate))); err == nil {
				return candidate, true
			}
		}
		return candidate, false
	}
	return feature.Feature{}, false
}

var bringInDocumentPattern = regexp.MustCompile(`^local-changes-([0-9a-f]{12})\.patch$`)

// removeDoneBringIns removes the patches of earlier bring-ins whose work
// orders are all merged or cancelled, so bring-ins do not fill the
// project's documents. A patch with no work order is left alone.
func (api *API) removeDoneBringIns(ctx context.Context, projectID, keep string, listed []feature.Feature) {
	stored, err := api.documents.List(ctx, projectID)
	if err != nil {
		return
	}
	for _, document := range stored {
		match := bringInDocumentPattern.FindStringSubmatch(document.Name)
		if match == nil || document.Name == keep {
			continue
		}
		_, title := bringInNames(match[1])
		found, open := false, false
		for _, workOrder := range listed {
			if workOrder.Title == title {
				found = true
				open = open || (workOrder.State != feature.StateCompleted && workOrder.State != feature.StateCancelled)
			}
		}
		if !found || open {
			continue
		}
		if err := api.documents.Delete(ctx, projectID, document.Name); err != nil {
			log.Printf("remove the brought-in patch %q of project %q: %v", document.Name, projectID, err)
		}
	}
}

// bringInChat names the chat Mayka hears of the changes in.
func (api *API) bringInChat(ctx context.Context, projectID, chat string) string {
	chats, ok := api.conversations.(planningChats)
	if !ok {
		return ""
	}
	named, err := chats.ChatOrRecent(ctx, projectID, chat)
	if err != nil {
		return ""
	}
	return named
}

// tellOfBringIn tells Mayka of the work order that brings the user's
// changes in, which is hers to see through: a new one, or one a retry
// started. reason is why it could not start, as the start refused it.
func (api *API) tellOfBringIn(
	ctx context.Context, projectID, chat string, workOrder feature.Feature, document string, commits int,
	created bool, reason string,
) {
	plural := map[bool]string{true: "", false: "s"}[commits == 1]
	note := fmt.Sprintf("You brought in %d local commit%s: “%s”.", commits, plural, workOrder.Title)
	text := fmt.Sprintf("The user brought in %d commit%s from their computer. Commitarium stored the patch at %s/%s "+
		"and created the work order “%s” (%s), which applies it onto main.", commits, plural, documents.Dir, document,
		workOrder.Title, workOrder.ID)
	if !created {
		note = fmt.Sprintf("“%s” has started.", workOrder.Title)
		text = fmt.Sprintf("The user brought in their local changes again, and the work order “%s” (%s), which "+
			"applies the patch at %s/%s, has now started.", workOrder.Title, workOrder.ID, documents.Dir, document)
	}
	if reason == "" {
		text += " See it through to the merge. Do not create another for these changes."
	} else {
		text += " It could not start: " + reason + ". Start it when you can. Do not create another for these changes."
	}
	var err error
	if chats, ok := api.conversations.(planningChats); ok && chat != "" {
		err = chats.WakeChat(ctx, projectID, chat, note, text)
	} else if waker, ok := api.conversations.(assistantWaker); ok {
		err = waker.Wake(ctx, projectID, note, text)
	}
	if err != nil {
		log.Printf("tell the assistant of project %q about bringing changes in: %v", projectID, err)
	}
}

// refusalReason is the refusal a step wrote, as it wrote it, for Mayka.
func refusalReason(response *capturedResponse) string {
	var failure errorResponse
	if json.Unmarshal(response.body.Bytes(), &failure) == nil && failure.Error.Message != "" {
		return failure.Error.Code + ": " + strings.TrimSuffix(failure.Error.Message, ".")
	}
	return fmt.Sprintf("HTTP %d", response.status)
}
