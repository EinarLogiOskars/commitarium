package httpapi

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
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

type listedFeatures struct {
	FeatureService
	features []feature.Feature
}

func (stub listedFeatures) List(context.Context, string) ([]feature.Feature, error) {
	return stub.features, nil
}

// link_work_orders records what existing work orders build on, as IDs of the
// project's work, by ID or title, and leaves out what names nothing here.
func TestLinkingWorkOrdersRecordsWhatTheyBuildOn(t *testing.T) {
	store := buildsOnStub{"fea_search": {"fea_editor"}}
	api := &API{buildsOn: store, features: listedFeatures{features: []feature.Feature{
		{ID: "fea_editor", Title: "Editor"}, {ID: "fea_storage", Title: "Storage"},
		{ID: "fea_markdown", Title: "Markdown"}, {ID: "fea_search", Title: "Search"},
	}}}
	recorder := httptest.NewRecorder()
	result, ok := api.applyLinkWorkOrders(recorder, httptest.NewRequest("POST", "/", nil), "prj_notes",
		conversations.Action{AssistantAction: featureartifact.AssistantAction{
			Type: featureartifact.AssistantLinkWorkOrders,
			Links: []featureartifact.WorkOrderLinks{
				{WorkOrderID: "fea_markdown", BuildsOn: []string{"editor", "fea_storage", "fea_markdown", "Gone"}},
				{WorkOrderID: "Search", BuildsOn: nil},
				{WorkOrderID: "fea_elsewhere", BuildsOn: []string{"fea_editor"}},
			},
		}})
	if !ok {
		t.Fatalf("not applied: %s", recorder.Body)
	}
	if !slices.Equal(store["fea_markdown"], []string{"fea_editor", "fea_storage"}) || len(store["fea_search"]) != 0 {
		t.Fatalf("stored = %v", store)
	}
	if !strings.Contains(result, "2 work orders") || !strings.Contains(result, "Left out 1") {
		t.Fatalf("result = %q", result)
	}
}
