package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

// projectsWithFiles is a project service whose repository holds files.
type projectsWithFiles struct {
	*recordingProjectService
	files map[string]string
}

func (projects projectsWithFiles) ReadRepositoryFile(_ context.Context, _, path string, _ int64) ([]byte, error) {
	if contents, ok := projects.files[path]; ok {
		return []byte(contents), nil
	}
	return nil, project.ErrRepositoryFileNotFound
}

// The Vision page shows the design brief the repository keeps, and the
// vision's own until the setup has written the file.
func TestTheDesignBriefIsReadFromTheRepositoryThenTheVision(t *testing.T) {
	projects := projectsWithFiles{
		recordingProjectService: &recordingProjectService{getByIDResult: project.Project{ID: "prj_test"}},
		files:                   map[string]string{},
	}
	visions, err := vision.NewService(t.TempDir(), t.TempDir(), projects, noVisionWorkers)
	if err != nil {
		t.Fatal(err)
	}
	api := NewWithWorkspaceRealWorkflowDeletionAndModels(
		projects, &recordingFeatureService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, visions,
	)
	get := func() string {
		recorder := httptest.NewRecorder()
		api.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/projects/prj_test/design", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
		}
		return recorder.Body.String()
	}
	if body := get(); !strings.Contains(body, `"markdown":""`) {
		t.Fatalf("a project without a brief has one: %s", body)
	}
	if _, err := visions.Save(t.Context(), "prj_test", featureartifact.VisionPlan{
		Statement: "A calorie tracker.", Confidence: "high", Design: "Warm and quiet.",
		Priorities: []featureartifact.VisionPriority{}, Guesses: []string{},
	}, 0); err != nil {
		t.Fatal(err)
	}
	if body := get(); !strings.Contains(body, "Warm and quiet.") || !strings.Contains(body, `"source":"vision"`) {
		t.Fatalf("the vision's brief is not shown: %s", body)
	}
	projects.files[featureartifact.DesignBriefPath] = "# Design\n\nBold and bright.\n"
	if body := get(); !strings.Contains(body, "Bold and bright.") || !strings.Contains(body, `"source":"repository"`) {
		t.Fatalf("the repository's brief is not shown: %s", body)
	}
}

// The setup writes the brief the vision holds, and writes one itself when
// the vision has none.
func TestTheSetupWritesTheDesignBrief(t *testing.T) {
	with := projectSetupDescription("A calorie tracker.", "Node.js", "React with Vite", "Warm and quiet.")
	if !strings.Contains(with, "Warm and quiet.") || !strings.Contains(with, featureartifact.DesignBriefPath) ||
		!strings.Contains(with, "as it is") {
		t.Fatalf("the setup does not carry the brief: %s", with)
	}
	without := projectSetupDescription("A calorie tracker.", "Node.js", "React with Vite", "")
	if !strings.Contains(without, featureartifact.DesignBriefPath) || !strings.Contains(without, "component library") ||
		!strings.Contains(without, "written plan") {
		t.Fatalf("the setup does not write a brief of its own: %s", without)
	}
}
