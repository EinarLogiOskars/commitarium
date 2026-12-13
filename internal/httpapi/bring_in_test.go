package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// bringInWorld keeps the work orders bring-in creates, as the feature
// service does, on top of the fix-session world's runs.
type bringInWorld struct {
	*fixSessionWorld
	workOrders []feature.Feature
}

func (world *bringInWorld) Create(_ context.Context, projectID, title, description string, overrides feature.SettingsOverrides) (feature.Feature, error) {
	world.created++
	created := feature.Feature{
		ID: "fea_bring_" + string(rune('0'+world.created)), ProjectID: projectID, Title: title, Description: description,
		State: feature.StateReady, CreatedBy: overrides.CreatedBy,
		AgentProviders: *overrides.AgentProviders, AgentModels: *overrides.AgentModels,
	}
	world.sessions[created.ID] = created
	world.workOrders = append(world.workOrders, created)
	return created, nil
}

func (world *bringInWorld) List(context.Context, string) ([]feature.Feature, error) {
	return world.workOrders, nil
}

func (world *bringInWorld) ChooseStartSettings(_ context.Context, _, id string, _ feature.SettingsOverrides) (feature.Feature, error) {
	return world.sessions[id], nil
}

// toldStub hears what Mayka is told.
type toldStub struct {
	ConversationService
	told []string
}

func (stub *toldStub) Wake(_ context.Context, _, note, text string) error {
	stub.told = append(stub.told, note+"|"+text)
	return nil
}

func (stub *toldStub) HandOver(context.Context, string) error { return nil }

func (stub *toldStub) Settings(context.Context) (conversations.Settings, error) {
	return conversations.Settings{}, errors.New("no settings here")
}

func (stub *toldStub) ChatOrRecent(_ context.Context, _, chat string) (string, error) {
	if chat == "" {
		return "main", nil
	}
	return chat, nil
}

func (stub *toldStub) WakeChat(_ context.Context, _, chat, note, text string) error {
	stub.told = append(stub.told, chat+":"+note+"|"+text)
	return nil
}

func bringInAPI(t *testing.T) (*API, *bringInWorld, *toldStub) {
	t.Helper()
	store, err := documents.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	world := &bringInWorld{fixSessionWorld: &fixSessionWorld{
		recordingExecutionService: &recordingExecutionService{},
		sessions:                  map[string]feature.Feature{}, runs: map[string]execution.Run{},
	}}
	told := &toldStub{}
	api := &API{
		projects: &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}},
		agents:   orderedAgents{{ID: "claude", Name: "Claude", Provider: project.AgentProviderClaude}}, modelCatalog: suggestionModels,
		features: world, execution: world, starter: world, documents: store, conversations: told,
	}
	return api, world, told
}

func bringIn(api *API, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_test/bring-in", strings.NewReader(body))
	request.SetPathValue("id", "prj_test")
	recorder := httptest.NewRecorder()
	api.bringInHandler(recorder, request)
	return recorder
}

func bringInBody(head, patch, chat string) string {
	encoded, _ := json.Marshal(map[string]any{
		"head_commit_id": head, "commits": 2, "files": []string{"src/app.ts", "README.md"},
		"patch_base64": base64.StdEncoding.EncodeToString([]byte(patch)), "chat": chat,
	})
	return string(encoded)
}

const bringInHead = "0123456789abcdef0123456789abcdef01234567"

func TestBringInStoresThePatchAndAsksMaykaForTheWorkOrder(t *testing.T) {
	api, world, told := bringInAPI(t)
	first := bringIn(api, bringInBody(bringInHead, "diff --git a/x b/x\n", "chat_1"))
	var answered bringInResponse
	if first.Code != http.StatusAccepted || json.Unmarshal(first.Body.Bytes(), &answered) != nil {
		t.Fatalf("bring in = %d %s", first.Code, first.Body)
	}
	if answered.Document.Name != "local-changes-0123456789ab.patch" || answered.Started ||
		answered.WorkOrderID != "" || answered.Chat != "chat_1" || answered.Message == "" {
		t.Fatalf("answer %+v", answered)
	}
	// Mayka creates it, on the agents she chooses: the coordinator makes
	// and starts nothing itself.
	if world.created != 0 || len(world.runs) != 0 {
		t.Fatalf("created %d, runs %d", world.created, len(world.runs))
	}
	// The app's Pull finds the merge by this exact title (handoff/project.rs).
	if len(told.told) != 1 || !strings.HasPrefix(told.told[0], "chat_1:") ||
		!strings.Contains(told.told[0], "titled exactly “Bring in local changes 0123456789ab”") ||
		!strings.Contains(told.told[0], "attaching local-changes-0123456789ab.patch") ||
		!strings.Contains(told.told[0], "Choose its agents, models and efforts") ||
		!strings.Contains(told.told[0], "src/app.ts") {
		t.Fatalf("told %q", told.told)
	}
	stored, err := api.documents.Read(t.Context(), "prj_test", answered.Document.Name)
	if err != nil || string(stored) != "diff --git a/x b/x\n" {
		t.Fatalf("document %q %v", stored, err)
	}

	// A retry or a second click soon after: the same document, and Mayka is
	// not asked twice.
	again := bringIn(api, bringInBody(strings.ToUpper(bringInHead), "diff --git a/x b/x\n", "chat_1"))
	if again.Code != http.StatusAccepted || len(told.told) != 1 {
		t.Fatalf("retry = %d %s, told %d", again.Code, again.Body, len(told.told))
	}
	if listed, _ := api.documents.List(t.Context(), "prj_test"); len(listed) != 1 {
		t.Fatalf("documents %+v", listed)
	}

	// Once she has made and started it, a click answers it.
	_, title := bringInNames(bringInHead)
	world.workOrders = []feature.Feature{{ID: "fea_hers", ProjectID: "prj_test", Title: title, State: feature.StateImplementing}}
	var made bringInResponse
	if late := bringIn(api, bringInBody(bringInHead, "patch", "")); late.Code != http.StatusOK ||
		json.Unmarshal(late.Body.Bytes(), &made) != nil || made.WorkOrderID != "fea_hers" || !made.Started {
		t.Fatalf("late = %d %s", late.Code, late.Body)
	}
}

func TestBringInStartsTheWorkOrderAnEarlierTryLeftWaiting(t *testing.T) {
	api, world, told := bringInAPI(t)
	_, title := bringInNames(bringInHead)
	world.sessions["fea_waiting"] = feature.Feature{
		ID: "fea_waiting", ProjectID: "prj_test", Title: title, State: feature.StateReady,
		AgentProviders: project.AgentProviders{Lead: project.AgentProviderClaude, LeadAgent: "claude",
			Reviewer: project.AgentProviderClaude, ReviewerAgent: "claude"},
		AgentModels: project.AgentModels{Lead: "claude-sonnet-5-5", Reviewer: "claude-sonnet-5-5"},
	}
	world.workOrders = []feature.Feature{world.sessions["fea_waiting"]}
	recorder := bringIn(api, bringInBody(bringInHead, "patch", ""))
	var answered bringInResponse
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &answered) != nil ||
		answered.WorkOrderID != "fea_waiting" || !answered.Started || answered.Chat != "main" {
		t.Fatalf("bring in = %d %s", recorder.Code, recorder.Body)
	}
	if world.created != 0 || len(world.runs) != 1 || len(told.told) != 1 || !strings.Contains(told.told[0], "has now started") {
		t.Fatalf("created %d, runs %d, told %q", world.created, len(world.runs), told.told)
	}
}

func TestBringInRefusesInPlainWords(t *testing.T) {
	api, world, _ := bringInAPI(t)
	tooLarge := strings.Repeat("a", documents.MaxBytes+1)
	if recorder := bringIn(api, bringInBody(bringInHead, tooLarge, "")); recorder.Code != http.StatusRequestEntityTooLarge ||
		!strings.Contains(recorder.Body.String(), "bring_in_too_large") || !strings.Contains(recorder.Body.String(), "5 MB") {
		t.Fatalf("too large = %d %s", recorder.Code, recorder.Body)
	}
	huge := `{"head_commit_id":"` + bringInHead + `","commits":1,"patch_base64":"` + strings.Repeat("A", maxBringInBody) + `"}`
	if recorder := bringIn(api, huge); recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body = %d %s", recorder.Code, recorder.Body)
	}
	for name, body := range map[string]string{
		"short commit": bringInBody("0123456", "patch", ""),
		"empty patch":  bringInBody(bringInHead, "", ""),
		"not base64":   `{"head_commit_id":"` + bringInHead + `","commits":1,"patch_base64":"!!"}`,
		"no commits":   `{"head_commit_id":"` + bringInHead + `","commits":0,"patch_base64":"cGF0Y2g="}`,
	} {
		if recorder := bringIn(api, body); recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", name, recorder.Code, recorder.Body)
		}
	}
	if world.created != 0 {
		t.Fatalf("created %d", world.created)
	}

}

func TestBringInLeavesAWorkOrderThatCouldNotStartToMayka(t *testing.T) {
	api, world, told := bringInAPI(t)
	api.starter = refusingStarter{world.fixSessionWorld}
	_, title := bringInNames(bringInHead)
	world.sessions["fea_waiting"] = feature.Feature{ID: "fea_waiting", ProjectID: "prj_test", Title: title, State: feature.StateReady}
	world.workOrders = []feature.Feature{world.sessions["fea_waiting"]}
	recorder := bringIn(api, bringInBody(bringInHead, "patch", ""))
	var answered bringInResponse
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &answered) != nil ||
		answered.Started || answered.WorkOrderID != "fea_waiting" || !strings.Contains(answered.Message, "could not start yet") ||
		strings.Contains(answered.Message, "worker") {
		t.Fatalf("bring in = %d %s", recorder.Code, recorder.Body)
	}
	if len(told.told) != 0 || world.created != 0 {
		t.Fatalf("told %q, created %d", told.told, world.created)
	}
}

type refusingStarter struct{ *fixSessionWorld }

func (refusingStarter) StartWithModels(context.Context, string, string, string, string, project.DialogueLimits,
	project.AgentProviders, project.AgentModels, project.MergePolicy, ...project.AutonomyPolicy,
) (execution.Run, bool, error) {
	return execution.Run{}, false, errors.New("the worker is away")
}

func TestACancelledBringInAsksMaykaAgain(t *testing.T) {
	api, world, told := bringInAPI(t)
	_, title := bringInNames(bringInHead)
	world.workOrders = []feature.Feature{{ID: "fea_old", ProjectID: "prj_test", Title: title, State: feature.StateCancelled}}
	if again := bringIn(api, bringInBody(bringInHead, "patch", "")); again.Code != http.StatusAccepted || len(told.told) != 1 {
		t.Fatalf("again = %d %s, told %d", again.Code, again.Body, len(told.told))
	}
}

func TestBringInSaysWhenMaykaCannotBeReached(t *testing.T) {
	api, _, _ := bringInAPI(t)
	api.conversations = nil
	recorder := bringIn(api, bringInBody(bringInHead, "patch", ""))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "stored") {
		t.Fatalf("bring in = %d %s", recorder.Code, recorder.Body)
	}
	// The next click asks her, as she was not told.
	api.conversations = &toldStub{}
	if recorder := bringIn(api, bringInBody(bringInHead, "patch", "")); recorder.Code != http.StatusAccepted {
		t.Fatalf("retry = %d %s", recorder.Code, recorder.Body)
	}
}

func TestBringInRemovesThePatchesOfDoneBringIns(t *testing.T) {
	api, world, _ := bringInAPI(t)
	ctx := t.Context()
	for _, done := range []struct {
		short string
		state feature.State
	}{{"aaaaaaaaaaaa", feature.StateCompleted}, {"bbbbbbbbbbbb", feature.StateCancelled}, {"cccccccccccc", feature.StateImplementing}} {
		name, title := bringInNames(done.short)
		if _, err := api.documents.Add(ctx, "prj_test", name, []byte("old")); err != nil {
			t.Fatal(err)
		}
		world.workOrders = append(world.workOrders, feature.Feature{ID: "fea_" + done.short, Title: title, State: done.state})
	}
	if _, err := api.documents.Add(ctx, "prj_test", "local-changes-dddddddddddd.patch", []byte("no work order")); err != nil {
		t.Fatal(err)
	}
	if recorder := bringIn(api, bringInBody(bringInHead, "patch", "")); recorder.Code != http.StatusAccepted {
		t.Fatalf("bring in = %d %s", recorder.Code, recorder.Body)
	}
	listed, _ := api.documents.List(ctx, "prj_test")
	names := make([]string, 0, len(listed))
	for _, document := range listed {
		names = append(names, document.Name)
	}
	want := "local-changes-0123456789ab.patch,local-changes-cccccccccccc.patch,local-changes-dddddddddddd.patch"
	if strings.Join(names, ",") != want {
		t.Fatalf("documents %v", names)
	}

	// A project full of other documents is refused in plain words.
	for i := range documents.MaxDocuments {
		_, _ = api.documents.Add(ctx, "prj_test", "spec-"+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt", []byte("x"))
	}
	full := bringIn(api, bringInBody("ffffffffffff0000", "patch", ""))
	if full.Code != http.StatusConflict || !strings.Contains(full.Body.String(), "Documents page") {
		t.Fatalf("full = %d %s", full.Code, full.Body)
	}
}
