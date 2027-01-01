package conversations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/modelguide"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/testaccounts"
	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
	"github.com/EinarLogiOskars/commitarium/internal/vision"
)

type FeatureLister interface {
	List(ctx context.Context, projectID string) ([]feature.Feature, error)
}

type VisionReader interface {
	Get(ctx context.Context, projectID string) (vision.Vision, error)
}

// DocumentLister lists the files attached to a project.
type DocumentLister interface {
	List(ctx context.Context, projectID string) ([]documents.Document, error)
}

// TestAccountLister lists a project's test logins for its preview, never
// their passwords.
type TestAccountLister interface {
	List(ctx context.Context, projectID string) ([]testaccounts.Summary, error)
}

type ToolchainReader interface {
	Get(ctx context.Context, projectID string) (toolchain.Manifest, error)
}

// ModelChoice is a model an agent's provider offers.
type ModelChoice struct {
	Provider    project.AgentProvider
	ID, Display string
	// Efforts are the reasoning efforts the model accepts; empty when the
	// catalog lists none.
	Efforts []string
}

// StateDescriber builds the assistant's picture of its scope from the
// coordinator's own services.
type StateDescriber struct {
	Projects   ProjectReader
	Agents     AgentLister
	Features   FeatureLister
	Visions    VisionReader
	Toolchains ToolchainReader
	Models     func(ctx context.Context) []ModelChoice
	// Runs, when set, adds what an unfinished work order's run is doing or
	// waiting for, and why.
	Runs RunReader
	// Usage, when set, reports each agent's account usage as its worker last
	// saw it, leaving out agents whose worker does not answer; nil means the
	// workers cannot be asked. The assistant weighs it when it chooses agents
	// (ADR-027).
	Usage func(ctx context.Context) []agent.Usage
	// Settings, when set, names the agent and model the assistant runs on.
	Settings func(ctx context.Context) (Settings, error)
	// Guide, when set, rates the offered models (ADR-031).
	Guide ModelGuide
	// Blockers, when set, describe a blocked run in full (ADR-032): what
	// failed, the agents' last messages, and the recoveries tried.
	Blockers BlockerReader
	// Packages, when set, reads the system packages a lead asked for, so a
	// run that waits for them is described as that (packages.go).
	Packages PackageRequestReader
	// Documents, when set, lists the files attached to the project.
	Documents DocumentLister
	// TestAccounts, when set, lists the project's test logins.
	TestAccounts TestAccountLister
	// Say, when set, reads Mayka's own words in a project's say (ADR-041),
	// or a workspace's.
	Say func(scope string) Say
	// Groups, when set, names a project's workspace and reads its level;
	// Notes, when set, reads a workspace's notes, which its projects' chats
	// read too (W3).
	Groups GroupReader
	Notes  func(scope string) string
	// Overview, when set, reads what a project does and offers other apps.
	Overview func(scope string) string
	// Doing, when set, says what a project's own chats are busy with, for
	// Mayka's own chat (Service.DoingOf).
	Doing func(scope string) string
	// Facts, when set, says what a project still lacks to run, as plain
	// facts (Watcher.Facts, ADR-041).
	Facts func(ctx context.Context, scope string) []string
	// BuildsOn, when set, reads what each of a project's work orders builds
	// on, by work order ID, each entry an ID or a title (TECH_TREE_PLAN.md).
	BuildsOn func(ctx context.Context, projectID string) (map[string][]string, error)
	Now      func() time.Time
}

// buildsOn answers what each work order builds on, as IDs of the project's
// work orders; nil when it cannot be read.
func (describer StateDescriber) buildsOn(ctx context.Context, projectID string, features []feature.Feature) map[string][]string {
	if describer.BuildsOn == nil {
		return nil
	}
	stored, err := describer.BuildsOn(ctx, projectID)
	if err != nil {
		return nil
	}
	byID, byTitle := map[string]bool{}, map[string]string{}
	for _, item := range features {
		byID[item.ID] = true
		title := strings.ToLower(strings.TrimSpace(item.Title))
		if _, taken := byTitle[title]; !taken {
			byTitle[title] = item.ID
		}
	}
	resolved := map[string][]string{}
	for id, entries := range stored {
		for _, entry := range entries {
			target := entry
			if !byID[target] {
				target = byTitle[strings.ToLower(strings.TrimSpace(entry))]
			}
			if target != "" && target != id && !slices.Contains(resolved[id], target) {
				resolved[id] = append(resolved[id], target)
			}
		}
	}
	return resolved
}

// maxWorkOrders bounds the work orders listed for a project.
const maxWorkOrders = 40

// Describe describes a scope's state for a turn in ctx's chat (InChat).
// Mayka's own chat reaches every project, so there each project's line
// carries its unfinished work, and the project the user is looking at
// (Viewing) is described in full (MAYKA_EVERYWHERE_PLAN.md, E-D2).
func (describer StateDescriber) Describe(ctx context.Context, scope string) (string, error) {
	var builder strings.Builder
	agents, err := describer.Agents.List(ctx)
	if err != nil {
		return "", err
	}
	describer.writeAgents(ctx, &builder, agents)
	projects, err := describer.Projects.List(ctx)
	if err != nil {
		return "", err
	}
	if inProject(scope) {
		current, err := describer.Projects.GetByID(ctx, scope)
		if err != nil {
			return "", err
		}
		describer.writeProject(ctx, &builder, current, "This project", maxWorkOrders)
		describer.writeOwnGroup(&builder, ctx, current)
	}
	if IsGroup(scope) {
		describer.writeGroupSay(&builder, ctx, scope)
		describer.writeMembers(&builder, ctx, scope, projects)
	}
	chat, _ := ctx.Value(chatKey{}).(string)
	own, viewing := isOwnChat(scope, chat), ""
	if own && viewingIn(ctx) != "" {
		if viewed, err := describer.Projects.GetByID(ctx, viewingIn(ctx)); err == nil {
			viewing = viewed.ID
			describer.writeProject(ctx, &builder, viewed, viewedHeading, maxWorkOrders)
			describer.writeDoing(&builder, viewed.ID)
		}
	}
	builder.WriteString("\n## Projects\n")
	if own {
		builder.WriteString("Every project, with its work that is not finished; you act in any of them, naming it in project_id.\n")
	}
	if inProject(scope) {
		builder.WriteString("Other projects, to read from and reuse; you act only in this one.\n")
	} else if IsGroup(scope) {
		builder.WriteString("Projects outside this workspace, to read from and reuse; you act only in the workspace's.\n")
	}
	workspaces := map[string]string{}
	for _, other := range projects {
		if other.ID == scope || other.ID == viewing || (IsGroup(scope) && other.GroupID == scope) {
			continue
		}
		statement := ""
		if overview := describer.overviewOf(other.ID); overview != "" {
			statement = " — " + overview
		} else if describer.Visions != nil {
			if stored, err := describer.Visions.Get(ctx, other.ID); err == nil {
				statement = " — " + firstLine(stored.Plan.Statement)
			}
		}
		// Which workspace each is in, for moving projects between them
		// (WORKSPACE_ACTIONS_PLAN.md).
		in := ""
		if other.GroupID != "" {
			in = describer.workspaceName(ctx, workspaces, other.GroupID)
		}
		builder.WriteString(fmt.Sprintf("- %s (%s)%s%s\n", other.Name, other.ID, in, statement))
		if own {
			describer.writeDoing(&builder, other.ID)
			describer.writeUnfinished(ctx, &builder, other.ID)
		}
	}
	if lister, ok := describer.Groups.(groupLister); ok && !IsGroup(scope) {
		// Every workspace, with its ID, empty ones too, for the workspace
		// cards (WORKSPACE_ACTIONS_PLAN.md).
		if listed, err := lister.ListGroups(ctx); err == nil && len(listed) > 0 {
			builder.WriteString("\n## Workspaces\n")
			for _, each := range listed {
				builder.WriteString(fmt.Sprintf("- %s (%s)\n", each.Name, each.ID))
			}
		}
	}
	return strings.TrimSpace(builder.String()), nil
}

// writeDoing adds what a project's own chats are busy with: work that is on
// its way and is no work order yet.
func (describer StateDescriber) writeDoing(builder *strings.Builder, projectID string) {
	if describer.Doing == nil {
		return
	}
	if doing := describer.Doing(projectID); doing != "" {
		builder.WriteString("  - now: " + doing + "\n")
	}
}

// overviewOf is a project's overview, if one is kept.
func (describer StateDescriber) overviewOf(id string) string {
	if describer.Overview == nil {
		return ""
	}
	return describer.Overview(id)
}

// workspaceName is how a project's line names its workspace, read once per
// description.
func (describer StateDescriber) workspaceName(ctx context.Context, read map[string]string, id string) string {
	if name, ok := read[id]; ok {
		return name
	}
	name := " [in workspace " + id + "]"
	if describer.Groups != nil {
		if stored, err := describer.Groups.GetGroup(ctx, id); err == nil {
			name = fmt.Sprintf(" [in workspace %s (%s)]", stored.Name, id)
		}
	}
	read[id] = name
	return name
}

func (describer StateDescriber) writeAgents(ctx context.Context, builder *strings.Builder, agents []agent.Agent) {
	builder.WriteString("## Agents and models\n")
	if len(agents) == 0 {
		builder.WriteString("- none: the user has not added an agent yet, so no work can start. Tell the user to add " +
			"one on the Agents page; propose no work until then.\n")
		return
	}
	var models []ModelChoice
	if describer.Models != nil {
		models = describer.Models(ctx)
	}
	var usage []agent.Usage
	if describer.Usage != nil {
		usage = describer.Usage(ctx)
	}
	now := time.Now()
	if describer.Now != nil {
		now = describer.Now()
	}
	providers := map[project.AgentProvider]bool{}
	for _, candidate := range agents {
		providers[candidate.Provider] = true
		offered := make([]string, 0)
		for _, model := range models {
			if model.Provider == candidate.Provider {
				offered = append(offered, model.ID+" ("+model.Display+")")
			}
		}
		list := strings.Join(offered, ", ")
		if list == "" {
			list = "not known yet"
		}
		builder.WriteString(fmt.Sprintf("- agent %s (%s, %s): %s; models: %s\n",
			candidate.ID, candidate.Name, candidate.Provider, usageNote(candidate.ID, usage, now), list))
	}
	if len(providers) > 1 {
		builder.WriteString("Agents of more than one provider are connected: give each full work order a lead and a " +
			"reviewer of different providers.\n")
	}
	describer.writeModelGuide(ctx, builder, models)
	if describer.Settings != nil {
		if settings, err := describer.Settings(ctx); err == nil {
			if settings.Agent != "" {
				builder.WriteString(fmt.Sprintf("You, Mayka, run on agent %s with %s; your turns use its usage too.\n",
					settings.Agent, settings.Model))
			}
		}
	}
	builder.WriteString(fmt.Sprintf("You decide how many work orders run at once, from the agents' usage left; "+
		"Commitarium's safety cap is %d implementing or reviewing in a project, and a start beyond it waits for a slot.\n",
		SafetyCap))
}

// usageNote says what is known of an agent's usage: not connected, at its
// limit, or how much is left and when its limits reset.
func usageNote(agentID string, usage []agent.Usage, now time.Time) string {
	if usage == nil {
		return "usage unknown"
	}
	index := slices.IndexFunc(usage, func(reported agent.Usage) bool { return reported.Agent == agentID })
	if index < 0 {
		return "not connected right now (its worker does not answer), do not choose it"
	}
	reported := usage[index]
	if limited, until := reported.LimitedUntil(now); limited {
		if until != nil {
			return "at its usage limit until " + until.UTC().Format(usageTime) + ", do not choose it"
		}
		return "at its usage limit, do not choose it"
	}
	if reported.ObservedAt == nil || len(reported.Windows) == 0 {
		return "usage not reported yet (it has not worked since it started)"
	}
	windows := make([]string, 0, len(reported.Windows))
	for _, window := range reported.Windows {
		text := window.Name
		if window.UsedPercent != nil {
			text += fmt.Sprintf(" %.0f%% used", *window.UsedPercent)
		}
		if window.ResetsAt != nil {
			text += ", resets " + window.ResetsAt.UTC().Format(usageTime)
		}
		windows = append(windows, text)
	}
	note := strings.Join(windows, "; ")
	if left, known := reported.Remaining(now); known {
		note = fmt.Sprintf("%.0f%% left (%s)", left, note)
	}
	return "usage " + note + ", as of " + reported.ObservedAt.UTC().Format(usageTime)
}

const usageTime = "Jan 2 15:04 UTC"

// maxGroupNotes bounds the workspace's notes a project's chat reads.
const maxGroupNotes = 4000

// writeGroupSay states a workspace's own say: her words on how the user
// likes her to work, which all its projects read.
func (describer StateDescriber) writeGroupSay(builder *strings.Builder, _ context.Context, scope string) {
	builder.WriteString("\n## This workspace's say\n")
	words := ""
	if describer.Say != nil {
		words = describer.Say(scope).Words
	}
	if words == "" {
		builder.WriteString("You have noted nothing yet on how the user likes you to work in this workspace.")
	} else {
		builder.WriteString("How the user likes you to work in this workspace, in your words, which its projects read too: " + words)
	}
	builder.WriteString("\n")
}

// writeOwnGroup tells a project's chat of the workspace it is in: its name
// and its notes, so a UI's chat knows what the API's workspace settled
// (ONE_MAYKA_PLAN.md, Decision 3). Bounded, as the notes are the
// workspace's chats' to keep.
func (describer StateDescriber) writeOwnGroup(builder *strings.Builder, ctx context.Context, current project.Project) {
	if current.GroupID == "" {
		return
	}
	name := current.GroupID
	if describer.Groups != nil {
		if stored, err := describer.Groups.GetGroup(ctx, current.GroupID); err == nil {
			name = stored.Name + " (" + stored.ID + ")"
		}
	}
	builder.WriteString("\n## Its workspace: " + name + "\n")
	builder.WriteString("This project is in a workspace with chats of its own; you act here only in this project.\n")
	if describer.Notes == nil {
		return
	}
	notes := strings.TrimSpace(describer.Notes(current.GroupID))
	if notes == "" {
		return
	}
	if len(notes) > maxGroupNotes {
		notes = strings.ToValidUTF8(notes[:maxGroupNotes], "") + " …(cut)"
	}
	builder.WriteString("The workspace's notes, kept in its chats (read them; they are not yours to change here):\n" + notes + "\n")
}

// maxMembersInFull bounds the projects a workspace's chat sees in full;
// the rest are named only.
const maxMembersInFull = 8

// writeMembers describes a workspace's projects, each in full as a
// project's chat sees its own (ONE_MAYKA_PLAN.md, Decision 3), with fewer
// work orders each the more there are.
func (describer StateDescriber) writeMembers(builder *strings.Builder, ctx context.Context, scope string, projects []project.Project) {
	members := make([]project.Project, 0)
	for _, candidate := range projects {
		if candidate.GroupID == scope {
			members = append(members, candidate)
		}
	}
	builder.WriteString("\n## This workspace's projects\n")
	if len(members) == 0 {
		builder.WriteString("None yet: the user moves projects in from the sidebar or a project's settings, " +
			"or you create one here.\n")
		return
	}
	builder.WriteString("Every action on one of them names it in project_id.\n")
	limit := max(maxWorkOrders/len(members), 10)
	for index, member := range members {
		if index == maxMembersInFull {
			builder.WriteString("\nMore projects in this workspace, not described here:\n")
		}
		if index >= maxMembersInFull {
			builder.WriteString(fmt.Sprintf("- %s (%s)\n", member.Name, member.ID))
			continue
		}
		describer.writeProject(ctx, builder, member, "Project", limit)
	}
}

// writeProject describes a project in full under heading, listing at most
// limit work orders.
func (describer StateDescriber) writeProject(ctx context.Context, builder *strings.Builder, current project.Project,
	heading string, limit int) {
	builder.WriteString(fmt.Sprintf("\n## %s: %s (%s)\n", heading, current.Name, current.ID))
	builder.WriteString(fmt.Sprintf("Defaults: merge %s; autonomy %s.\n",
		current.MergePolicy, current.AutonomyPolicy))
	// Her say (ADR-044): her own words on how the user likes her to work
	// here; in a workspace, its words hold too.
	builder.WriteString("Your say here, how the user likes you to work:")
	if describer.Say != nil {
		if say := describer.Say(current.ID); say.Words != "" {
			builder.WriteString(" " + say.Words)
		} else {
			builder.WriteString(" nothing noted yet.")
		}
		if current.GroupID != "" {
			if say := describer.Say(current.GroupID); say.Words != "" {
				builder.WriteString(" The workspace's words, which hold here where this project's say is silent: " + say.Words)
			}
		}
	}
	builder.WriteString("\n")
	if describer.Overview != nil {
		// Only a project's own chat keeps its overview.
		own := heading == "This project"
		switch overview := describer.overviewOf(current.ID); {
		case overview != "" && own:
			builder.WriteString("Overview, what it does and offers other apps (yours to keep current): " + overview + "\n")
		case overview != "":
			builder.WriteString("Overview, what it does and offers other apps: " + overview + "\n")
		case own:
			builder.WriteString("Overview: none yet.\n")
		}
	}
	if current.ForgejoRepository != nil {
		if overview, err := describer.Projects.GetRepositoryOverview(ctx, current.ID); err == nil {
			builder.WriteString(fmt.Sprintf("Repository default branch %s at %s.\n", overview.DefaultBranch, overview.Head.CommitID))
		}
	}
	if describer.Toolchains != nil {
		if manifest, err := describer.Toolchains.Get(ctx, current.ID); err == nil && manifest.Status == toolchain.StatusConfigured {
			tools := make([]string, 0, len(manifest.Tools))
			for tool, version := range manifest.Tools {
				tools = append(tools, tool+" "+version)
			}
			sort.Strings(tools)
			builder.WriteString("Stack: " + strings.Join(tools, ", ") + ".\n")
		} else if err == nil {
			presets := make([]string, 0)
			for _, preset := range toolchain.Presets() {
				presets = append(presets, preset.ID+" ("+preset.DisplayName+")")
			}
			builder.WriteString("Stack: not set up yet. Runtime presets a plan's stack may name: " + strings.Join(presets, ", ") + ".\n")
		}
	}

	if describer.Documents != nil {
		if attached, err := describer.Documents.List(ctx, current.ID); err == nil && len(attached) > 0 {
			builder.WriteString("Documents the user attached, in " + documents.Dir + "/ of your working directory and of " +
				"every helper's and agent's checkout (not committed; name the ones a helper or a work order needs by path):\n")
			for _, document := range attached {
				builder.WriteString(fmt.Sprintf("- %s (%d KB)\n", document.Name, (document.Size+1023)/1024))
			}
		}
	}

	if describer.TestAccounts != nil {
		if accounts, err := describer.TestAccounts.List(ctx, current.ID); err == nil {
			writeTestAccounts(builder, accounts)
		}
	}

	var features []feature.Feature
	if describer.Features != nil {
		features, _ = describer.Features.List(ctx, current.ID)
	}
	byID := map[string]feature.Feature{}
	for _, item := range features {
		byID[item.ID] = item
	}
	linked := map[string]bool{}
	if describer.Visions != nil {
		stored, err := describer.Visions.Get(ctx, current.ID)
		switch {
		case errors.Is(err, vision.ErrNotFound):
			builder.WriteString("\nVision: none written yet.\n")
		case err == nil:
			builder.WriteString("\n### Vision\n" + stored.Plan.Statement + "\n")
			for _, priority := range stored.Plan.Priorities {
				writeVisionItems(builder, priority.Items, fmt.Sprintf("P%d", priority.Level), "", byID)
				collectLinked(priority.Items, linked)
			}
		}
	}
	if keeper, ok := describer.Visions.(PlanKeeper); ok {
		if kept, err := keeper.Kept(ctx, current.ID); err == nil {
			vision.MarkStale(kept.Plans, feature.LastMerged(features))
			writeKept(builder, kept)
		}
	}

	if describer.Facts != nil {
		if facts := describer.Facts(ctx, current.ID); len(facts) > 0 {
			builder.WriteString("\n### What the project lacks to run\n- " + strings.Join(facts, "\n- ") + "\n")
		}
	}

	builds := describer.buildsOn(ctx, current.ID, features)
	builder.WriteString("\n### Work orders (newest first)\n")
	sort.Slice(features, func(i, j int) bool { return features[i].UpdatedAt.After(features[j].UpdatedAt) })
	listed := 0
	for _, item := range features {
		if item.Background && !item.PreviewCheck {
			continue
		}
		if listed == limit {
			builder.WriteString("- …and older ones.\n")
			break
		}
		listed++
		kind := "work order"
		if item.Kind == feature.KindSession {
			kind = "session"
		}
		outside := ""
		if item.PreviewCheck {
			outside = " — sets the app's preview up; merges once Commitarium's preview check passes"
		} else if !linked[item.ID] {
			outside = " — outside the vision"
		}
		on := ""
		if entries := builds[item.ID]; len(entries) > 0 {
			on = ", builds on " + strings.Join(entries, ", ")
		}
		builder.WriteString(fmt.Sprintf("- %s %q (%s, %s): %s, steps %s, %s%s%s%s\n",
			kind, item.Title, item.ID, creatorNote(item), item.State, stepsName(item.Steps),
			agentsNote(item), on, outside, describer.runNote(ctx, item)))
	}
	if listed == 0 {
		builder.WriteString("- none yet\n")
	}
	if builds != nil && len(builds) == 0 && listed > 2 {
		builder.WriteString("None of these work orders records what it builds on, so the Work graph draws them all side by side. " +
			"Work made before that was kept has none; if some of it really needed other work, link_work_orders fills it in.\n")
	}
}

// writeTestAccounts names the project's test logins without their
// passwords, which never reach the chat.
func writeTestAccounts(builder *strings.Builder, accounts []testaccounts.Summary) {
	if len(accounts) == 0 {
		builder.WriteString("Test accounts: none (the user adds them in Settings → Test accounts).\n")
		return
	}
	builder.WriteString("Test accounts, logins for the app's preview only, which reads them from the file named by " +
		"COMMITARIUM_TEST_ACCOUNTS (whether the app seeds them yet shows in its code); passwords stay in Settings:\n")
	for _, account := range accounts {
		line := fmt.Sprintf("- %s: %s", account.Label, account.Username)
		if account.Role != "" {
			line += ", role " + account.Role
		}
		if account.Note != "" {
			line += " — " + clip(account.Note, 200)
		}
		builder.WriteString(line + "\n")
	}
}

// creatorNote says whose a work order is (ADR-027): the assistant acts on
// its own only on its own.
func creatorNote(item feature.Feature) string {
	if item.CreatedBy == feature.CreatedByAssistant {
		if item.MergePolicy == project.MergePolicyAutoAfterGates {
			return "yours to finish"
		}
		return "yours, its merge waits for the user's word"
	}
	return "the user's"
}

// agentsNote names a work order's agents and models, or says they are not
// chosen yet.
func agentsNote(item feature.Feature) string {
	if item.AgentProviders.IsZero() || item.AgentModels.Lead == "" {
		return "agents not chosen yet"
	}
	if item.Steps.SkipReviewer {
		return fmt.Sprintf("lead %s on %s", item.AgentProviders.LeadAgent, item.AgentModels.Lead)
	}
	return fmt.Sprintf("lead %s on %s, reviewer %s on %s",
		item.AgentProviders.LeadAgent, item.AgentModels.Lead,
		item.AgentProviders.ReviewerAgent, item.AgentModels.Reviewer)
}

// What the state shows of the plans a project keeps: every plan in a few
// lines, and the written document of those not built, the newest first,
// while they fit.
const (
	maxPlanDocumentShown  = 8 * 1024
	maxPlanDocumentsShown = 16 * 1024
	maxResearchShown      = 10
)

// writeKept describes the plans the project keeps, apart from its vision,
// and the research done in it. A plan that is not built is not part of the
// vision: only building it adds its slices there.
func writeKept(builder *strings.Builder, kept vision.Kept) {
	if len(kept.Plans) > 0 {
		builder.WriteString("\n### Plans\nThe plans you wrote for this project. One that is not built changes nothing " +
			"else here: build_plan with its ID builds it, update_plan with its ID revises it.\n")
	}
	day := func(at time.Time) string { return at.UTC().Format(time.DateOnly) }
	// The newest plans' documents are shown first, so the list is walked
	// from its end and written in its own order.
	documents, room := map[int]string{}, maxPlanDocumentsShown
	for index := len(kept.Plans) - 1; index >= 0; index-- {
		plan := kept.Plans[index]
		if document := plan.Document; !plan.Built() && document != "" {
			if len(document) > maxPlanDocumentShown {
				document = strings.ToValidUTF8(document[:maxPlanDocumentShown], "") + "\n…(cut)"
			}
			if len(document) <= room {
				documents[index], room = document, room-len(document)
			}
		}
	}
	for index, plan := range kept.Plans {
		status := "not built"
		switch {
		case plan.Built() && plan.BuiltAt != nil:
			status = "built " + day(*plan.BuiltAt)
		case plan.Built():
			status = "built"
		case plan.Stale:
			status = "not built, stale (work has merged since it was written)"
		}
		builder.WriteString(fmt.Sprintf("- %s “%s”: %s", plan.ID, plan.Title, status))
		if !plan.Built() {
			builder.WriteString(fmt.Sprintf("; written %s, last changed %s", day(plan.WrittenAt), day(plan.UpdatedAt)))
		}
		builder.WriteString("\n")
		titles := make([]string, 0, len(plan.Items))
		for _, item := range plan.Items {
			titles = append(titles, item.Title)
		}
		if len(titles) > 0 {
			builder.WriteString("  Slices: " + strings.Join(titles, "; ") + "\n")
		}
		if plan.Built() {
			continue
		}
		if len(plan.Questions) > 0 {
			builder.WriteString("  Open questions: " + strings.Join(plan.Questions, "; ") + "\n")
		}
		if len(plan.Uses) > 0 {
			builder.WriteString("  Uses: " + strings.Join(plan.Uses, "; ") + "\n")
		}
		if document, shown := documents[index]; shown {
			builder.WriteString("  Its written plan, as quoted data:\n" + document + "\n")
		} else {
			builder.WriteString("  Its written plan is left out here to fit.\n")
		}
	}
	if len(kept.Research) == 0 {
		return
	}
	builder.WriteString("\n### Research kept with this project\n")
	for _, note := range kept.Research[max(len(kept.Research)-maxResearchShown, 0):] {
		builder.WriteString("- " + note.Title)
		if len(note.Sources) > 0 {
			builder.WriteString(" (" + strings.Join(note.Sources, ", ") + ")")
		}
		builder.WriteString("\n")
	}
}

func writeVisionItems(builder *strings.Builder, items []featureartifact.VisionItem, prefix, indent string, byID map[string]feature.Feature) {
	for index, item := range items {
		label := fmt.Sprintf("%s.%d", prefix, index+1)
		status := ""
		switch {
		case item.Done:
			status = " [done]"
		case item.FeatureID != "":
			state := "unknown"
			if linked, ok := byID[item.FeatureID]; ok {
				state = string(linked.State)
			}
			status = fmt.Sprintf(" [work order %s: %s]", item.FeatureID, state)
		}
		builder.WriteString(fmt.Sprintf("%s- %s %s (item %s)%s: %s\n",
			indent, label, item.Title, item.ID, status, firstLine(item.Description)))
		writeVisionItems(builder, item.Items, label, indent+"  ", byID)
	}
}

func stepsName(steps project.WorkSteps) string {
	switch {
	case steps.SkipPlan && steps.SkipReviewer:
		return "quick"
	case steps.SkipReviewer:
		return "planned"
	case steps.SkipCodeReview:
		return "reviewed_plan"
	default:
		return "full"
	}
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if line, _, found := strings.Cut(text, "\n"); found {
		text = line
	}
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return text
}

func collectLinked(items []featureartifact.VisionItem, linked map[string]bool) {
	for _, item := range items {
		if item.FeatureID != "" {
			linked[item.FeatureID] = true
		}
		collectLinked(item.Items, linked)
	}
}

// runNote says what an unfinished work order's newest run is doing or
// waiting for, and why.
func (describer StateDescriber) runNote(ctx context.Context, item feature.Feature) string {
	if describer.Runs == nil || item.State.IsTerminal() {
		return ""
	}
	runs, err := describer.Runs.RunsForFeature(ctx, item.ID)
	if err != nil {
		return ""
	}
	run, ok := newest(runs)
	if !ok {
		return ""
	}
	note := "; run " + string(run.Status)
	if run.WaitKind != "" && run.Status == execution.RunStatusWaitingForUser {
		note += " (" + string(run.WaitKind) + ")"
	}
	if reason := strings.TrimSpace(run.Reason); reason != "" && run.Status != execution.RunStatusRunning {
		if len(reason) > 600 {
			reason = reason[:600] + "…"
		}
		note += ": " + strings.ReplaceAll(reason, "\n", " ")
	}
	if run.Status == execution.RunStatusWaitingForUser && run.WaitKind == execution.RunWaitKindBlocker {
		if asked := describer.packageNote(ctx, item.ProjectID, run); asked != "" {
			// What it waits for is an answer, not a failure to recover.
			note += asked
		} else {
			note += describer.blockerNote(ctx, run.ID)
		}
	}
	if run.Status == execution.RunStatusWaitingForUser && run.WaitKind == execution.RunWaitKindRoundCap {
		note += describer.roundCapNote(ctx, runs, run.ID)
	}
	return note
}

// roundCapNote describes a run at its round limit for the assistant, who
// handles it first: the agents' last messages, where the open point is, and
// whether it already handled a round limit of the work order.
func (describer StateDescriber) roundCapNote(ctx context.Context, runs []execution.Run, runID string) string {
	if describer.Blockers == nil {
		return ""
	}
	var builder strings.Builder
	if messages, err := describer.Blockers.LatestAgentMessages(ctx, runID, 4); err == nil && len(messages) > 0 {
		builder.WriteString("\n    The agents' last messages:")
		for _, message := range messages {
			builder.WriteString("\n    - " + message.Role + ": " + clip(message.Text, 1200))
		}
	}
	for _, earlier := range runs {
		if recoveries, err := describer.Blockers.RunRecoveries(ctx, earlier.ID); err == nil && execution.RoundCapHandled(recoveries) {
			builder.WriteString("\n    You already handled a round limit of this work order: this one is the user's.")
			break
		}
	}
	return builder.String()
}

// BlockerReader reads what blocked a run and what was tried (ADR-032).
type BlockerReader interface {
	RunBlocker(ctx context.Context, runID string) (execution.Blocker, bool, error)
	RunRecoveries(ctx context.Context, runID string) ([]execution.Recovery, error)
	LatestAgentMessages(ctx context.Context, runID string, limit int) ([]execution.AgentMessage, error)
}

// lastTurnReader tells what the agent did in a run's last turn.
type lastTurnReader interface {
	LastTurn(ctx context.Context, runID string) (execution.TurnSummary, bool, error)
}

// blockerNote describes a blocked run in full for recovery: the blocker's
// kind, check, fingerprint, and detail, the agents' last three messages, and
// the recoveries tried, marking those on the same failure.
func (describer StateDescriber) blockerNote(ctx context.Context, runID string) string {
	if describer.Blockers == nil {
		return ""
	}
	blocker, found, err := describer.Blockers.RunBlocker(ctx, runID)
	if err != nil || !found {
		return ""
	}
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("\n    Blocker: kind %s", blocker.Kind))
	if blocker.Check != "" {
		builder.WriteString(", check \"" + blocker.Check + "\"")
	}
	builder.WriteString(", fingerprint " + blocker.Fingerprint + "\n    Detail: " + clip(blocker.Detail, 2048))
	if turns, ok := describer.Blockers.(lastTurnReader); ok {
		if turn, found, err := turns.LastTurn(ctx, runID); err == nil && found {
			builder.WriteString(fmt.Sprintf("\n    The %s's last turn: %s, %d steps (commands, edits, or notes)",
				turn.Role, turn.Duration.Round(time.Second), turn.Steps))
			if turn.HasTokens {
				builder.WriteString(fmt.Sprintf(", %d tokens written", turn.OutputTokens))
			}
		}
	}
	if messages, err := describer.Blockers.LatestAgentMessages(ctx, runID, 3); err == nil && len(messages) > 0 {
		builder.WriteString("\n    The agents' last messages:")
		for _, message := range messages {
			builder.WriteString("\n    - " + message.Role + ": " + clip(message.Text, 600))
		}
	}
	if recoveries, err := describer.Blockers.RunRecoveries(ctx, runID); err == nil && len(recoveries) > 0 {
		builder.WriteString("\n    Recoveries tried:")
		for _, recovery := range recoveries {
			who := "the user"
			switch {
			case recovery.How == execution.RecoverySelfCorrection:
				who = "Commitarium"
			case recovery.FromAssistant:
				who = "you"
			}
			line := "\n    - " + string(recovery.How) + " by " + who
			if recovery.Fingerprint == blocker.Fingerprint {
				line += " (on this same failure)"
			}
			if recovery.Guidance != "" {
				line += ": " + clip(recovery.Guidance, 300)
			}
			builder.WriteString(line)
		}
	}
	return builder.String()
}

// clip shortens text to one line of at most limit bytes.
func clip(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > limit {
		return text[:limit] + "…"
	}
	return text
}

// writeModelGuide rates each offered model by the model guide (ADR-031), with
// the efforts it accepts, so the assistant chooses by tier.
func (describer StateDescriber) writeModelGuide(ctx context.Context, builder *strings.Builder, models []ModelChoice) {
	if describer.Guide == nil || len(models) == 0 {
		return
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	entries, err := describer.Guide.Entries(ctx, ids)
	if err != nil {
		return
	}
	byID := make(map[string]modelguide.Entry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	builder.WriteString(fmt.Sprintf("Model guide (as of %s), for the models above:\n", describer.Guide.AsOf()))
	seen := map[string]bool{}
	for _, model := range models {
		if seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		entry := byID[model.ID]
		tier := string(entry.Tier)
		switch {
		case entry.Source == modelguide.SourceUnrated:
			tier = "unrated (needs approval)"
		case entry.Source == modelguide.SourceUser:
			tier += " (the user's rating)"
		}
		line := fmt.Sprintf("- %s: %s", model.ID, tier)
		if entry.Note != "" {
			line += "; " + entry.Note
		}
		if len(model.Efforts) > 0 {
			line += "; efforts: " + strings.Join(model.Efforts, ", ")
		}
		builder.WriteString(line + "\n")
	}
}
