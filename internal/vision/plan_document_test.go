package vision

import (
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Once a plan is built, a large change's slices are items and a smaller
// one's are sub-items of one item. The first slice's work order commits the
// plan, and the others read it at its path; each ticks its own line.
func TestSlicesBecomeItemsAndBriefs(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	plan, err := service.WritePlan(ctx, "prj_shop", PlanDraft{
		Goal:     "A weekly digest.",
		Document: "# Stock\n\n- [ ] 1. Digest model\n- [ ] 2. Digest page\n- [ ] 3. Export a CSV",
		Items: []featureartifact.PlanItem{
			{Title: "Digest model"},
			{Title: "Digest page"},
			{Priority: 1, Title: "Export", Items: []featureartifact.PlanSubItem{
				{Title: "Export a CSV", Description: "One file per shop."},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const path = "docs/plans/stock.md"
	if plan.DocumentPath != path {
		t.Fatalf("the plan's path = %q", plan.DocumentPath)
	}
	built, err := service.BuildPlan(ctx, "prj_shop", plan.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]featureartifact.VisionItem{}
	walkItems(built.Plan.Priorities, func(item featureartifact.VisionItem) { byTitle[item.Title] = item })
	model, page, export := byTitle["Digest model"], byTitle["Digest page"], byTitle["Export"]
	if model.Document != path || len(export.Items) != 1 || export.Items[0].Document != path {
		t.Fatalf("the built plan = %+v", built.Plan.Priorities)
	}
	firstBrief := SliceBrief(built, model)
	if !strings.Contains(firstBrief, "The written plan is at "+path+" in your checkout") ||
		!strings.Contains(firstBrief, "This is the first slice: commit the plan with it.") ||
		!strings.Contains(firstBrief, "Digest model") || strings.Contains(firstBrief, "<plan") ||
		strings.Contains(firstBrief, "- [ ] 3. Export a CSV") {
		t.Fatalf("the first slice's brief = %q", firstBrief)
	}
	for _, later := range []featureartifact.VisionItem{page, export.Items[0]} {
		brief := SliceBrief(built, later)
		if !strings.Contains(brief, "This is a later slice") || !strings.Contains(brief, path) ||
			!strings.Contains(brief, later.Title) || strings.Contains(brief, "<plan") {
			t.Fatalf("a later slice's brief = %q", brief)
		}
	}
	if SliceBrief(built, export) != "" {
		t.Fatal("an item that groups slices has no brief of its own")
	}
}
