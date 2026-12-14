package httpapi

import (
	"context"
	"slices"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

type buildsOnStub map[string][]string

func (stub buildsOnStub) SetBuildsOn(_ context.Context, id string, entries []string) error {
	stub[id] = entries
	return nil
}

func (stub buildsOnStub) BuildsOnByProject(context.Context, string) (map[string][]string, error) {
	return stub, nil
}

// An approved work order keeps what it builds on, with an After in its own
// project; the list answers it as work order IDs, by ID or title, leaving
// out what names nothing or itself (TECH_TREE_PLAN.md, T1).
func TestWorkOrdersKeepWhatTheyBuildOn(t *testing.T) {
	store := buildsOnStub{}
	api := &API{buildsOn: store}
	api.keepBuildsOn(t.Context(), conversations.Action{AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantCreateWorkOrder, BuildsOn: []string{"editor", "Gone"}, After: "fea_storage",
	}}, "fea_markdown")
	api.keepBuildsOn(t.Context(), conversations.Action{AssistantAction: featureartifact.AssistantAction{
		Type: featureartifact.AssistantStartWorkOrder, WorkOrderID: "fea_search", After: "fea_api", AfterProject: "prj_api",
	}}, "")
	if !slices.Equal(store["fea_markdown"], []string{"editor", "Gone", "fea_storage"}) {
		t.Fatalf("kept = %v", store)
	}
	if _, kept := store["fea_search"]; kept {
		t.Fatal("work in another project was kept as builds_on")
	}
	store["fea_editor"] = []string{"fea_editor"}

	resolved := api.resolvedBuildsOn(t.Context(), "prj_notes", []feature.Feature{
		{ID: "fea_editor", Title: "Editor"}, {ID: "fea_storage", Title: "Storage"}, {ID: "fea_markdown", Title: "Markdown"},
	})
	if !slices.Equal(resolved["fea_markdown"], []string{"fea_editor", "fea_storage"}) || len(resolved["fea_editor"]) != 0 {
		t.Fatalf("resolved = %v", resolved)
	}
}
