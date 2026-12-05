package project

import "errors"

// AssistantMode is the level of Mayka's say in a project (ADR-041): Ask
// first (assists, the default) or Build everything (builds, on for a project
// or app the user asked the top-level assistant to create). It is stored in
// projects.assistant_mode, a name kept from ADR-027; the rest of her say is
// her own words, kept with her chats. The level is a fact she reads when
// choosing to take or ask; it is not a mode the code branches on.
type AssistantMode string

const (
	AssistantModeBuilds  AssistantMode = "builds"
	AssistantModeAssists AssistantMode = "assists"
)

var ErrInvalidAssistantMode = errors.New("assistant mode must be builds or assists")

// AssistantModeUnset clears a project's own level, where the settings
// accept it: the project follows its workspace's say again.
const AssistantModeUnset AssistantMode = ""

// DefaultAssistantMode is the level a project starts with: Ask first.
func DefaultAssistantMode() AssistantMode {
	return AssistantModeAssists
}

func (mode AssistantMode) IsValid() bool {
	return mode == AssistantModeBuilds || mode == AssistantModeAssists
}

// Assistant is the level of Mayka's say in the project, the one every
// decision reads (ONE_MAYKA_PLAN.md, W3): its own when it set one; else its
// workspace's, when it is in one; else the default, Ask first.
func (project Project) Assistant() AssistantMode {
	if project.AssistantMode.IsValid() {
		return project.AssistantMode
	}
	if project.GroupID != "" && project.GroupAssistantMode.IsValid() {
		return project.GroupAssistantMode
	}
	return DefaultAssistantMode()
}

// FollowsGroup reports whether the project's level is its workspace's: it
// is in one and set none of its own.
func (project Project) FollowsGroup() bool {
	return project.GroupID != "" && !project.AssistantMode.IsValid()
}

// BuildsEverything reports whether Mayka's say in the project is Build
// everything.
func (project Project) BuildsEverything() bool {
	return project.Assistant() == AssistantModeBuilds
}
