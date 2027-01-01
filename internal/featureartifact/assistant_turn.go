package featureartifact

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// AssistantTurn is what the assistant returns besides its reply: the actions
// it proposes, which run only once the user approves each one, and the notes
// it keeps for itself.
type AssistantTurn struct {
	Actions []AssistantAction `json:"actions"`
	// Notes replaces the assistant's notes for its scope when non-empty:
	// decisions, preferences, and a catalog of reusable work.
	Notes string `json:"notes"`
	// ChatTitle names the chat in a few words, while it has no name the user
	// or the assistant gave it; empty keeps its name.
	ChatTitle string `json:"chat_title,omitempty"`
	// Overview replaces, in a project's chat, what the project does and
	// offers other apps, for every chat to read (APP_OVERVIEW_PLAN.md);
	// empty keeps it.
	Overview string `json:"overview,omitempty"`
	// Questions are what the assistant asks the user as cards with suggested
	// answers (ADR-039), at most MaxAssistantQuestions; the user answers each
	// once, with an option or in their own words.
	Questions []AssistantQuestion `json:"questions,omitempty"`
	// Remember are facts she keeps across chats and sessions, and Forget
	// the IDs of memories to drop (MAYKA_MEMORY_PLAN.md, Decision 5).
	Remember []MemoryNote `json:"remember,omitempty"`
	Forget   []string     `json:"forget,omitempty"`
	// HangUp ends the voice call this reply is heard on, once it has been
	// said: the user asked her to (conversations/voice.go).
	HangUp bool `json:"hang_up,omitempty"`
	// Approve are the IDs of her cards the user said yes to aloud on a voice
	// call (conversations/voice.go).
	Approve []string `json:"approve,omitempty"`
	// Show is the project the picture of a voice call turns to while this
	// reply is said, and ShowInside opens it there (conversations/voice.go).
	Show       string `json:"show,omitempty"`
	ShowInside bool   `json:"show_inside,omitempty"`
}

// MemoryNote is a fact Mayka keeps: a short title, a line of detail, whose
// it is (MemoryYou for the user's own, across projects; MemoryHere for the
// chat's project or workspace), and the work order it is about, if any. ID,
// when set, replaces that memory.
type MemoryNote struct {
	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Scope  string `json:"scope"`
	About  string `json:"about,omitempty"`
}

const (
	MemoryYou  = "you"
	MemoryHere = "here"
	// MaxMemoryTitleBytes and MaxMemoryDetailBytes bound one memory, and
	// maxMemoriesPerTurn what one turn keeps or drops.
	MaxMemoryTitleBytes  = 160
	MaxMemoryDetailBytes = 800
	maxMemoriesPerTurn   = 10
)

// NormalizeMemories trims memories and keeps those that fit: one without a
// title, or with an unknown scope, is left out rather than failing the
// turn, and long text is cut.
func NormalizeMemories(notes []MemoryNote) []MemoryNote {
	kept := make([]MemoryNote, 0, min(len(notes), maxMemoriesPerTurn))
	for _, note := range notes {
		if len(kept) == maxMemoriesPerTurn {
			break
		}
		note.ID = strings.TrimSpace(note.ID)
		note.Title = clipText(strings.Join(strings.Fields(note.Title), " "), MaxMemoryTitleBytes)
		note.Detail = clipText(strings.TrimSpace(note.Detail), MaxMemoryDetailBytes)
		note.Scope = strings.ToLower(strings.TrimSpace(note.Scope))
		note.About = strings.TrimSpace(note.About)
		if note.Scope == "" {
			note.Scope = MemoryHere
		}
		if note.Title == "" || (note.Scope != MemoryYou && note.Scope != MemoryHere) {
			continue
		}
		kept = append(kept, note)
	}
	return kept
}

// clipText cuts text at limit bytes, on a character's start.
func clipText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit - len("…")
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimSpace(text[:cut]) + "…"
}

// AssistantQuestion is a question to the user with the answers the
// assistant suggests: Suggested indexes the one it would pick, or is -1 when
// the question asks a fact about the user rather than a choice.
type AssistantQuestion struct {
	Text      string   `json:"text"`
	Options   []string `json:"options"`
	Suggested int      `json:"suggested"`
}

type AssistantActionType string

const (
	// AssistantCreateWorkOrder drafts a work order, optionally for a vision
	// item, with its steps, agents, models, and whether to write tests.
	AssistantCreateWorkOrder AssistantActionType = "create_work_order"
	// AssistantStartWorkOrder starts a draft or ready work order.
	AssistantStartWorkOrder AssistantActionType = "start_work_order"
	// AssistantChangeModels switches a working run's models.
	AssistantChangeModels AssistantActionType = "change_models"
	// AssistantAddVisionItem adds an item to the vision at a priority,
	// optionally linking a work order done outside the plan.
	AssistantAddVisionItem AssistantActionType = "add_vision_item"
	// AssistantStartAutopilot hands the assistant a goal: the open items of
	// one vision priority, which it then drives to merged on its own. Only
	// the user hands a goal (ADR-041): Mayka's turns no longer offer it, and
	// one she produced is never applied on its own.
	AssistantStartAutopilot AssistantActionType = "start_autopilot"
	// AssistantContinueWorkOrder continues a work order whose run waits on a
	// blocker, with optional guidance for its agents.
	AssistantContinueWorkOrder AssistantActionType = "continue_work_order"
	// AssistantRecoverWorkOrder recovers a work order whose run waits on a
	// blocker, in the way How names (ADR-032).
	AssistantRecoverWorkOrder AssistantActionType = "recover_work_order"
	// AssistantMergeWorkOrder merges a work order that waits at its merge
	// gate, when the user said to.
	AssistantMergeWorkOrder AssistantActionType = "merge_work_order"
	// AssistantCloseWorkOrder ends a work order without merging it, keeping
	// its history: a duplicate, or work the user no longer wants.
	AssistantCloseWorkOrder AssistantActionType = "close_work_order"
	// AssistantLinkWorkOrders records what existing work orders build on
	// (Links), for work made before builds_on was kept: the Work graph then
	// draws it as a tree (TECH_TREE_PLAN.md).
	AssistantLinkWorkOrders AssistantActionType = "link_work_orders"
	// AssistantCreateApp creates a new app at the top level: a project used
	// as an app, named by Title and built from Description, the card's
	// summary, and AppBrief, all the assistant gathered (APPS_PLAN.md,
	// ADR-035).
	AssistantCreateApp AssistantActionType = "create_app"
	// AssistantPlanProject creates a project at the top level, in Developer
	// mode only, for a request that is a real project rather than a
	// self-contained app: named by Title, with Description its goal and
	// AppBrief what the assistant gathered so far, it is planned with the
	// user in its chat before anything is built.
	AssistantPlanProject AssistantActionType = "plan_project"
	// AssistantSetUpPreview sets the app's preview up, or fixes one that
	// fails to start, in a work order that merges only once Commitarium's
	// preview check of its commit passes (ADR-028). Guidance says what is
	// failing, for its agent.
	AssistantSetUpPreview AssistantActionType = "set_up_preview"
	// AssistantDeployApp deploys the app's latest merged version on the
	// server, for visitors (PUBLISHING_PLAN.md). Commitarium records it and
	// the user's app runs the deploy once they approve it, so it is always a
	// card, never autopilot's. Domain, when set, proposes its address too:
	// Name under Domain (empty for the domain itself) and Aliases, its extra
	// addresses (MULTI_DOMAIN_PLAN.md).
	AssistantDeployApp AssistantActionType = "deploy_app"
	// AssistantSetAppsPage turns the server's apps page on with who may open
	// it (How: public, private or company) or off (How: off), as the user
	// asked (APPS_PAGE_PLAN.md, A4). The user's app makes the change once they
	// approve it, so it is always a card. A password is never chosen here:
	// private keeps the page's password, or sends the user to Settings.
	// Domain names whose page; empty is the first domain's.
	AssistantSetAppsPage AssistantActionType = "set_apps_page"
	// AssistantListOnAppsPage lists this app on the apps page (How: list) or
	// hides it there (How: hide). Always a card.
	AssistantListOnAppsPage AssistantActionType = "list_on_apps_page"
	// The server's setup cards (MULTI_DOMAIN_PLAN.md, M5): the user's app
	// makes each change through the host once they approve it, as Settings
	// does, and tells Commitarium what the host answered, which becomes the
	// card's result. Always cards; Mayka gets no new access.
	//
	// AssistantAddDomain adds Domain to the server, with one wildcard record
	// (How: wildcard, or empty) or a record for each address (How:
	// each_name). The host checks its DNS on the way.
	AssistantAddDomain AssistantActionType = "add_domain"
	// AssistantInstallAuthentik sets authentik up on the server for Domain
	// (empty: the first), or connects Domain to the authentik already there.
	AssistantInstallAuthentik AssistantActionType = "install_authentik"
	// AssistantSetAppAccess sets who may open a deployed app (How: public,
	// private or company), with Groups for company. App names it by its main
	// address; empty is this project's app. A password is never chosen
	// here: private keeps the app's own, or sends the user to its page.
	AssistantSetAppAccess AssistantActionType = "set_app_access"
	// AssistantSetHomelab turns Homelab mode on or off (How). Off warns, in
	// the card and before anything happens, when this computer would lose
	// the server.
	AssistantSetHomelab AssistantActionType = "set_homelab"
	// AssistantWriteVision has Commitarium write the project's vision on the
	// assistant's agent from Description: what the project is for, in the
	// user's words (ADR-020), where the assistant builds everything.
	AssistantWriteVision AssistantActionType = "write_vision"
	// AssistantSetUpStack sets the project up on the stack its vision
	// recommends, or detects the stack of the code it has.
	AssistantSetUpStack AssistantActionType = "set_up_stack"
	// AssistantAnswerHelper answers a helper the assistant started (ADR-035):
	// Guidance is the answer to the question Helper asked.
	AssistantAnswerHelper AssistantActionType = "answer_helper"
	// AssistantWriteBrief has the brief writer write a draft work order's
	// brief from Description, what the assistant gathered (ADR-035).
	AssistantWriteBrief AssistantActionType = "write_brief"
	// AssistantAcceptBrief accepts the brief the brief writer proposed, which
	// makes the work order Ready. Commitarium proposes it from the helper's
	// result; the assistant never does.
	AssistantAcceptBrief AssistantActionType = "accept_brief"
	// AssistantDesignStack has the stack designer suggest the project's
	// stack from Description, or check the stack of an imported repository's
	// code (ADR-035).
	AssistantDesignStack AssistantActionType = "design_stack"
	// AssistantApplyStack applies the stack the stack designer suggested.
	// Commitarium proposes it from the helper's result; the assistant never
	// does.
	AssistantApplyStack AssistantActionType = "apply_stack"
	// AssistantResearch has a research helper look up Description, a
	// question of fact, on the web (ADR-035); Title names it in a few
	// words. Its findings and sources come back to the assistant.
	AssistantResearch AssistantActionType = "research"
	// AssistantDelegate briefs a general helper (HELPERS_PLAN.md): Title
	// names the task in a few words and Description is the full brief. It
	// may search the web and writes files, which come back to the assistant
	// with its summary.
	AssistantDelegate AssistantActionType = "delegate"
	// AssistantRevise sends the user's change to a file a general helper made
	// back to that helper (H8): Helper names it, by its ID or the file's
	// name, and Guidance is the change in the assistant's words. Like
	// delegate, it is sent at once.
	AssistantRevise AssistantActionType = "revise"
	// AssistantUpdatePlan writes a plan the project keeps (ADR-043), whole
	// and in one step: PlanDocument is the written plan and PlanItems its
	// slices, Title its name, Description its goal, and Decisions,
	// OpenQuestions, StackPresets, Frameworks and PlanUses its other parts.
	// Without PlanID it is a new plan; with one, the revision of that plan.
	// It is her own writing and builds nothing, so it is applied at once.
	AssistantUpdatePlan AssistantActionType = "update_plan"
	// AssistantBuildPlan is the decision to build the plan PlanID names:
	// its slices become vision items, handed to Mayka as a goal. It is
	// taken when the user's message asked for it and a card otherwise.
	// Without PlanID it is the plan the same reply wrote.
	AssistantBuildPlan AssistantActionType = "build_plan"
	// AssistantStartPlanning opened a plan in a chat while planning was a
	// state of the chat. It is no longer proposed; a card stored from then
	// resolves without doing anything.
	AssistantStartPlanning AssistantActionType = "start_planning"
	// AssistantSetSay records how much Mayka does in the project, as the
	// user told her (ADR-041): Level, when set, is ask_first or
	// build_everything, and Words, when set, replace her own words for the
	// rest ("advise only", "deploy after each change"). Applied at once.
	AssistantSetSay AssistantActionType = "set_say"
	// AssistantDropGoalItem drops VisionItemID from the autopilot goal the
	// user handed Mayka, when the user said to skip it, with Reason why, so
	// the goal can finish without it (ADR-041). Applied at once.
	AssistantDropGoalItem AssistantActionType = "drop_goal_item"
	// AssistantApprovePackages approves the system packages the lead of
	// WorkOrderID asked for, as the user's Approve does: the host installs
	// them and the lead goes on. AssistantDeclinePackages declines them, with
	// Reason why, and the lead goes on without. Both are Mayka's to take for
	// work that is hers to finish.
	AssistantApprovePackages AssistantActionType = "approve_packages"
	AssistantDeclinePackages AssistantActionType = "decline_packages"
	// AssistantWithdrawCard takes back CardID, a card of Mayka's that still
	// waits for the user where her chat reaches, with Reason why: the user
	// said no (UserSaidNo), the work was done another way, the need has
	// gone. Applied at once, on the card itself: it is never a card of its
	// own.
	AssistantWithdrawCard AssistantActionType = "withdraw_card"
	// AssistantCreateWorkspace creates a workspace named Title and moves
	// ProjectIDs into it; from a project's chat that project joins too, and
	// from the top level the chat moves into the workspace
	// (WORKSPACE_ACTIONS_PLAN.md). Always waits for the user's approval.
	AssistantCreateWorkspace AssistantActionType = "create_workspace"
	// AssistantMoveProject moves ProjectIDs into WorkspaceID, or out of
	// their workspace when it is empty. Always waits for approval.
	AssistantMoveProject AssistantActionType = "move_project"
	// AssistantDeleteWorkspace deletes WorkspaceID: its projects stay,
	// moved out, and only its own chats go. Always waits for approval.
	AssistantDeleteWorkspace AssistantActionType = "delete_workspace"
)

// WorkspaceCard reports an action that changes the user's workspaces.
func WorkspaceCard(kind AssistantActionType) bool {
	switch kind {
	case AssistantCreateWorkspace, AssistantMoveProject, AssistantDeleteWorkspace:
		return true
	}
	return false
}

// The levels of Mayka's say in a project (ADR-041).
const (
	SayAskFirst        = "ask_first"
	SayBuildEverything = "build_everything"
)

// What an action's After waits for: the work it follows merged, or that
// merge live on its project's deployment.
const (
	AfterMerged   = "merged"
	AfterDeployed = "deployed"
)

// MaxSayWordsBytes bounds Mayka's words in her say.
const MaxSayWordsBytes = 2000

// PlanItem is one item of the build plan at a priority, 0 for P0. Items,
// when any, are its sub-items: the slices of a feature planned as one item
// (PLAN_MODE_PLAN.md PM6), each a work order of its own.
type PlanItem struct {
	Priority    int           `json:"priority"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Items       []PlanSubItem `json:"items,omitempty"`
}

// PlanSubItem is a sub-item of a build plan's item: one slice.
type PlanSubItem struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

const (
	// MaxPlanDocumentBytes bounds the written plan (PLAN_MODE_PLAN.md PM6),
	// and MaxPlanDocumentPathBytes the path it is committed at.
	MaxPlanDocumentBytes     = 32 * 1024
	MaxPlanDocumentPathBytes = 200
	maxPlanSubItems          = 20
)

// AssistantAction is one proposed action. Fields that do not apply to its
// type are empty.
type AssistantAction struct {
	Type   AssistantActionType `json:"type"`
	Reason string              `json:"reason"`
	// create_work_order
	Title        string `json:"title"`
	Description  string `json:"description"`
	VisionItemID string `json:"vision_item_id"`
	// Steps is "full", "reviewed_plan", "planned", or "quick" (ADR-018,
	// ADR-031).
	Steps string `json:"steps"`
	// Agents and models, for create, start, and change: the assistant's
	// choice (ADR-027). Empty keeps the work order's own choice or the run's
	// current one; a project has no defaults.
	LeadAgent     string `json:"lead_agent"`
	LeadModel     string `json:"lead_model"`
	ReviewerAgent string `json:"reviewer_agent"`
	ReviewerModel string `json:"reviewer_model"`
	// Planning models and efforts by phase, for create and start (ADR-031).
	// Empty keeps the role's model and the model's default effort.
	LeadPlanModel      string `json:"lead_plan_model"`
	LeadPlanEffort     string `json:"lead_plan_effort"`
	LeadEffort         string `json:"lead_effort"`
	ReviewerPlanModel  string `json:"reviewer_plan_model"`
	ReviewerPlanEffort string `json:"reviewer_plan_effort"`
	ReviewerEffort     string `json:"reviewer_effort"`
	// start_work_order, change_models, and add_vision_item (optional)
	WorkOrderID string `json:"work_order_id"`
	// Priority is the level of a new vision item, or of the priority an
	// autopilot goal finishes: 0 for P0, 1 for P1, and so on.
	Priority int `json:"priority"`
	// When is "now" or "next_turn", for change_models.
	When string `json:"when"`
	// How, for recover_work_order: "recheck", "continue", "message",
	// "fresh_conversation", or "back_to_ready" (ADR-032).
	How string `json:"how"`
	// Guidance is what continue_work_order tells the agents; empty retries.
	// For set_up_preview it is what fails, if the assistant knows.
	Guidance string `json:"guidance"`
	// After, for a work order to create or start, names work it must follow:
	// a work order's ID, or the title of another of the assistant's actions.
	// Autopilot starts it only once that work has merged: it needs that
	// work's code or result (ADR-036).
	After string `json:"after"`
	// AfterProject, when After names work in another project of the same
	// workspace, is that project's ID; empty is the action's own project.
	// AfterWhen is "deployed" to wait until that work is live on the
	// project's deployment, not only merged; empty or "merged" waits for the
	// merge (ONE_MAYKA_PLAN.md, Decision 3).
	AfterProject string `json:"after_project,omitempty"`
	AfterWhen    string `json:"after_when,omitempty"`
	// BuildsOn, for a work order to create or start, names the work in its
	// own project it builds on: work order IDs, or titles of the
	// assistant's other actions. It starts only once each has merged, and
	// the Work graph draws it under them (TECH_TREE_PLAN.md, T1).
	BuildsOn []string `json:"builds_on,omitempty"`
	// Links, for link_work_orders, are existing work orders and what each
	// builds on.
	Links []WorkOrderLinks `json:"links,omitempty"`
	// Helper, for answer_helper, names the helper that asked; for a card
	// from a helper's result, the helper that proposed it.
	Helper string `json:"helper"`
	// Brief, for create_work_order, has the new work order's brief written
	// from Description before it starts (ADR-035): it is created as a draft.
	Brief bool `json:"brief,omitempty"`
	// AppBrief, for create_app and plan_project, is what the assistant gathered with the user
	// (what the app is for, decisions, research with sources, what is left
	// out), handed in full to the writer who plans the app; Assumptions are
	// what it guessed, shown on the card.
	AppBrief    string   `json:"app_brief,omitempty"`
	Assumptions []string `json:"assumptions,omitempty"`
	// TopicStart, for create_app and plan_project from a top-level chat that
	// talked of other things first, is the opening words of the user's
	// message where the new project came up: the chat from there becomes the
	// project's chat, and what came before is deleted, as the card says.
	// Empty moves the whole chat.
	TopicStart string `json:"topic_start,omitempty"`
	// Attachments, for create_work_order, name the files the user attached
	// that its agents need; the work order's goal names them, so the lead
	// sees them.
	Attachments []string `json:"attachments,omitempty"`
	// PlanID names the plan build_plan builds and update_plan revises;
	// empty on update_plan writes a new plan, whose ID it then carries.
	PlanID string `json:"plan_id,omitempty"`
	// PlanDocument, for update_plan, is the written plan in markdown, with
	// its slices as a numbered checklist, and PlanItems the same slices as
	// build items (PLAN_MODE_PLAN.md PM6); a revision that leaves them empty
	// keeps them. Decisions, OpenQuestions and PlanUses (the research and
	// helper files the plan was written from, by name) are the plan's lists
	// in full, and StackPresets, when any, with Frameworks, its stack.
	PlanDocument  string     `json:"plan_document,omitempty"`
	PlanItems     []PlanItem `json:"plan_items,omitempty"`
	Decisions     []string   `json:"decisions,omitempty"`
	OpenQuestions []string   `json:"open_questions,omitempty"`
	PlanUses      []string   `json:"plan_uses,omitempty"`
	StackPresets  []string   `json:"stack_presets,omitempty"`
	Frameworks    string     `json:"frameworks,omitempty"`
	// Domain, Name and Aliases, for the server's cards: the domain a card
	// acts on, and for deploy_app the address it proposes (the empty Name is
	// the domain itself) with its extra addresses.
	Domain  string       `json:"domain,omitempty"`
	Name    string       `json:"name,omitempty"`
	Aliases []AppAddress `json:"aliases,omitempty"`
	// App, for set_app_access, is the app's main address, such as
	// notes.example.com; empty is this project's app. Groups are who may
	// open it with company sign-in; none is anyone at the company.
	App    string   `json:"app,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// Asked, for a card the server's host applies (AppliedOnHost), says the
	// user's own message asked for exactly this change, with nothing Mayka
	// had to guess: it is then applied at once, without asking again,
	// unless it removes, stops, hides or moves something, or turns Homelab.
	// On an action on a work order it says the user asked for it or, for a
	// continuation past a round limit, that its guidance is their decision.
	Asked bool `json:"asked,omitempty"`
	// TestApp, for delegate, has the helper test the project's app: it gets
	// a throwaway preview of the default branch with the test accounts, a
	// headless browser, and reports with screenshots (HELPERS_PLAN.md, H6).
	TestApp bool `json:"test_app,omitempty"`
	// Take is Mayka's choice for this action (ADR-041): true takes it,
	// applied right after her turn unless a hard limit stops it; false asks
	// for it, as a card the user approves.
	Take bool `json:"take,omitempty"`
	// Finish, for create_work_order: the user handed her this work to
	// finish without them, so it runs through and merges once its gates
	// pass (ADR-044). Kept only with Asked, or for an item of the goal.
	Finish bool `json:"finish,omitempty"`
	// Words, for set_say: her say in her own words. Level is what cards
	// from before ADR-044 carried, a level the say no longer has (ask_first or
	// build_everything), and her words for the rest; empty keeps each.
	Level string `json:"level,omitempty"`
	Words string `json:"words,omitempty"`
	// ProjectID names the project the action acts on. In a workspace's chat
	// every action on a project names one of the workspace's projects
	// (ONE_MAYKA_PLAN.md, Decision 3); a project's own chat acts only on its
	// project. Once a create_app or plan_project card is applied, it names
	// the project it created.
	ProjectID string `json:"project_id,omitempty"`
	// WorkspaceID, for move_project, is the workspace the projects move
	// into, empty to move them out; for delete_workspace, the workspace to
	// delete, empty in that workspace's own chat. Once a create_workspace
	// card is applied, it names the workspace it created.
	WorkspaceID string `json:"workspace_id,omitempty"`
	// ProjectIDs, for create_workspace and move_project, are the projects
	// to move; a project's own chat names only itself, or none.
	ProjectIDs []string `json:"project_ids,omitempty"`
	// CardID, for withdraw_card, is the waiting card to take back, by the
	// ID her turn shows it under.
	CardID string `json:"card_id,omitempty"`
	// UserSaidNo, for withdraw_card, says the user turned the card's work
	// down, so it is not to be proposed again; false when the work went
	// another way or the need has gone.
	UserSaidNo bool `json:"user_said_no,omitempty"`
}

// AppAddress is an address under one of the server's domains: Name is empty
// for the domain itself.
// WorkOrderLinks is one existing work order and the work orders in its own
// project it builds on, by ID or exact title; empty clears them.
type WorkOrderLinks struct {
	WorkOrderID string   `json:"work_order_id"`
	BuildsOn    []string `json:"builds_on"`
}

// maxLinks bounds the work orders one link_work_orders names.
const maxLinks = 100

type AppAddress struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

const (
	maxDomainBytes  = 253
	maxNameBytes    = 63
	maxAppAliases   = 10
	maxAccessGroups = 20
)

// AppliedOnHost reports a card the server's host applies, with what the
// host answered as its result (THIN_CLIENT_PLAN.md, T1): the server cards,
// deploying, and the apps page's.
func AppliedOnHost(kind AssistantActionType) bool {
	switch kind {
	case AssistantDeployApp, AssistantSetAppsPage, AssistantListOnAppsPage:
		return true
	}
	return ServerCard(kind)
}

// ServerCard reports a card that sets the server up, applied by its host.
func ServerCard(kind AssistantActionType) bool {
	switch kind {
	case AssistantAddDomain, AssistantInstallAuthentik, AssistantSetAppAccess, AssistantSetHomelab:
		return true
	}
	return false
}

// AnyChat reports a card about the user's server, which a chat outside any
// project may carry too, such as one on serving apps.
func AnyChat(kind AssistantActionType) bool {
	return ServerCard(kind) || kind == AssistantSetAppsPage
}

// validDomain checks a domain's shape loosely: the host checks it for real.
func validDomain(domain string) bool {
	return domain != "" && len(domain) <= maxDomainBytes && strings.Contains(domain, ".") &&
		!strings.ContainsAny(domain, " /:@*")
}

// validName checks an address name's shape loosely; empty is the domain
// itself.
func validName(name string) bool {
	return len(name) <= maxNameBytes && !strings.ContainsAny(name, " ./:@*")
}

// PhaseChoices are the action's planning models and efforts (ADR-031); nil
// when it names none.
func (action AssistantAction) PhaseChoices() *project.PhaseChoices {
	choices := project.PhaseChoices{
		LeadPlanModel: action.LeadPlanModel, LeadPlanEffort: action.LeadPlanEffort, LeadEffort: action.LeadEffort,
		ReviewerPlanModel: action.ReviewerPlanModel, ReviewerPlanEffort: action.ReviewerPlanEffort,
		ReviewerEffort: action.ReviewerEffort,
	}
	if choices == (project.PhaseChoices{}) {
		return nil
	}
	return &choices
}

const (
	// MaxAssistantActions bounds a turn's actions: enough to create and
	// start a whole wave of work orders at once.
	MaxAssistantActions   = 32
	MaxAssistantNoteBytes = 16 * 1024
	// MaxChatTitleBytes bounds the title an assistant turn gives its chat,
	// which the coordinator shortens to fit the chat list.
	MaxChatTitleBytes = 1024
	// MaxAppBriefBytes bounds a new app's brief, so it fits the new app's
	// notes with a line that introduces it.
	MaxAppBriefBytes = 15 * 1024
	// maxTopicStartBytes bounds the opening words that mark where a new
	// project came up in a chat.
	maxTopicStartBytes = 300
	// MaxAssistantQuestions bounds a turn's questions, and
	// Min/MaxQuestionOptions a question's suggested answers.
	MaxAssistantQuestions = 3
	MinQuestionOptions    = 2
	MaxQuestionOptions    = 4
	maxQuestionBytes      = 1024
	maxOptionBytes        = 200
	maxAssumptions        = 20
	maxAttachments        = 10
	maxPlanItems          = 60
)

// What a plan holds at most of its decisions, open questions, and the
// research and files it used: checked as her update_plan is read, and again
// where the plan is kept (vision.WritePlan).
const (
	MaxPlanDecisions = 40
	MaxPlanQuestions = 20
	MaxPlanUses      = 30
)

// MaxBuildsOn bounds the work one work order builds on.
const MaxBuildsOn = 10

// MaxOverviewBytes bounds a project's overview: a few sentences.
const MaxOverviewBytes = 600

// ShortOverview is an overview on one line, cut at MaxOverviewBytes.
func ShortOverview(overview string) string {
	overview = strings.Join(strings.Fields(overview), " ")
	if len(overview) <= MaxOverviewBytes {
		return overview
	}
	cut := MaxOverviewBytes
	for cut > 0 && !utf8.RuneStart(overview[cut]) {
		cut--
	}
	return strings.TrimSpace(overview[:cut]) + "…"
}

// Normalize trims the turn and checks its actions.
func (turn AssistantTurn) Normalize() (AssistantTurn, error) {
	turn.Notes = strings.TrimSpace(turn.Notes)
	turn.Overview = ShortOverview(turn.Overview)
	turn.ChatTitle = strings.Join(strings.Fields(turn.ChatTitle), " ")
	if len(turn.ChatTitle) > MaxChatTitleBytes {
		return AssistantTurn{}, fmt.Errorf("%w: the chat's title is too long", ErrInvalidArtifact)
	}
	if len(turn.Notes) > MaxAssistantNoteBytes {
		return AssistantTurn{}, fmt.Errorf("%w: the assistant's notes are too long", ErrInvalidArtifact)
	}
	turn.Questions = NormalizeQuestions(turn.Questions)
	turn.Remember = NormalizeMemories(turn.Remember)
	forget := turn.Forget[:0:0]
	for _, id := range turn.Forget {
		if id = strings.TrimSpace(id); id != "" && len(forget) < maxMemoriesPerTurn {
			forget = append(forget, id)
		}
	}
	turn.Forget = forget
	if len(turn.Actions) > MaxAssistantActions {
		return AssistantTurn{}, fmt.Errorf("%w: at most %d actions per turn", ErrInvalidArtifact, MaxAssistantActions)
	}
	for index := range turn.Actions {
		action := &turn.Actions[index]
		for _, field := range []*string{
			&action.Reason, &action.Title, &action.Description, &action.VisionItemID, &action.Steps,
			&action.LeadAgent, &action.LeadModel, &action.ReviewerAgent, &action.ReviewerModel,
			&action.LeadPlanModel, &action.LeadPlanEffort, &action.LeadEffort,
			&action.ReviewerPlanModel, &action.ReviewerPlanEffort, &action.ReviewerEffort,
			&action.WorkOrderID, &action.When, &action.How, &action.Guidance, &action.After, &action.AfterProject, &action.AfterWhen, &action.Helper,
			&action.AppBrief, &action.TopicStart, &action.Frameworks, &action.PlanID, &action.PlanDocument, &action.App,
			&action.Level, &action.Words, &action.ProjectID, &action.CardID,
		} {
			*field = strings.TrimSpace(*field)
		}
		// Addresses are lower case, as the host keeps them.
		for _, field := range []*string{&action.Domain, &action.Name} {
			*field = strings.ToLower(strings.TrimSpace(*field))
		}
		for index := range action.Aliases {
			alias := &action.Aliases[index]
			alias.Domain = strings.ToLower(strings.TrimSpace(alias.Domain))
			alias.Name = strings.ToLower(strings.TrimSpace(alias.Name))
		}
		for _, list := range []*[]string{
			&action.Assumptions, &action.Decisions, &action.OpenQuestions, &action.StackPresets, &action.Attachments,
			&action.PlanUses, &action.Groups, &action.BuildsOn,
		} {
			kept := (*list)[:0:0]
			for _, line := range *list {
				if line = strings.TrimSpace(line); line != "" {
					kept = append(kept, line)
				}
			}
			*list = kept
		}
		for index := range action.Links {
			link := &action.Links[index]
			link.WorkOrderID = strings.TrimSpace(link.WorkOrderID)
			kept := link.BuildsOn[:0:0]
			for _, entry := range link.BuildsOn {
				if entry = strings.TrimSpace(entry); entry != "" {
					kept = append(kept, entry)
				}
			}
			link.BuildsOn = kept
		}
		for index := range action.PlanItems {
			item := &action.PlanItems[index]
			item.Title, item.Description = strings.TrimSpace(item.Title), strings.TrimSpace(item.Description)
			for sub := range item.Items {
				item.Items[sub].Title = strings.TrimSpace(item.Items[sub].Title)
				item.Items[sub].Description = strings.TrimSpace(item.Items[sub].Description)
			}
		}
		if err := action.validate(); err != nil {
			return AssistantTurn{}, fmt.Errorf("%w: action %d: %v", ErrInvalidArtifact, index+1, err)
		}
	}
	return turn, nil
}

// NormalizeQuestions trims questions and keeps those that fit: a question
// without text or two answers, or too long, is left out rather than failing
// the turn, past four answers the rest are dropped, a suggestion out of
// range falls to the first answer, and past three questions the rest are
// dropped. A catch-all answer ("Something else", "Other") is left out: the
// card always offers the user their own.
func NormalizeQuestions(questions []AssistantQuestion) []AssistantQuestion {
	kept := make([]AssistantQuestion, 0, min(len(questions), MaxAssistantQuestions))
	for _, question := range questions {
		if len(kept) == MaxAssistantQuestions {
			break
		}
		question.Text = strings.Join(strings.Fields(question.Text), " ")
		if question.Text == "" || len(question.Text) > maxQuestionBytes {
			continue
		}
		options := make([]string, 0, MaxQuestionOptions)
		suggested := -1
		for index, option := range question.Options {
			option = strings.Join(strings.Fields(option), " ")
			if option == "" || len(option) > maxOptionBytes || slices.Contains(options, option) ||
				len(options) == MaxQuestionOptions || catchAll(option) {
				continue
			}
			if index == question.Suggested {
				suggested = len(options)
			}
			options = append(options, option)
		}
		if len(options) < MinQuestionOptions {
			continue
		}
		// A question about the user has no answer to suggest (-1); a choice
		// keeps one, the first when the one asked for is gone.
		if question.Suggested >= 0 {
			suggested = max(suggested, 0)
		}
		question.Options, question.Suggested = options, suggested
		kept = append(kept, question)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// catchAll reports an answer that only stands for "none of these".
func catchAll(option string) bool {
	switch strings.TrimRight(strings.ToLower(option), ".…!?") {
	case "something else", "other", "others", "anything else", "none of these", "none of the above", "else":
		return true
	}
	return false
}

func (action AssistantAction) validate() error {
	if action.Reason == "" || len(action.Reason) > MaxStepTextBytes {
		return fmt.Errorf("a reason is required")
	}
	if len(action.After) > MaxStepTextBytes || len(action.AfterProject) > MaxStepTextBytes {
		return fmt.Errorf("after is too long")
	}
	if len(action.BuildsOn) > MaxBuildsOn {
		return fmt.Errorf("builds_on names at most %d work orders", MaxBuildsOn)
	}
	for _, entry := range action.BuildsOn {
		if len(entry) > MaxStepTextBytes {
			return fmt.Errorf("a builds_on entry is too long")
		}
	}
	if len(action.BuildsOn) > 0 && action.Type != AssistantCreateWorkOrder && action.Type != AssistantStartWorkOrder {
		return fmt.Errorf("builds_on is for create_work_order and start_work_order")
	}
	if len(action.Links) > 0 && action.Type != AssistantLinkWorkOrders {
		return fmt.Errorf("links are for link_work_orders")
	}
	switch action.AfterWhen {
	case "", AfterMerged, AfterDeployed:
	default:
		return fmt.Errorf("after_when must be merged or deployed")
	}
	if action.After == "" && (action.AfterProject != "" || action.AfterWhen != "") {
		return fmt.Errorf("after_project and after_when need after")
	}
	switch action.Steps {
	case "", "full", "reviewed_plan", "planned", "quick":
	default:
		return fmt.Errorf("steps must be full, planned, or quick")
	}
	if action.TestApp && action.Type != AssistantDelegate {
		return fmt.Errorf("test_app is only for delegate")
	}
	switch action.Type {
	case AssistantCreateWorkOrder:
		if action.Title == "" || len(action.Title) > MaxStepTextBytes || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("a work order needs a title and a bounded description")
		}
		if len(action.Attachments) > maxAttachments {
			return fmt.Errorf("a work order carries at most %d attached files", maxAttachments)
		}
		for _, name := range action.Attachments {
			if len(name) > 100 || strings.ContainsAny(name, "/\\") {
				return fmt.Errorf("an attached file is named by its file name alone")
			}
		}
	case AssistantStartWorkOrder:
		if action.WorkOrderID == "" {
			return fmt.Errorf("start needs a work order")
		}
	case AssistantAddVisionItem:
		if action.Title == "" || len(action.Title) > MaxStepTextBytes || len(action.Description) > MaxStepTextBytes {
			return fmt.Errorf("a vision item needs a title and a short description")
		}
		if action.Priority < 0 || action.Priority > maxVisionPriority {
			return fmt.Errorf("priority runs from 0 to %d", maxVisionPriority)
		}
	case AssistantCreateApp, AssistantPlanProject:
		if action.Title == "" || len(action.Title) > 80 || action.Description == "" || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("an app or a project needs a short name and a description")
		}
		if len(action.TopicStart) > maxTopicStartBytes {
			return fmt.Errorf("topic_start is the opening words of one message, at most %d bytes", maxTopicStartBytes)
		}
		if len(action.AppBrief) > MaxAppBriefBytes || len(action.Assumptions) > maxAssumptions {
			return fmt.Errorf("the app's brief is too long, or it lists more than %d assumptions", maxAssumptions)
		}
		for _, assumption := range action.Assumptions {
			if len(assumption) > MaxStepTextBytes {
				return fmt.Errorf("an assumption is too long")
			}
		}
	case AssistantCloseWorkOrder:
		if action.WorkOrderID == "" {
			return fmt.Errorf("closing needs a work order")
		}
	case AssistantMergeWorkOrder:
		if action.WorkOrderID == "" {
			return fmt.Errorf("merging needs a work order")
		}
	case AssistantLinkWorkOrders:
		if len(action.Links) == 0 || len(action.Links) > maxLinks {
			return fmt.Errorf("link_work_orders names from 1 to %d work orders", maxLinks)
		}
		for _, link := range action.Links {
			if link.WorkOrderID == "" || len(link.WorkOrderID) > MaxStepTextBytes {
				return fmt.Errorf("each link names a work order")
			}
			if len(link.BuildsOn) > MaxBuildsOn {
				return fmt.Errorf("a work order builds on at most %d others", MaxBuildsOn)
			}
			for _, entry := range link.BuildsOn {
				if len(entry) > MaxStepTextBytes {
					return fmt.Errorf("a builds_on entry is too long")
				}
			}
		}
	case AssistantContinueWorkOrder:
		if action.WorkOrderID == "" || len(action.Guidance) > MaxGoalBytes {
			return fmt.Errorf("continuing needs a work order and bounded guidance")
		}
	case AssistantRecoverWorkOrder:
		if action.WorkOrderID == "" || len(action.Guidance) > MaxGoalBytes {
			return fmt.Errorf("recovering needs a work order and bounded guidance")
		}
		switch action.How {
		case "recheck", "continue", "fresh_conversation", "back_to_ready":
		case "message":
			if action.Guidance == "" {
				return fmt.Errorf("a message to the agents needs its text in guidance")
			}
		default:
			return fmt.Errorf("how must be recheck, continue, message, fresh_conversation, or back_to_ready")
		}
	case AssistantDeployApp:
		if action.Domain == "" && len(action.Aliases) > 0 {
			return fmt.Errorf("an address needs its domain")
		}
		if action.Domain == "" && !validName(action.Name) {
			return fmt.Errorf("a new app's address name uses letters, digits and hyphens, such as my-app")
		}
		switch action.How {
		case "", "public", "private", "company":
		default:
			return fmt.Errorf("how must be public, private, company, or empty")
		}
		if err := validGroups(action); err != nil {
			return err
		}
		if action.Domain != "" && (!validDomain(action.Domain) || !validName(action.Name)) {
			return fmt.Errorf("the address is a name (or empty, for the domain itself) under a domain")
		}
		if len(action.Aliases) > maxAppAliases {
			return fmt.Errorf("an app has at most %d extra addresses", maxAppAliases)
		}
		for _, alias := range action.Aliases {
			if !validDomain(alias.Domain) || !validName(alias.Name) {
				return fmt.Errorf("each extra address is a name (or empty, for the domain itself) under a domain")
			}
		}
	case AssistantSetAppsPage:
		switch action.How {
		case "public", "private", "company", "off":
		default:
			return fmt.Errorf("how must be public, private, company, or off")
		}
		if action.Domain != "" && !validDomain(action.Domain) {
			return fmt.Errorf("the domain is a name such as example.com")
		}
	case AssistantAddDomain:
		if !validDomain(action.Domain) {
			return fmt.Errorf("adding a domain needs it, such as example.com")
		}
		if action.How != "" && action.How != "wildcard" && action.How != "each_name" {
			return fmt.Errorf("how must be wildcard or each_name")
		}
	case AssistantInstallAuthentik:
		if action.Domain != "" && !validDomain(action.Domain) {
			return fmt.Errorf("the domain is a name such as example.com")
		}
	case AssistantSetAppAccess:
		switch action.How {
		case "public", "private", "company":
		default:
			return fmt.Errorf("how must be public, private, or company")
		}
		if len(action.App) > maxDomainBytes || strings.ContainsAny(action.App, " /") {
			return fmt.Errorf("the app is named by its main address, such as notes.example.com")
		}
		if err := validGroups(action); err != nil {
			return err
		}
	case AssistantSetHomelab:
		if action.How != "on" && action.How != "off" {
			return fmt.Errorf("how must be on or off")
		}
	case AssistantListOnAppsPage:
		if action.How != "list" && action.How != "hide" {
			return fmt.Errorf("how must be list or hide")
		}
	case AssistantSetUpPreview:
		if len(action.Guidance) > MaxGoalBytes {
			return fmt.Errorf("the preview's guidance is too long")
		}
	case AssistantWriteVision:
		if action.Description == "" || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("writing the vision needs a bounded description of the project")
		}
	case AssistantSetUpStack:
	case AssistantAnswerHelper:
		if action.Helper == "" || action.Guidance == "" || len(action.Guidance) > MaxGoalBytes {
			return fmt.Errorf("answering a helper needs the helper and a bounded answer in guidance")
		}
	case AssistantWriteBrief:
		if action.WorkOrderID == "" || action.Description == "" || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("writing a brief needs a work order and a bounded description")
		}
	case AssistantDesignStack:
		if len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("the stack's description is too long")
		}
	case AssistantDelegate:
		if action.Title == "" || len(action.Title) > MaxStepTextBytes ||
			action.Description == "" || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("delegate needs a short title and the brief in description")
		}
	case AssistantRevise:
		if action.Helper == "" || len(action.Helper) > MaxStepTextBytes || action.Guidance == "" || len(action.Guidance) > MaxGoalBytes {
			return fmt.Errorf("revise needs the helper or its file in helper, and the change in guidance")
		}
	case AssistantResearch:
		if action.Title == "" || len(action.Title) > MaxStepTextBytes ||
			action.Description == "" || len(action.Description) > MaxGoalBytes {
			return fmt.Errorf("research needs a short title and the question in description")
		}
	case AssistantUpdatePlan:
		if action.PlanID == "" && (action.PlanDocument == "" || len(action.PlanItems) == 0) {
			return fmt.Errorf("a new plan needs the written plan in plan_document and its slices in plan_items")
		}
		if len(action.Decisions) > MaxPlanDecisions || len(action.OpenQuestions) > MaxPlanQuestions ||
			len(action.PlanUses) > MaxPlanUses {
			return fmt.Errorf("a plan has at most %d decisions, %d open questions and %d things it used",
				MaxPlanDecisions, MaxPlanQuestions, MaxPlanUses)
		}
		if len(action.Title) > MaxStepTextBytes || len(action.PlanID) > MaxStepTextBytes ||
			len(action.Description) > MaxGoalBytes || len(action.Frameworks) > MaxStepTextBytes ||
			len(action.PlanItems) > maxPlanItems || len(action.StackPresets) > maxVisionStackPresets ||
			len(action.PlanDocument) > MaxPlanDocumentBytes {
			return fmt.Errorf("the plan is too long")
		}
		for _, line := range slices.Concat(action.Decisions, action.OpenQuestions, action.PlanUses) {
			if len(line) > MaxStepTextBytes {
				return fmt.Errorf("a decision, question or thing the plan used is too long")
			}
		}
		for _, item := range action.PlanItems {
			if item.Title == "" || len(item.Title) > MaxStepTextBytes || len(item.Description) > MaxStepTextBytes ||
				item.Priority < 0 || item.Priority > maxVisionPriority {
				return fmt.Errorf("each item of the build plan needs a title and a priority from 0 to %d", maxVisionPriority)
			}
			if len(item.Items) > maxPlanSubItems {
				return fmt.Errorf("an item of the build plan has at most %d sub-items", maxPlanSubItems)
			}
			for _, sub := range item.Items {
				if sub.Title == "" || len(sub.Title) > MaxStepTextBytes || len(sub.Description) > MaxStepTextBytes {
					return fmt.Errorf("each sub-item of the build plan needs a title and a short description")
				}
			}
		}
	case AssistantBuildPlan:
		if len(action.PlanID) > MaxStepTextBytes {
			return fmt.Errorf("the plan's ID is too long")
		}
	case AssistantStartAutopilot:
		// -1 is the whole vision (conversations.AllPriorities).
		if action.Priority < -1 || action.Priority > maxVisionPriority {
			return fmt.Errorf("priority runs from 0 to %d, or -1 for the whole vision", maxVisionPriority)
		}
	case AssistantDropGoalItem:
		if action.VisionItemID == "" {
			return fmt.Errorf("drop_goal_item needs the vision item")
		}
	case AssistantApprovePackages, AssistantDeclinePackages:
		if action.WorkOrderID == "" {
			return fmt.Errorf("a package request is answered for its work order, in work_order_id")
		}
	case AssistantWithdrawCard:
		if action.CardID == "" || len(action.CardID) > MaxStepTextBytes {
			return fmt.Errorf("withdraw_card needs the card's ID in card_id")
		}
	case AssistantSetSay:
		switch action.Level {
		case "", SayAskFirst, SayBuildEverything:
		default:
			return fmt.Errorf("level must be ask_first or build_everything")
		}
		if action.Level == "" && action.Words == "" {
			return fmt.Errorf("set_say needs words")
		}
		if len(action.Words) > MaxSayWordsBytes {
			return fmt.Errorf("the say's words are too long")
		}
	case AssistantCreateWorkspace:
		if strings.TrimSpace(action.Title) == "" || len(action.Title) > maxWorkspaceName {
			return fmt.Errorf("a workspace needs a name of at most %d characters", maxWorkspaceName)
		}
		if err := validProjectIDs(action.ProjectIDs); err != nil {
			return err
		}
	case AssistantMoveProject:
		if err := validProjectIDs(action.ProjectIDs); err != nil {
			return err
		}
		if action.WorkspaceID != "" && !strings.HasPrefix(action.WorkspaceID, "grp_") {
			return fmt.Errorf("workspace_id names a workspace (grp_…), or is empty to move the projects out")
		}
	case AssistantDeleteWorkspace:
		if action.WorkspaceID != "" && !strings.HasPrefix(action.WorkspaceID, "grp_") {
			return fmt.Errorf("workspace_id names a workspace (grp_…)")
		}
	case AssistantChangeModels:
		if action.WorkOrderID == "" || (action.LeadModel == "" && action.ReviewerModel == "") {
			return fmt.Errorf("changing models needs a work order and a model")
		}
		if action.When != "now" && action.When != "next_turn" {
			return fmt.Errorf("when must be now or next_turn")
		}
	default:
		return fmt.Errorf("unknown action type %q", action.Type)
	}
	return nil
}

// maxWorkspaceName and MaxWorkspaceProjects bound a workspace card: a
// workspace's name as the workspace store does, and the projects one moves.
const (
	maxWorkspaceName     = 120
	MaxWorkspaceProjects = 20
)

// validProjectIDs checks the projects a workspace card moves.
func validProjectIDs(ids []string) error {
	if len(ids) > MaxWorkspaceProjects {
		return fmt.Errorf("a workspace card moves at most %d projects", MaxWorkspaceProjects)
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "prj_") || len(id) > 64 {
			return fmt.Errorf("project_ids name projects by their IDs (prj_…)")
		}
	}
	return nil
}

// validGroups checks the groups of a card that sets company sign-in.
func validGroups(action AssistantAction) error {
	if len(action.Groups) > maxAccessGroups || (len(action.Groups) > 0 && action.How != "company") {
		return fmt.Errorf("groups are for company sign-in, at most %d", maxAccessGroups)
	}
	for _, group := range action.Groups {
		if len(group) > 100 {
			return fmt.Errorf("a group's name is too long")
		}
	}
	return nil
}
