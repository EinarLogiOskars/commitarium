package project

import "time"

type Project struct {
	ID             string
	Name           string
	RecoveryPolicy RecoveryPolicy
	MergePolicy    MergePolicy
	AutonomyPolicy AutonomyPolicy
	// App marks a project the user uses as an app (APPS_PLAN.md).
	App bool
	// Imported marks a project that arrived with code already written:
	// imported, or installed from the Marketplace.
	Imported bool
	// AssistantMode is how the assistant works here (ADR-027); read it through
	// Assistant, which fills in the default for an unset one. Empty is unset:
	// the project follows its workspace's say.
	AssistantMode AssistantMode
	// GroupID is the workspace the project belongs to (ONE_MAYKA_PLAN.md,
	// Decision 3); empty when it is in none.
	GroupID string
	// GroupAssistantMode is the level of its workspace's say, read with the
	// project, which an unset AssistantMode follows; empty outside one.
	GroupAssistantMode AssistantMode
	DialogueLimits     DialogueLimits
	// AgentProviders and AgentModels are deprecated (ADR-027): projects no
	// longer choose agents or models for new work. New projects leave them
	// zero; older ones keep what they stored, which nothing uses as a default.
	AgentProviders    AgentProviders
	AgentModels       AgentModels
	ForgejoRepository *ForgejoRepository
	CreatedAt         time.Time
}

// ForgejoRepository is the verified internal repository identity for a
// project. Credentials and clone URLs are deliberately not part of this
// durable model.
type ForgejoRepository struct {
	Owner         string
	Name          string
	DefaultBranch string
	BoundAt       time.Time
}
