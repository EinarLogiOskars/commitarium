package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
)

// A card in Mayka's own chat is applied on the project it names, in a
// workspace or not, as that project's own chat's card would be, under that
// project's hard limits; one naming no project, or a goal, is refused. A
// loose chat's card still acts on no project (MAYKA_EVERYWHERE_PLAN.md, E1).
func TestACardInHerOwnChatActsOnTheProjectItNames(t *testing.T) {
	store := shopStore()
	stub := &conversationStub{}
	features := &recordingFeatureService{createResult: feature.Feature{ID: "fea_orders", ProjectID: "prj_out", Title: "Orders page", State: feature.StateDraft}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, features,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub, testAgents(), group.NewService(store))
	card := func(chat string, action featureartifact.AssistantAction) {
		stub.action = conversations.Action{ID: "act_1", Chat: chat, Status: conversations.ActionProposed, AssistantAction: action}
	}
	approve := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost,
			"/api/v1/assistant/conversations/"+conversations.TopLevel+"/actions/act_1/approve", strings.NewReader(`{}`)))
		return recorder
	}
	create := featureartifact.AssistantAction{Type: featureartifact.AssistantCreateWorkOrder, Reason: "Asked",
		Title: "Orders page", Steps: "quick", LeadAgent: "codex", LeadModel: "gpt-5.5"}

	for name, projectID := range map[string]string{"no project": "", "missing": "prj_gone"} {
		create.ProjectID = projectID
		card(conversations.OwnChat, create)
		if recorder := approve(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "action_needs_project") {
			t.Errorf("%s: %d %s", name, recorder.Code, recorder.Body.String())
		}
	}
	card(conversations.OwnChat, featureartifact.AssistantAction{Type: featureartifact.AssistantStartAutopilot, Reason: "Goal", ProjectID: "prj_ui"})
	if recorder := approve(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "action_needs_project") {
		t.Fatalf("a goal from her own chat: %d %s", recorder.Code, recorder.Body.String())
	}
	// A loose chat's card naming a project is no more than it was.
	create.ProjectID = "prj_out"
	card(conversations.MainChat, create)
	if recorder := approve(); recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "action_needs_project") {
		t.Fatalf("a loose chat's card on a project: %d %s", recorder.Code, recorder.Body.String())
	}
	if features.createCalls != 0 {
		t.Fatalf("a refused card created %d work orders", features.createCalls)
	}

	card(conversations.OwnChat, create)
	if recorder := approve(); recorder.Code != http.StatusOK || features.receivedProjectID != "prj_out" ||
		stub.resolvedStatus != conversations.ActionApplied {
		t.Fatalf("approve on the project: %d %s (created in %q)", recorder.Code, recorder.Body.String(), features.receivedProjectID)
	}

	// The watcher's approval stops at the named project's hard limits:
	// merging the UI's work is the user's word while it is not hers to
	// finish.
	apply := AssistantActionApplier(handler)
	features.getResult = feature.Feature{ID: "fea_orders", ProjectID: "prj_ui", Title: "Orders page",
		State: feature.StateReadyToMerge, CreatedBy: feature.CreatedByAssistant}
	card(conversations.OwnChat, featureartifact.AssistantAction{Type: featureartifact.AssistantMergeWorkOrder, Reason: "Ready",
		WorkOrderID: "fea_orders", Take: true, ProjectID: "prj_ui"})
	stub.resolvedStatus = ""
	if err := apply(t.Context(), conversations.TopLevel, "act_1"); err == nil ||
		!strings.Contains(err.Error(), "merging it waits for your word") ||
		features.receivedGetProjectID != "prj_ui" || stub.resolvedStatus != "" {
		t.Fatalf("a merge in the UI: %v (read in %q)", err, features.receivedGetProjectID)
	}
	// Her say, naming a project, is that project's.
	card(conversations.OwnChat, featureartifact.AssistantAction{Type: featureartifact.AssistantSetSay, Reason: "Told so",
		Words: "Ask before deploys.", Take: true, ProjectID: "prj_api"})
	if err := apply(t.Context(), conversations.TopLevel, "act_1"); err != nil || stub.say != "Ask before deploys." ||
		stub.sayScope != "prj_api" {
		t.Fatalf("the API's say: %v (%q in %q)", err, stub.say, stub.sayScope)
	}
}

// A message may say which project the user is looking at; one deleted while
// on screen does not cost them the message.
func TestAMessagesViewingNeverRefusesIt(t *testing.T) {
	store := shopStore()
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(&groupProjects{store: store}, &recordingFeatureService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, &conversationStub{}, testAgents(), group.NewService(store))
	for _, viewing := range []string{"prj_ui", "prj_gone"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+conversations.TopLevel+
			"/chats/"+conversations.OwnChat+"/messages", strings.NewReader(`{"message":"Deploy this.","viewing":"`+viewing+`"}`))
		request.Header.Set("Idempotency-Key", "msg-"+viewing)
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("viewing %s: %d %s", viewing, recorder.Code, recorder.Body.String())
		}
	}
}
