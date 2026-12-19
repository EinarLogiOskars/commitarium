package vision

import (
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// The writer is asked for the app's design brief, and a later rewrite that
// says nothing of the look keeps the one the vision has.
func TestTheVisionKeepsItsDesignBriefAcrossARewrite(t *testing.T) {
	service, worker := newTestService(t)
	session, _, err := service.Start(t.Context(), "prj_test", "codex", "gpt-5", ModeDescribe, "A calorie tracker", "start-1")
	if err != nil {
		t.Fatal(err)
	}
	first := worker.puts[0].Instructions
	for _, want := range []string{"write its design brief in design", "component library", "What we learned"} {
		if !strings.Contains(first, want) {
			t.Fatalf("the writer is not asked for %q", want)
		}
	}
	plan := samplePlan()
	plan.Design = "# Design\n\nWarm and quiet."
	done := workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Done.", VisionPlan: plan,
	}
	worker.finish(done)
	if _, err := service.GetSession(t.Context(), "prj_test", session.ID); err != nil {
		t.Fatal(err)
	}
	stored, err := service.Get(t.Context(), "prj_test")
	if err != nil || stored.Plan.Design != plan.Design {
		t.Fatalf("design = %q err=%v", stored.Plan.Design, err)
	}

	rewrite, _, err := service.Start(t.Context(), "prj_test", "codex", "gpt-5", ModeDescribe, "Add exercise too", "start-2")
	if err != nil {
		t.Fatal(err)
	}
	done.VisionPlan = samplePlan()
	worker.finish(done)
	if _, err := service.GetSession(t.Context(), "prj_test", rewrite.ID); err != nil {
		t.Fatal(err)
	}
	if stored, _ = service.Get(t.Context(), "prj_test"); stored.Plan.Design != plan.Design {
		t.Fatalf("the rewrite lost the design brief: %q", stored.Plan.Design)
	}

	long := featureartifact.VisionPlan{Statement: "x", Confidence: "high", Design: strings.Repeat("a", featureartifact.MaxDesignBytes+1)}
	if err := long.Validate(); err == nil {
		t.Fatal("a design brief past the limit is valid")
	}
}
