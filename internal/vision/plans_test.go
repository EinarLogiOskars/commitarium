package vision

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// stockPlan is a plan as Mayka writes it in one step.
func stockPlan() PlanDraft {
	return PlanDraft{
		Title: "Stock sync", Goal: "Keep two shops' stock in step.",
		Document:  "# Stock sync\n\n- [ ] 1. Read stock\n- [ ] 2. Report differences",
		Decisions: []string{" Sync nightly ", ""}, Questions: []string{"Which shop is the source of truth?"},
		Stack: &featureartifact.VisionStack{Presets: []string{"go"}, Frameworks: "Go with SQLite"},
		Items: []featureartifact.PlanItem{{Title: "Read stock"}, {Priority: 1, Title: "Report differences"}},
		Uses:  []string{"Shopify's stock API", "stock-page.png"},
	}
}

// A plan is written whole, kept with the project, and revised by its ID. A
// project keeps any number that are not built, and none of them touches the
// vision.
func TestAPlanIsWrittenInOneStepAndRevisedByItsID(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	began, fresh, err := service.Begin(ctx, "prj_shop", "Keep stock in step.")
	if err != nil || !fresh || len(began.Plan.Priorities) != 0 || began.Plan.Statement != "Keep stock in step." {
		t.Fatalf("began = %+v, %t, %v", began, fresh, err)
	}
	if again, fresh, err := service.Begin(ctx, "prj_shop", "Something else"); err != nil || fresh ||
		again.Plan.Statement != began.Plan.Statement {
		t.Fatalf("began again = %+v, %t, %v", again, fresh, err)
	}

	for name, draft := range map[string]PlanDraft{
		"no document":      {Title: "Thin", Items: []featureartifact.PlanItem{{Title: "One"}}},
		"no slices":        {Title: "Thin", Document: "# Thin"},
		"too long":         {Document: strings.Repeat("x", featureartifact.MaxPlanDocumentBytes+1), Items: []featureartifact.PlanItem{{Title: "One"}}},
		"an unknown stack": {Document: "# Thin", Items: []featureartifact.PlanItem{{Title: "One"}}, Stack: &featureartifact.VisionStack{Presets: []string{"cobol"}}},
		"an untitled item": {Document: "# Thin", Items: []featureartifact.PlanItem{{Title: " "}}},
	} {
		if _, err := service.WritePlan(ctx, "prj_shop", draft); !errors.Is(err, ErrInvalid) {
			t.Fatalf("a plan with %s = %v", name, err)
		}
	}

	written, err := service.WritePlan(ctx, "prj_shop", stockPlan())
	if err != nil {
		t.Fatal(err)
	}
	if written.ID == "" || written.Status != PlanNotStarted || written.Title != "Stock sync" ||
		written.DocumentPath != "docs/plans/stock-sync.md" || strings.Join(written.Decisions, "|") != "Sync nightly" ||
		len(written.Items) != 2 || len(written.Uses) != 2 || len(written.Slices) != 0 || written.Stack == nil {
		t.Fatalf("written = %+v", written)
	}
	// A second plan with the same name gets a path and an ID of its own.
	second := stockPlan()
	second.Title = ""
	other, err := service.WritePlan(ctx, "prj_shop", second)
	if err != nil || other.ID == written.ID || other.Title != "Stock sync" || other.DocumentPath != "docs/plans/stock-sync-2.md" {
		t.Fatalf("a second plan = %+v, %v", other, err)
	}

	// A revision replaces what it sends and keeps the rest; the path stays.
	revised, err := service.WritePlan(ctx, "prj_shop", PlanDraft{
		ID: written.ID, Title: "Stock sync, nightly", Document: "# Renamed\n\n- [ ] 1. Read and report",
		Decisions: []string{"Sync nightly", "Shop A leads"},
	})
	if err != nil || revised.Title != "Stock sync, nightly" || revised.DocumentPath != written.DocumentPath ||
		!strings.Contains(revised.Document, "Read and report") || len(revised.Items) != 2 || revised.Goal != written.Goal ||
		len(revised.Decisions) != 2 || len(revised.Questions) != 0 || revised.WrittenAt != written.WrittenAt {
		t.Fatalf("revised = %+v, %v", revised, err)
	}
	if _, err := service.WritePlan(ctx, "prj_shop", PlanDraft{ID: "plan-nope", Document: "# x"}); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("revising a plan that is not there = %v", err)
	}

	// Two plans are kept, and the vision is as it began.
	stored, err := service.Get(ctx, "prj_shop")
	if err != nil || len(stored.Plans) != 2 || len(stored.Plan.Priorities) != 0 || stored.Plan.Stack != nil ||
		stored.Revision != began.Revision || stored.Plan.Statement != began.Plan.Statement {
		t.Fatalf("the vision with two plans = %+v, %v", stored, err)
	}
}

// Build it is where a plan's slices become vision items: after what the
// vision has, naming the written plan, with the plan built and its slices
// recorded. A first plan also sets the vision's statement and guesses.
func TestBuildingAPlanAddsItsSlicesAfterWhatTheVisionHas(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	if _, _, err := service.Begin(ctx, "prj_shop", "A shop."); err != nil {
		t.Fatal(err)
	}
	first, err := service.WritePlan(ctx, "prj_shop", stockPlan())
	if err != nil {
		t.Fatal(err)
	}
	round := PlanDraft{
		Title: "Digest", Goal: "A weekly digest.", Document: "# Digest\n\n- [ ] 1. Digest model\n- [ ] 2. Export a CSV",
		Items: []featureartifact.PlanItem{
			{Title: "Digest model"},
			{Priority: 1, Title: "Export", Items: []featureartifact.PlanSubItem{{Title: "Export a CSV", Description: "One file per shop."}}},
		},
	}
	second, err := service.WritePlan(ctx, "prj_shop", round)
	if err != nil {
		t.Fatal(err)
	}

	built, err := service.BuildPlan(ctx, "prj_shop", first.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	record := built.Plans[0]
	if built.Plan.Statement != "Keep two shops' stock in step." || built.Plan.Confidence != "medium" ||
		strings.Join(built.Plan.Guesses, "|") != "Which shop is the source of truth?" || built.Plan.Stack == nil ||
		len(built.Plan.Priorities) != 2 || built.Plan.Priorities[1].Level != 1 ||
		!record.Built() || record.BuiltAt == nil || len(record.Slices) != 2 || built.Plans[1].Built() {
		t.Fatalf("built = %+v", built)
	}
	for _, id := range record.Slices {
		if item, _, found := Find(built.Plan, id); !found || item.Document != first.DocumentPath {
			t.Fatalf("slice %q = %+v, %t", id, item, found)
		}
	}
	for name, err := range map[string]error{
		"building it again": func() error { _, err := service.BuildPlan(ctx, "prj_shop", first.ID, nil); return err }(),
		"revising it":       func() error { _, err := service.WritePlan(ctx, "prj_shop", PlanDraft{ID: first.ID}); return err }(),
		"deleting it":       service.DeletePlan(ctx, "prj_shop", first.ID),
	} {
		if !errors.Is(err, ErrPlanBuilt) {
			t.Fatalf("%s = %v", name, err)
		}
	}

	// The next plan lands after what is there: P2 and P3, the statement and
	// the guesses of the whole project left alone.
	if _, err := service.LinkWorkOrder(ctx, "prj_shop", record.Slices[0], "ftr_read"); err != nil {
		t.Fatal(err)
	}
	next, err := service.BuildPlan(ctx, "prj_shop", second.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	levels := map[string]int{}
	for _, priority := range next.Plan.Priorities {
		for _, item := range priority.Items {
			levels[item.Title] = priority.Level
		}
	}
	read, _, _ := Find(next.Plan, record.Slices[0])
	if levels["Read stock"] != 0 || levels["Report differences"] != 1 || levels["Digest model"] != 2 || levels["Export"] != 3 ||
		read.FeatureID != "ftr_read" || next.Plan.Statement != built.Plan.Statement || len(next.Plan.Guesses) != 1 ||
		len(next.Plans[1].Slices) != 3 {
		t.Fatalf("the next plan built = %+v", next)
	}
	if _, err := service.BuildPlan(ctx, "prj_shop", "plan-nope", nil); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("building a plan that is not there = %v", err)
	}
}

// Research is the project's: it is kept whether or not anything is planned,
// also before the project has a vision, and deleting a plan that used it
// deletes only the plan.
func TestResearchIsKeptWithTheProjectWhateverBecomesOfAPlan(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	if err := service.AddResearch(ctx, "prj_shop", "Shopify's stock API",
		"Stock is read per location (https://example.com/not-a-source).\n\nSources:\n- https://shopify.dev/docs/api/admin-rest.\n- https://shopify.dev/docs/api/admin-rest."); err != nil {
		t.Fatal(err)
	}
	// A project that only keeps research and plans has no vision yet.
	if _, err := service.Get(ctx, "prj_shop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the vision of a project with only research = %v", err)
	}
	plan, err := service.WritePlan(ctx, "prj_shop", stockPlan())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(ctx, "prj_shop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the vision of a project with only a plan = %v", err)
	}
	kept, err := service.Kept(ctx, "prj_shop")
	if err != nil || len(kept.Plans) != 1 || len(kept.Research) != 1 ||
		strings.Join(kept.Research[0].Sources, "|") != "https://shopify.dev/docs/api/admin-rest" {
		t.Fatalf("kept = %+v, %v", kept, err)
	}

	if err := service.DeletePlan(ctx, "prj_shop", plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.DeletePlan(ctx, "prj_shop", plan.ID); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("deleting it twice = %v", err)
	}
	if kept, err = service.Kept(ctx, "prj_shop"); err != nil || len(kept.Plans) != 0 || len(kept.Research) != 1 {
		t.Fatalf("after the plan is deleted, kept = %+v, %v", kept, err)
	}

	// The vision the user then writes keeps the research, and so does one
	// the first built plan makes.
	saved, err := service.Save(ctx, "prj_shop", *samplePlan(), 0)
	if err != nil || len(saved.Research) != 1 {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	if err := service.AddResearch(ctx, "prj_other", "Rules", "None apply."); err != nil {
		t.Fatal(err)
	}
	other, err := service.WritePlan(ctx, "prj_other", stockPlan())
	if err != nil {
		t.Fatal(err)
	}
	built, err := service.BuildPlan(ctx, "prj_other", other.ID, nil)
	if err != nil || built.Plan.Statement != "Keep two shops' stock in step." || len(built.Research) != 1 || !built.Plans[0].Built() {
		t.Fatalf("a first plan built without a vision = %+v, %v", built, err)
	}
	if stored, err := service.Get(ctx, "prj_other"); err != nil || len(stored.Plan.Priorities) != 2 {
		t.Fatalf("its vision = %+v, %v", stored, err)
	}
}

// A plan is stale once work has merged since it was last written; a built
// plan never is.
func TestAPlanGoesStaleWhenWorkMergesAfterItWasWritten(t *testing.T) {
	written := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	plans := []PlanRecord{
		{ID: "plan-old", Status: PlanNotStarted, UpdatedAt: written},
		{ID: "plan-new", Status: PlanNotStarted, UpdatedAt: written.Add(48 * time.Hour)},
		{ID: "plan-built", Status: PlanBuilt, UpdatedAt: written},
	}
	MarkStale(plans, written.Add(24*time.Hour))
	if !plans[0].Stale || plans[1].Stale || plans[2].Stale {
		t.Fatalf("stale = %+v", plans)
	}
	MarkStale(plans, time.Time{})
	if plans[0].Stale {
		t.Fatal("a plan is stale in a project where nothing has merged")
	}
}

// A vision file from before plans were kept items still reads: its built
// plans are built, and the planning state it carried is ignored.
func TestAVisionFromBeforeKeptPlansStillReads(t *testing.T) {
	service, _ := newTestService(t)
	old := `{"project_id":"prj_old","plan":{"statement":"A shop.","confidence":"high","guesses":[],"priorities":[]},
		"source":"assistant","revision":3,
		"planning":{"status":"planning","decisions":["Sync nightly"],"open_questions":[],"research":[],"started_at":"2026-11-01T10:00:00Z","chat":"main"},
		"plans":[{"id":"plan-1","title":"Initial plan","goal":"A shop.","document":"# Shop","document_path":"docs/plans/shop.md",
			"decisions":[],"open_questions":[],"research":[],"slices":["read-stock"],"started_at":"2026-11-01T10:00:00Z","built_at":"2026-11-02T10:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(service.root, "visions", "prj_old.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	stored, err := service.Get(t.Context(), "prj_old")
	if err != nil || len(stored.Plans) != 1 || !stored.Plans[0].Built() || stored.Plans[0].Title != "Initial plan" {
		t.Fatalf("the old vision = %+v, %v", stored, err)
	}
	if _, err := service.WritePlan(t.Context(), "prj_old", stockPlan()); err != nil {
		t.Fatalf("a plan written next to it: %v", err)
	}
}

// A plan's slices go after the priorities that still have work to do: ones
// whose items are all delivered are used again, so plans built one after
// another do not pile up in P9.
func TestTheNextPlanGoesAfterWhatIsUnfinished(t *testing.T) {
	item := func(id, workOrder string, done bool, subs ...featureartifact.VisionItem) featureartifact.VisionItem {
		return featureartifact.VisionItem{ID: id, Title: id, FeatureID: workOrder, Done: done, Items: subs}
	}
	level := func(level int, items ...featureartifact.VisionItem) featureartifact.VisionPriority {
		return featureartifact.VisionPriority{Level: level, Items: items}
	}
	merged := func(workOrderID string) bool { return strings.HasPrefix(workOrderID, "merged") }
	for name, test := range map[string]struct {
		priorities []featureartifact.VisionPriority
		want       int
	}{
		"nothing yet":           {nil, 0},
		"all delivered":         {[]featureartifact.VisionPriority{level(0, item("a", "merged_a", false)), level(1, item("b", "", true))}, 0},
		"the first unfinished":  {[]featureartifact.VisionPriority{level(0, item("a", "", false)), level(1, item("b", "merged_b", false))}, 1},
		"work under way":        {[]featureartifact.VisionPriority{level(0, item("a", "", true)), level(1, item("b", "ftr_running", false))}, 2},
		"a group half done":     {[]featureartifact.VisionPriority{level(3, item("g", "", false, item("x", "", true), item("y", "", false)))}, 4},
		"a group all done":      {[]featureartifact.VisionPriority{level(3, item("g", "", false, item("x", "", true), item("y", "merged_y", false)))}, 0},
		"the last priority":     {[]featureartifact.VisionPriority{level(9, item("a", "", false))}, 9},
		"an emptied priority":   {[]featureartifact.VisionPriority{level(4), level(1, item("a", "", false))}, 2},
		"none known as merged":  {[]featureartifact.VisionPriority{level(2, item("a", "merged_a", false))}, 3},
		"late work done, early": {[]featureartifact.VisionPriority{level(0, item("a", "", false)), level(8, item("b", "", true))}, 1},
	} {
		delivered := merged
		if name == "none known as merged" {
			delivered = nil
		}
		if got := nextPriority(featureartifact.VisionPlan{Priorities: test.priorities}, delivered); got != test.want {
			t.Errorf("%s: P%d, want P%d", name, got, test.want)
		}
	}
}
