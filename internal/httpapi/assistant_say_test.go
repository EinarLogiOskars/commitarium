package httpapi

import (
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// set_say is applied at once: her words are kept with the project, and
// nothing else about the project changes, since her say has no level
// (ADR-044).
func TestHerSayIsAppliedAtOnce(t *testing.T) {
	stub := &conversationStub{action: conversations.Action{
		ID: "act_1", Status: conversations.ActionProposed,
		AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantSetSay, Reason: "The user said so", Take: true,
			Words: "Deploy after each change.",
		},
	}}
	projects := &recordingProjectService{getByIDResult: project.Project{ID: "prj_test", Name: "Sleep Log"}}
	handler := NewWithWorkspaceRealWorkflowDeletionAndModels(projects, &recordingFeatureService{}, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, stub, testAgents())
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if stub.say != "Deploy after each change." || stub.sayScope != "prj_test" ||
		stub.resolvedStatus != conversations.ActionApplied || stub.resolvedResult != "Noted: Deploy after each change." {
		t.Fatalf("say %q in %q, resolved %s %q", stub.say, stub.sayScope, stub.resolvedStatus, stub.resolvedResult)
	}
	if projects.receivedMergePolicy != "" || projects.receivedAutonomyPolicy != "" {
		t.Fatalf("her say changed the project's policies: merge %q, autonomy %q", projects.receivedMergePolicy,
			projects.receivedAutonomyPolicy)
	}

	// A card kept from when the say had a level sets none: it settles, and
	// her words stay as they were.
	stub.resolvedStatus, stub.resolvedResult = "", ""
	stub.action.Status, stub.action.Level, stub.action.Words = conversations.ActionProposed, featureartifact.SayBuildEverything, ""
	if err := AssistantActionApplier(handler)(t.Context(), "prj_test", "act_1"); err != nil {
		t.Fatal(err)
	}
	if stub.say != "Deploy after each change." || stub.resolvedStatus != conversations.ActionApplied ||
		!strings.HasPrefix(stub.resolvedResult, "Noted.") || strings.Contains(stub.resolvedResult, "builds everything") ||
		projects.receivedMergePolicy != "" || projects.receivedAutonomyPolicy != "" {
		t.Fatalf("a level-only card: say %q, resolved %s %q, merge %q", stub.say, stub.resolvedStatus, stub.resolvedResult,
			projects.receivedMergePolicy)
	}
}
