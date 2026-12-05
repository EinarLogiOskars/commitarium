package project

import "testing"

// The level that holds is a project's own, else its workspace's while it is
// in one, else Ask first (ONE_MAYKA_PLAN.md, W3).
func TestTheLevelThatHolds(t *testing.T) {
	for name, test := range map[string]struct {
		project Project
		want    AssistantMode
		follows bool
	}{
		"its own":              {Project{AssistantMode: AssistantModeBuilds, GroupID: "grp_a", GroupAssistantMode: AssistantModeAssists}, AssistantModeBuilds, false},
		"its workspace's":      {Project{GroupID: "grp_a", GroupAssistantMode: AssistantModeBuilds}, AssistantModeBuilds, true},
		"outside any":          {Project{GroupAssistantMode: AssistantModeBuilds}, AssistantModeAssists, false},
		"neither set":          {Project{}, AssistantModeAssists, false},
		"workspace unreadable": {Project{GroupID: "grp_a"}, AssistantModeAssists, true},
	} {
		if got := test.project.Assistant(); got != test.want || test.project.FollowsGroup() != test.follows {
			t.Errorf("%s: %q (follows %v)", name, got, test.project.FollowsGroup())
		}
	}
}
