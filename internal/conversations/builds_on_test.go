package conversations

import (
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// A work order that builds on several waits until every one has merged or
// closed: one still proposed or running holds it; one it cannot find does
// not (TECH_TREE_PLAN.md, T1).
func TestWorkWaitsForAllItBuildsOn(t *testing.T) {
	markdown := Action{ID: "act_3", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Markdown",
		BuildsOn: []string{"Editor", "fea_storage", "Nothing like it"},
	}}
	editor := Action{ID: "act_1", Status: ActionProposed, AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, Title: "Editor",
	}}
	titles := map[string]string{"fea_storage": "Storage", "fea_editor": "Editor"}
	states := map[string]feature.State{"fea_storage": feature.StateImplementing}

	found, waits := waitsForBuildsOn(markdown, []Action{editor, markdown}, titles, states)
	if !waits || found.Title != "Editor" {
		t.Fatalf("with Editor proposed: %+v waits=%v", found, waits)
	}
	editor.Status, editor.WorkOrderID = ActionApplied, "fea_editor"
	states["fea_editor"] = feature.StateCompleted
	found, waits = waitsForBuildsOn(markdown, []Action{editor, markdown}, titles, states)
	if !waits || found.Title != "Storage" || found.workOrderID != "fea_storage" {
		t.Fatalf("with Storage running: %+v waits=%v", found, waits)
	}
	states["fea_storage"] = feature.StateCompleted
	if found, waits = waitsForBuildsOn(markdown, []Action{editor, markdown}, titles, states); waits {
		t.Fatalf("with all merged it still waits: %+v", found)
	}

	// One being built and one not started: it waits on the one not started,
	// so it does not plan early.
	states["fea_storage"], states["fea_editor"] = feature.StateImplementing, feature.StateReady
	editor.Status = ActionApplied
	found, waits = waitsForBuildsOn(markdown, []Action{editor, markdown}, titles, states)
	if !waits || found.Title != "Editor" || found.workOrderID != "" {
		t.Fatalf("with Editor not started: %+v waits=%v", found, waits)
	}
	states["fea_editor"] = feature.StateCompleted

	// Its own work order never holds it.
	start := Action{ID: "act_4", AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartWorkOrder, WorkOrderID: "fea_storage", BuildsOn: []string{"fea_storage", "Storage"},
	}}
	if found, waits = waitsForBuildsOn(start, nil, titles, states); waits {
		t.Fatalf("it waited for itself: %+v", found)
	}

	markdown.Type = featureartifact.AssistantResearch
	states["fea_storage"] = feature.StateImplementing
	if _, waits = waitsForBuildsOn(markdown, nil, titles, states); waits {
		t.Fatal("an action that is not a work order waited")
	}
}
