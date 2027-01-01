// Package conversations is the assistant (see ASSISTANT_PLAN.md): chats at
// the top level and in each project (ADR-038, chats.go), in which the
// assistant answers, proposes actions the user approves one by one, and keeps
// notes for itself. Underneath, provider sessions are disposable: a long one is
// replaced by a fresh one that starts from the project's state, the recent
// conversation, and the notes.
package conversations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/agent"
	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/group"
	"github.com/EinarLogiOskars/commitarium/internal/modelguide"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/serveractions"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

var (
	ErrUnavailable = errors.New("the assistant is unavailable")
	ErrNotFound    = errors.New("no such assistant conversation or action")
	ErrBusy        = errors.New("the assistant is still answering")
	ErrInvalid     = errors.New("invalid assistant request")
	ErrNotPending  = errors.New("the action is no longer waiting for approval")
	// ErrNothingToRetry is a retry with no failed turn to run again.
	ErrNothingToRetry = errors.New("the assistant has no failed turn to retry")
	// ErrNoAgents and ErrNotSetUp say, in the user's words, why the assistant
	// cannot answer yet (ADR-027).
	ErrNoAgents = errors.New("Mayka needs an AI account to work with. Add one on the Agents page, then come back here")
	ErrNotSetUp = errors.New("Mayka is not set up yet. Choose which of your agents she works with in her settings")
	// ErrProjectHasCode is a launch's stack setup refused because the
	// repository already has code: there is nothing to scaffold.
	ErrProjectHasCode = errors.New("the repository already has code")
)

// TopLevel is the scope of the Commitarium-wide conversation; a project's
// conversation is scoped by its ID, and so is a workspace's (a group's,
// grp_…; ONE_MAYKA_PLAN.md, Decision 3).
const TopLevel = "commitarium"

// IsGroup reports whether a scope is a workspace's chats.
func IsGroup(scope string) bool {
	return strings.HasPrefix(scope, group.IDPrefix) && scopePattern.MatchString(scope)
}

// InGroup says how a workspace's chat carries an action (ONE_MAYKA_PLAN.md,
// Decision 3): whether it may at all, and whether it must name one of the
// workspace's projects in project_id, which it then acts on exactly as that
// project's own chat would. Research, answers and changes for its helpers,
// a plain delegate (its files are the workspace's), new apps and projects
// (made inside the workspace) and the server's cards need none; set_say
// names one only to set that project's say rather than the workspace's. A
// plan is written for the project it names (ADR-043); a goal stays with
// each project, in its own chats.
func InGroup(action featureartifact.AssistantAction) (may, needsProject bool) {
	switch action.Type {
	case featureartifact.AssistantStartAutopilot, featureartifact.AssistantDropGoalItem,
		// Workspaces do not nest.
		featureartifact.AssistantCreateWorkspace:
		return false, false
	case featureartifact.AssistantMoveProject, featureartifact.AssistantDeleteWorkspace:
		// They name their projects and workspace themselves
		// (WorkspaceScope).
		return true, false
	case featureartifact.AssistantResearch, featureartifact.AssistantAnswerHelper, featureartifact.AssistantRevise,
		featureartifact.AssistantCreateApp, featureartifact.AssistantPlanProject,
		// It names a card of the chat, whatever project that card acts on.
		featureartifact.AssistantWithdrawCard:
		return true, false
	case featureartifact.AssistantDelegate:
		// A helper that tests an app tests one project's.
		return true, action.TestApp
	case featureartifact.AssistantSetSay:
		// Naming a project sets that project's say; naming none, the
		// workspace's, which its projects without their own follow (W3).
		return true, action.ProjectID != ""
	}
	if featureartifact.AnyChat(action.Type) {
		return true, false
	}
	return true, true
}

// Across reports whether a chat acts across projects, each action naming
// its own in project_id: a workspace's chats over its projects, and Mayka's
// own chat over every project (MAYKA_EVERYWHERE_PLAN.md, E-D1). The loose
// chats at the top level do not: each becomes a project.
func Across(scope, chat string) bool {
	return IsGroup(scope) || isOwnChat(scope, chat)
}

// isOwnChat reports whether a chat is Mayka's own (OwnChat).
func isOwnChat(scope, chat string) bool {
	return scope == TopLevel && chat == OwnChat
}

// Carries says how a chat that acts across projects carries an action: a
// workspace's as InGroup says, and Mayka's own chat the same way but for
// what the top level differs in. It makes workspaces, and has no say of its
// own, so set_say there always names a project.
func Carries(scope string, action featureartifact.AssistantAction) (may, needsProject bool) {
	if !IsGroup(scope) {
		switch action.Type {
		case featureartifact.AssistantCreateWorkspace:
			return true, false
		case featureartifact.AssistantSetSay:
			return true, true
		}
	}
	return InGroup(action)
}

// inProject reports whether a scope is one project's chats: neither the top
// level nor a workspace's, which have no project's work of their own.
func inProject(scope string) bool {
	return strings.HasPrefix(scope, "prj_") && scopePattern.MatchString(scope)
}

// Settings are the assistant's app-wide choices: its agent and model, and the
// models it must ask before using (ASSISTANT_PLAN.md decision 14).
//
// With a model guide (ADR-031), AskBefore lists the models the guide says
// need approval; the families the user stored before are migrated into the
// guide's overrides once, and AskBeforeMigrated records that.
type Settings struct {
	Agent             string   `json:"agent"`
	Model             string   `json:"model"`
	AskBefore         []string `json:"ask_before"`
	AskBeforeMigrated bool     `json:"ask_before_migrated,omitempty"`
	// MaxEffort is the highest reasoning effort the assistant may choose
	// (ADR-031); the user's own choices are not limited.
	MaxEffort string `json:"max_effort"`
	// MaxRunning was the user's ceiling on work orders at once (ADR-036,
	// revised): the assistant now decides from usage under the fixed
	// SafetyCap. Older settings and apps may still send it; it is accepted,
	// ignored, and dropped on the next save.
	MaxRunning int `json:"max_running,omitempty"`
	// ManualDeploys turns off deploying new work on its own on a server
	// (deploy_latest.go): its deployed apps then change only when asked.
	ManualDeploys bool `json:"manual_deploys,omitempty"`
	// Voice is "on" when the server speaks and listens itself on a call
	// (its host then fetches and runs the voice service); otherwise calls
	// use the phone's own voice and recognition.
	Voice string `json:"voice,omitempty"`
	// Hearing is the recognition model the server listens with (voice.go);
	// empty is the one that comes with it.
	Hearing string `json:"hearing,omitempty"`
	// VoiceCard asks for the voice service on the server's NVIDIA graphics
	// card, where its host can reach one; without one the processor does
	// the work as before.
	VoiceCard bool `json:"voice_card,omitempty"`
	// VoiceEngine is the experimental voice she speaks with on that card
	// (voice.go's VoiceEngines); empty is Kokoro, her own.
	VoiceEngine string    `json:"voice_engine,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DefaultMaxEffort caps the assistant's efforts until the user chooses.
const DefaultMaxEffort = "high"

// SafetyCap is the most of the assistant's work orders that implement or
// review at once in a project; further starts wait for a slot (ADR-036,
// revised). Below it the assistant judges how much to run from the agents'
// usage left. It is not a user setting.
const SafetyCap = 16

// DefaultAskBefore are the premium model families marked by default.
var DefaultAskBefore = []string{"fable", "astra"}

// RequiresApproval reports whether a model belongs to a family the user must
// approve before the assistant may use it. Without a model guide it is the
// whole check; Service.RequiresApproval asks the guide when there is one.
func (settings Settings) RequiresApproval(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return false
	}
	for _, family := range settings.AskBefore {
		if family = strings.ToLower(strings.TrimSpace(family)); family != "" && strings.Contains(model, family) {
			return true
		}
	}
	return false
}

type Status string

const (
	StatusIdle    Status = "idle"
	StatusRunning Status = "running"
)

type Message struct {
	ID string `json:"id"`
	// Role is "user", "assistant", or "event" (a note from Commitarium, such
	// as an approved action's outcome).
	Role string `json:"role"`
	Text string `json:"text"`
	// Attachments name the scope's documents the user attached to it.
	Attachments []string `json:"attachments,omitempty"`
	// Spoken marks a user's message said aloud on a call (voice.go).
	Spoken bool `json:"spoken,omitempty"`
	// Viewing, only on a message that waits for its turn in Mayka's own
	// chat, is the project the user was looking at when they sent it
	// (viewing.go); it is told to her with that turn and not kept.
	Viewing string `json:"viewing,omitempty"`
	// Outputs name the files a helper made, on the event that hands them
	// back (task.go).
	Outputs []string `json:"outputs,omitempty"`
	// Questions are what an assistant's reply asks the user as cards
	// (questions.go).
	Questions []Question `json:"questions,omitempty"`
	// HangUp ends the call an assistant's reply is heard on, once said: the
	// user asked her to (voice.go).
	HangUp bool `json:"hang_up,omitempty"`
	// Approve are the cards the user said yes to aloud on a call, for the
	// app to approve as a tap would (voice.go).
	Approve []string `json:"approve,omitempty"`
	// Show is the project the picture of the call turns to while an
	// assistant's reply is said, when she chose one, and ShowInside opens
	// it there.
	Show       string    `json:"show,omitempty"`
	ShowInside bool      `json:"show_inside,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

type ActionStatus string

const (
	ActionProposed  ActionStatus = "proposed"
	ActionApplied   ActionStatus = "applied"
	ActionDismissed ActionStatus = "dismissed"
	ActionFailed    ActionStatus = "failed"
	// ActionApplying is a server card the host is applying, or will once it
	// runs (server_actions.go): nobody else applies it meanwhile.
	ActionApplying ActionStatus = "applying"
)

// Action is one proposed action, shown as a card the user approves.
type Action struct {
	ID        string `json:"id"`
	MessageID string `json:"message_id"`
	featureartifact.AssistantAction
	Status ActionStatus `json:"status"`
	// Premium names the models in it that need explicit approval.
	Premium []string `json:"premium,omitempty"`
	Result  string   `json:"result,omitempty"`
	// StartFailed says why what follows an applied create_app or
	// plan_project failed: its chat moving in, the app's start, or the
	// project's planning. Approving the card again finishes them on the same
	// project (RecordStart).
	StartFailed string `json:"start_failed,omitempty"`
	// AutoTried marks an action autopilot took over, applied or not.
	AutoTried bool `json:"auto_tried,omitempty"`
	// LeftForUser marks an action autopilot left for the user to approve
	// (their work order, Back to Ready, a premium model, a refusal, or too
	// many continues); it clears once the action is applied.
	LeftForUser bool `json:"left_for_user,omitempty"`
	// LeftReason says in plain words why it was left for the user: the
	// hard limit that stopped it, or why it could not be applied.
	LeftReason string `json:"left_reason,omitempty"`
	// Queued marks an action autopilot holds until the work it follows
	// (After) has merged.
	Queued bool `json:"queued,omitempty"`
	// HoldStart marks a work order autopilot creates without starting it,
	// because it follows work that has not merged: it shows as a draft at
	// once, and a queued start action starts it once that work has merged.
	HoldStart bool `json:"hold_start,omitempty"`
	// PlansEarly marks a start autopilot applied before the work it follows
	// (After) merged, once that work was implementing: the work order plans
	// now and implements once that work has merged (ADR-037).
	PlansEarly bool `json:"plans_early,omitempty"`
	// Waits is what a queued action waits for, as autopilot last found it:
	// the work it follows, in its project or another of the workspace's,
	// to merge or to be deployed (after.go).
	Waits *Wait `json:"waits,omitempty"`
	// Settled marks an action that was not needed any more: its work order
	// already got where it leads (stale.go). It counts as applied.
	Settled bool `json:"settled,omitempty"`
	// Withdrawn marks a card Mayka took back herself while it waited
	// (withdraw.go), with her reason in Result. It counts as dismissed, and
	// as the user turning its work down only where she withdrew it on the
	// user's no (OnUsersNo).
	Withdrawn bool `json:"withdrawn,omitempty"`
	OnUsersNo bool `json:"on_users_no,omitempty"`
	// KeepAddress, on a deploy applied without the user's approval by
	// hand, has the host hand it back rather than move or drop an address
	// (server_actions.go).
	KeepAddress bool      `json:"keep_address,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Chat names the chat that holds it, where Service.Action answers it;
	// it is not stored.
	Chat string `json:"chat,omitempty"`
	// scope is the scope of the chat that holds it, for an action a
	// project's look applies from its workspace's chats (autopilotActions).
	scope string
}

// Conversation is what the user sees of a chat, with its project's state.
type Conversation struct {
	Scope string `json:"scope"`
	// Chat and Title name the chat (chats.go).
	Chat     string    `json:"chat"`
	Title    string    `json:"title"`
	Status   Status    `json:"status"`
	Agent    string    `json:"agent"`
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Actions  []Action  `json:"actions"`
	Notes    string    `json:"notes"`
	// Goal is the autopilot goal, the latest one even once it ended.
	Goal *Goal `json:"goal,omitempty"`
	// Say is Mayka's own words on how much she does in the project
	// (ADR-041); its level is the project's assistant mode.
	Say *Say `json:"say,omitempty"`
	// Overview is what the project does and offers other apps, which Mayka
	// keeps and every chat reads (APP_OVERVIEW_PLAN.md).
	Overview string `json:"overview,omitempty"`
	// Queued are the user's messages sent while the assistant answered; they
	// start its next turn.
	Queued []Message `json:"queued,omitempty"`
	// Launch is a new app's launch while it is set up (launch.go).
	Launch    *Launch   `json:"launch,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	// SignIn is set while the last turn waits for its agent's login: the
	// message is kept and sent once the agent works (sign_in.go).
	SignIn *SignInWait `json:"sign_in,omitempty"`
	// Focus is the item the user opened the assistant on (focus.go).
	Focus *Focus `json:"focus,omitempty"`
	// Developer is whether the user's app shows Developer mode, as its last
	// message said: without it, a new app stays self-contained, and only
	// with it may the assistant plan a project (ADR-035).
	Developer bool `json:"developer,omitempty"`
	// Researching names the research still being looked up, so the user sees
	// it running while they carry on; only Get fills it in.
	Researching []string `json:"researching,omitempty"`
	// Helping names the general helpers this chat briefed that are still
	// at work (task.go), so its lines show them working; only Get fills it in.
	Helping []string `json:"helping,omitempty"`
	// HelpersAtWork are those helpers by ID too, so the app shows their files
	// as they are built (together.go); only Get fills it in.
	HelpersAtWork []HelperAtWork `json:"helpers_at_work,omitempty"`
	// TurnStartedAt is when the assistant's current or last turn started,
	// its automatic retries included.
	TurnStartedAt *time.Time `json:"turn_started_at,omitempty"`
	// Activity is what the assistant is doing while it answers; only Get
	// fills it in (activity.go).
	Activity *Activity `json:"activity,omitempty"`
	// Failure is set when the last turn ended without a reply once its
	// automatic retries ran out: the user can retry it (retry.go).
	Failure *TurnFailure `json:"failure,omitempty"`
}

type record struct {
	Conversation
	ProviderSessionID string `json:"provider_session_id,omitempty"`
	// Session counts provider sessions; SessionTurns counts turns in the
	// current one.
	Session      int               `json:"session"`
	SessionTurns int               `json:"session_turns"`
	Turn         int               `json:"turn"`
	AttemptID    string            `json:"attempt_id,omitempty"`
	SessionAgent string            `json:"session_agent,omitempty"`
	SessionModel string            `json:"session_model,omitempty"`
	Keys         map[string]string `json:"keys,omitempty"`
	// LastTurn is the prompt the last turn started on, kept to start it
	// again when its agent's login failed (sign_in.go).
	LastTurn *turnInput `json:"last_turn,omitempty"`
	// Watched is the project's work as last seen, by work order, and
	// PendingEvents what the assistant has yet to hear (events.go).
	Watched       map[string]string `json:"watched,omitempty"`
	PendingEvents []string          `json:"pending_events,omitempty"`
	// AutoContinues counts the blocked work orders autopilot continued, by
	// work order; past maxAutoContinues the next one waits for the user.
	AutoContinues map[string]int `json:"auto_continues,omitempty"`
	// Refusals counts autopilot's refused actions since one last applied;
	// past maxRefusals they no longer wake the assistant.
	Refusals int `json:"refusals,omitempty"`
	// BuildEverythingSince is when the user last handed Mayka a goal
	// (ADR-044; the name is from when her say had a level): cards the user
	// dismissed before it no longer stand (idle.go), since handing her the
	// work hands back what they held back.
	BuildEverythingSince *time.Time `json:"builds_since,omitempty"`
	// IdleLook is what the idle look last told the assistant, as a
	// fingerprint, so it tells the same once (idle.go).
	IdleLook string `json:"idle_look,omitempty"`
	// PreviewFailedAt is when the app's preview last failed to start, as the
	// desktop reported it; a preview work order merged since fixes it.
	PreviewFailedAt *time.Time `json:"preview_failed_at,omitempty"`
	// Helpers are the helper sessions the assistant started (helpers.go).
	Helpers []Helper `json:"helpers,omitempty"`
	// Retry is the current turn's automatic retry, while one is due or
	// running (retry.go).
	Retry *turnRetry `json:"retry,omitempty"`
	// Acted is what the running turn did with her tool (act.go).
	Acted *actedTurn `json:"acted,omitempty"`
	// StateSeen is the state as the provider session last saw it, whole,
	// for the next turn to show only what changed; StatePending is what the
	// running turn shows, seen once it completes (state_changes.go).
	StateSeen    *stateSeen `json:"state_seen,omitempty"`
	StatePending *stateSeen `json:"state_pending,omitempty"`
	// Handover is the chat's note for a new session, and Librarian the
	// librarian's read in progress (librarian.go).
	Handover  *Handover     `json:"handover,omitempty"`
	Librarian *librarianRun `json:"librarian,omitempty"`
	// Archived, CreatedAt, and UsedAt are the chat's place in the scope's
	// list (chats.go).
	Archived  bool      `json:"-"`
	CreatedAt time.Time `json:"-"`
	UsedAt    time.Time `json:"-"`
	// TitleBy says who named the chat (chats.go).
	TitleBy string `json:"-"`
	// base is the project's state as read, so a write keeps what other chats
	// changed meanwhile; elsewhere the other chats' actions, when loaded.
	// groupHelpers are the helpers its workspace's chats started for the
	// project, when loaded (readProject); never written back.
	base sharedState
	// approving reports whether the user's approval of one of the chat's
	// cards runs this moment (approving.go); nil where nothing can.
	approving func(actionID string) bool
	elsewhere []Action
	// eventsAbout are the projects the events a turn is about to hear are
	// about, in Mayka's own chat (hearEvents).
	eventsAbout  []string
	groupHelpers []Helper
}

// maxSessionTurns bounds a provider session; the next turn starts fresh.
const maxSessionTurns = 30

// ProjectReader reads projects for the assistant's picture of its scope.
type ProjectReader interface {
	GetByID(context.Context, string) (project.Project, error)
	List(context.Context) ([]project.Project, error)
	GetRepositoryOverview(context.Context, string) (project.RepositoryOverview, error)
}

type AgentLister interface {
	List(context.Context) ([]agent.Agent, error)
}

// GroupReader finds workspaces, whose chats are a scope of their own.
type GroupReader interface {
	GetGroup(ctx context.Context, id string) (group.Group, error)
}

// groupLister lists every workspace, for the workspace cards.
type groupLister interface {
	ListGroups(ctx context.Context) ([]group.Group, error)
}

// Describer gives the assistant a plain-text picture of its scope: the
// project, its vision and work orders, the models it may choose, and the
// other projects.
type Describer interface {
	Describe(ctx context.Context, scope string) (string, error)
}

type Checkouts interface {
	Ensure(ctx context.Context, spec workspace.CheckoutSpec) error
}

// SiblingCheckouts keeps the read-only checkouts of sibling projects in a
// turn's working directory (gitworkspace.Manager.SyncSiblings).
type SiblingCheckouts interface {
	SyncSiblings(ctx context.Context, workspaceID string, siblings []workspace.Sibling) ([]workspace.Sibling, error)
}

type Branches interface {
	GetBranch(ctx context.Context, owner, repository, branch string) (workspace.Branch, error)
}

type Config struct {
	// Root holds the conversations and settings; WorkspaceRoot the
	// assistant's working directories, shared with the workers.
	Root, WorkspaceRoot string
	Projects            ProjectReader
	// Groups finds workspaces; without it a workspace's scope is not found.
	Groups    GroupReader
	Agents    AgentLister
	Describer Describer
	Workers   func(agentID string) (workerhttp.Service, error)
	// DefaultModel is a provider's default model, for the assistant's
	// default agent.
	DefaultModel func(ctx context.Context, provider project.AgentProvider) string
	Checkouts    Checkouts
	Branches     Branches
	// Siblings, when set, gives a workspace's chats read-only checkouts of
	// its projects (workspace.Siblings).
	Siblings SiblingCheckouts
	// Visions and Features, when set, let the user hand the assistant an
	// autopilot goal.
	Visions  VisionReader
	Features FeatureLister
	// Guide, when set, decides which models need the user's approval
	// (ADR-031); Models lists the models the connected agents offer.
	Guide  ModelGuide
	Models func(ctx context.Context) []ModelChoice
	// ChatUsage, when set, records each turn's token usage per scope, so a
	// project's cost includes the assistant's own turns.
	ChatUsage ChatUsageRecorder
	// SignIns, when set, shares which agents need a sign-in with the work
	// orders waiting on them (sign_in.go).
	SignIns SignIns
	// RecoveryExhausted, when set, reports whether a work order's latest run
	// ran out of recovery (ADR-032): autopilot may then close it, even on a
	// goal item, so the assistant can replace it.
	RecoveryExhausted func(ctx context.Context, workOrderID string) bool
	// Blocked, when set, reports whether a work order's latest run waits for
	// the user on a blocker: where the assistant builds everything,
	// autopilot may then close it together with its replacement.
	Blocked func(ctx context.Context, workOrderID string) bool
	// ActivityStreams, when set, opens a turn's worker event stream, so the
	// user sees what the assistant does while it answers (activity.go).
	ActivityStreams func(ctx context.Context, agentID string, reference workerhttp.AttemptReference) (ActivityStream, error)
	// Attachments, when set, holds the files attached to messages
	// (attachments.go).
	Attachments Attachments
	// Outputs, when set, keeps what general helpers make (task.go).
	Outputs Outputs
	// Merges, when set, reads where and when a work order merged, so work
	// can wait until that merge is deployed (after.go).
	Merges MergeReader
	// Commits, when set, tells whether a deployed commit holds a merge.
	Commits CommitAncestry
	// TestPreviews, when set, keeps the throwaway previews helpers test the
	// app in, and TestAccounts hands them the project's test logins
	// (testapp.go).
	TestPreviews TestPreviews
	TestAccounts TestAccountFiles
}

// ChatUsage is one assistant turn's usage.
type ChatUsage struct {
	Scope, AttemptID, Agent, Model string
	Usage                          workerhttp.TokenUsage
	RecordedAt                     time.Time
}

// ChatUsageRecorder stores the assistant's turns' usage.
type ChatUsageRecorder interface {
	RecordAssistantChatUsage(ctx context.Context, usage ChatUsage) error
}

// ModelGuide is the official model guide merged with the user's overrides.
type ModelGuide interface {
	AsOf() string
	RequiresApproval(ctx context.Context, model string) (bool, error)
	Entries(ctx context.Context, extra []string) ([]modelguide.Entry, error)
	MigrateAskBefore(ctx context.Context, families, models []string) error
}

type Service struct {
	config Config
	now    func() time.Time
	mu     sync.Mutex
	// nudge asks the watcher to look now, as when a turn proposed actions
	// autopilot may take over.
	nudge chan struct{}
	// activity is what each chat's running turn last did, in memory only
	// (activity.go).
	activityMu sync.Mutex
	activity   map[string]liveActivity
	// chatLocks are held by each chat's work (chats.go).
	locksMu   sync.Mutex
	chatLocks map[string]*sync.Mutex
	// approvals counts the approvals running now, by card (approving.go).
	approvals map[string]int
	// serverFacts is what the host last reported about where Commitarium
	// runs, kept on disk too (server_facts.go).
	serverFacts atomic.Pointer[ServerFacts]
	// serverActions are the server cards waiting for the host
	// (server_actions.go).
	serverActions *serveractions.Store
	// started is when this coordinator started: a host could not send
	// heartbeats while it was down.
	started time.Time
	// applyNow runs a watcher look's apply for a scope at once, for an
	// action Mayka took with her tool (act.go); the watcher sets it.
	applyNow atomic.Pointer[func(context.Context, string)]
	// autopilotLocks keeps one apply at a time per scope: the watcher's look
	// and her tool's calls count running work against the same cap.
	autopilotLocks sync.Map
	// deploymentsMu orders changes to the deployments file (after.go).
	deploymentsMu sync.Mutex
	// ancestry keeps whether a deployed commit holds a merge commit, by
	// "merge...deployed": it never changes.
	ancestry sync.Map
}

// SetApplyNow has an action Mayka takes with her tool applied at once by
// the watcher's apply (Watcher.ApplyTaken).
// autopilotLock is the scope's apply lock.
func (service *Service) autopilotLock(scope string) *sync.Mutex {
	lock, _ := service.autopilotLocks.LoadOrStore(scope, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func (service *Service) SetApplyNow(apply func(ctx context.Context, scope string)) {
	service.applyNow.Store(&apply)
}

var scopePattern = regexp.MustCompile(`^(commitarium|prj_[A-Za-z0-9]{1,64}|grp_[A-Za-z0-9]{1,64})$`)

func NewService(config Config) (*Service, error) {
	config.Root = filepath.Clean(strings.TrimSpace(config.Root))
	config.WorkspaceRoot = filepath.Clean(strings.TrimSpace(config.WorkspaceRoot))
	if !filepath.IsAbs(config.Root) || !filepath.IsAbs(config.WorkspaceRoot) || config.Projects == nil ||
		config.Agents == nil || config.Describer == nil || config.Workers == nil {
		return nil, fmt.Errorf("%w: roots, projects, agents, a describer, and workers are required", ErrUnavailable)
	}
	if err := os.MkdirAll(filepath.Join(config.Root, "conversations"), 0o700); err != nil {
		return nil, fmt.Errorf("%w: create the assistant's storage", ErrUnavailable)
	}
	serverActions, err := serveractions.NewStore(filepath.Join(config.Root, "server-actions.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: create the server's cards' storage", ErrUnavailable)
	}
	service := &Service{
		config: config, now: func() time.Time { return time.Now().UTC() }, nudge: make(chan struct{}, 1),
		serverActions: serverActions,
		started:       time.Now().UTC(),
	}
	service.loadServerFacts()
	return service, nil
}

// Settings returns the assistant's settings with the default premium
// families. The agent and model are the user's choice (ADR-027): until they
// choose, both are empty and the assistant asks to be set up.
func (service *Service) Settings(ctx context.Context) (Settings, error) {
	settings, err := service.storedSettings(ctx)
	if err != nil || service.config.Guide == nil {
		return settings, err
	}
	offered := service.offeredModels(ctx)
	if !settings.AskBeforeMigrated {
		settings = service.migrateAskBefore(ctx, settings, offered)
	}
	entries, err := service.config.Guide.Entries(ctx, offered)
	if err != nil {
		return Settings{}, fmt.Errorf("%w: read the model guide", ErrUnavailable)
	}
	settings.AskBefore = make([]string, 0)
	for _, entry := range entries {
		if entry.NeedsApproval() {
			settings.AskBefore = append(settings.AskBefore, entry.ID)
		}
	}
	return settings, nil
}

// storedSettings reads the settings file as it is stored.
func (service *Service) storedSettings(ctx context.Context) (Settings, error) {
	settings := Settings{AskBefore: append([]string(nil), DefaultAskBefore...), MaxEffort: DefaultMaxEffort}
	contents, err := os.ReadFile(service.settingsPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		return service.earlierDefault(ctx, settings)
	case err != nil:
		return Settings{}, ErrUnavailable
	default:
		if json.Unmarshal(contents, &settings) != nil {
			return Settings{}, ErrUnavailable
		}
	}
	if settings.MaxEffort == "" {
		settings.MaxEffort = DefaultMaxEffort
	}
	settings.MaxRunning = 0
	return settings, nil
}

// offeredModels lists the models the connected agents offer.
func (service *Service) offeredModels(ctx context.Context) []string {
	if service.config.Models == nil {
		return nil
	}
	choices := service.config.Models(ctx)
	models := make([]string, 0, len(choices))
	for _, choice := range choices {
		models = append(models, choice.ID)
	}
	return models
}

// migrateAskBefore moves the families the user stored into the model guide's
// overrides, once (ADR-031). Families that are still the defaults need
// nothing; others wait until the agents' models are known, so no choice is
// lost.
func (service *Service) migrateAskBefore(ctx context.Context, settings Settings, offered []string) Settings {
	defaults := slices.Equal(slices.Sorted(slices.Values(settings.AskBefore)), slices.Sorted(slices.Values(DefaultAskBefore)))
	if !defaults {
		if len(offered) == 0 {
			return settings
		}
		if err := service.config.Guide.MigrateAskBefore(ctx, settings.AskBefore, offered); err != nil {
			log.Printf("migrate the assistant's ask-before families: %v", err)
			return settings
		}
	}
	settings.AskBeforeMigrated = true
	if _, err := os.Stat(service.settingsPath()); err == nil {
		if err := writeJSON(service.settingsPath(), settings); err != nil {
			log.Printf("record the ask-before migration: %v", err)
		}
	}
	return settings
}

// RequiresApproval reports whether the assistant must ask the user before
// using a model: the model guide's Premium and unrated models (ADR-031), or,
// without a guide, the settings' families. When the guide cannot be read it
// asks.
func (service *Service) RequiresApproval(ctx context.Context, model string) bool {
	if service.config.Guide == nil {
		settings, err := service.Settings(ctx)
		return err != nil || settings.RequiresApproval(model)
	}
	needed, err := service.config.Guide.RequiresApproval(ctx, model)
	return err != nil || needed
}

// earlierDefault keeps an assistant that already answered on the default it
// had before ADR-027, when it took the first agent on its provider's default
// model without the user saving a choice: that choice is saved once, so it
// keeps working. A new assistant has none.
func (service *Service) earlierDefault(ctx context.Context, settings Settings) (Settings, error) {
	if !service.answeredBefore() {
		return settings, nil
	}
	agents, err := service.config.Agents.List(ctx)
	if err != nil {
		return Settings{}, err
	}
	if len(agents) == 0 || service.config.DefaultModel == nil {
		return settings, nil
	}
	model := service.config.DefaultModel(ctx, agents[0].Provider)
	if model == "" {
		return settings, nil
	}
	settings.Agent, settings.Model, settings.UpdatedAt = agents[0].ID, model, service.now()
	return settings, writeJSON(service.settingsPath(), settings)
}

// answeredBefore reports whether any chat has had a turn.
func (service *Service) answeredBefore() bool {
	for _, scope := range service.everyScope() {
		chats, err := service.chatsOf(scope)
		if err != nil {
			continue
		}
		for _, chat := range chats {
			if chat.Turn > 0 {
				return true
			}
		}
	}
	return false
}

// Readiness says whether the assistant can answer: ErrNoAgents when no agent
// exists yet, ErrNotSetUp when none is chosen for it (or the chosen one is
// gone), nil when it is set up.
func (service *Service) Readiness(ctx context.Context) (Settings, error) {
	settings, err := service.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	agents, err := service.config.Agents.List(ctx)
	if err != nil {
		return Settings{}, err
	}
	if len(agents) == 0 {
		return settings, ErrNoAgents
	}
	for _, candidate := range agents {
		if candidate.ID == settings.Agent && settings.Model != "" {
			return settings, nil
		}
	}
	return settings, ErrNotSetUp
}

// SaveSettings stores the assistant's agent, model, and premium families.
func (service *Service) SaveSettings(ctx context.Context, settings Settings) (Settings, error) {
	settings.Agent, settings.Model = strings.TrimSpace(settings.Agent), strings.TrimSpace(settings.Model)
	if !project.ValidAgentID(settings.Agent) || settings.Model == "" {
		return Settings{}, fmt.Errorf("%w: choose an agent and a model", ErrInvalid)
	}
	if settings.MaxEffort = strings.TrimSpace(settings.MaxEffort); settings.MaxEffort == "" {
		settings.MaxEffort = DefaultMaxEffort
	}
	if !project.ValidEffortCeiling(settings.MaxEffort) {
		return Settings{}, fmt.Errorf("%w: the highest effort must be low, medium, high, xhigh, max, or ultra", ErrInvalid)
	}
	settings.MaxRunning = 0
	settings.Voice, settings.Hearing = strings.TrimSpace(settings.Voice), strings.TrimSpace(settings.Hearing)
	if settings.Voice != "" && settings.Voice != VoiceOn {
		return Settings{}, fmt.Errorf("%w: voice is on or off", ErrInvalid)
	}
	if settings.Hearing != "" && !slices.Contains(HearingModels, settings.Hearing) {
		return Settings{}, fmt.Errorf("%w: choose one of the recognition models on offer", ErrInvalid)
	}
	if settings.VoiceEngine = strings.TrimSpace(settings.VoiceEngine); settings.VoiceEngine != "" &&
		!slices.Contains(VoiceEngines, settings.VoiceEngine) {
		return Settings{}, fmt.Errorf("%w: choose one of the voices on offer", ErrInvalid)
	}
	agents, err := service.config.Agents.List(ctx)
	if err != nil {
		return Settings{}, err
	}
	known := false
	for _, candidate := range agents {
		known = known || candidate.ID == settings.Agent
	}
	if !known {
		return Settings{}, fmt.Errorf("%w: agent %q is not connected", ErrInvalid, settings.Agent)
	}
	if service.config.Guide != nil {
		// The model guide decides approvals (ADR-031); the stored families
		// only matter until they are migrated.
		stored, err := service.storedSettings(ctx)
		if err != nil {
			return Settings{}, err
		}
		settings.AskBefore, settings.AskBeforeMigrated = stored.AskBefore, stored.AskBeforeMigrated
	}
	families := make([]string, 0, len(settings.AskBefore))
	for _, family := range settings.AskBefore {
		if family = strings.ToLower(strings.TrimSpace(family)); family != "" && len(family) <= 64 {
			families = append(families, family)
		}
	}
	settings.AskBefore = families
	settings.UpdatedAt = service.now()
	if err := writeJSON(service.settingsPath(), settings); err != nil || service.config.Guide == nil {
		return settings, err
	}
	return service.Settings(ctx)
}

func (service *Service) settingsPath() string {
	return filepath.Join(service.config.Root, "settings.json")
}

// Get returns a chat (ctx's, or the scope's most recently used one),
// folding in a finished turn.
func (service *Service) Get(ctx context.Context, scope string) (Conversation, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	chat, err := service.chatFor(ctx, scope)
	if err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	if stored.Status == StatusRunning {
		if stored, err = service.refresh(ctx, stored); err != nil {
			return Conversation{}, err
		}
	}
	conversation := stored.Conversation
	conversation.Activity = service.currentActivity(stored)
	for _, helper := range stored.Helpers {
		if helper.Kind == HelperResearch && !helper.Done {
			conversation.Researching = append(conversation.Researching, helper.Title)
		}
		if helper.Kind == HelperTask && !helper.Done && (helper.Chat == "" || helper.Chat == stored.Chat) {
			conversation.Helping = append(conversation.Helping, helper.Title)
			if !helper.TestApp {
				conversation.HelpersAtWork = append(conversation.HelpersAtWork, HelperAtWork{ID: helper.ID, Title: helper.Title})
			}
		}
	}
	return conversation, nil
}

// SetDeveloperMode records whether the user's app shows Developer mode.
func (service *Service) SetDeveloperMode(ctx context.Context, scope string, on bool) error {
	if err := service.checkScope(ctx, scope); err != nil {
		return err
	}
	return service.updateShared(scope, func(shared *sharedState) bool {
		changed := shared.Developer != on
		shared.Developer = on
		return changed
	})
}

// SaveNotes replaces a scope's notes with the user's edit.
func (service *Service) SaveNotes(ctx context.Context, scope, notes string) (Conversation, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	notes = strings.TrimSpace(notes)
	if len(notes) > featureartifact.MaxAssistantNoteBytes {
		return Conversation{}, fmt.Errorf("%w: the notes are too long", ErrInvalid)
	}
	chat, err := service.chatFor(ctx, scope)
	if err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	stored.Notes = notes
	stored.UpdatedAt = service.now()
	return stored.Conversation, service.write(stored)
}

// Action returns one of a scope's actions, from whichever chat holds it,
// with Chat naming that chat.
func (service *Service) Action(ctx context.Context, scope, actionID string) (Action, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Action{}, err
	}
	chat, err := service.chatOfAction(ctx, scope, actionID)
	if err != nil {
		return Action{}, err
	}
	conversation, err := service.Get(InChat(ctx, chat), scope)
	if err != nil {
		return Action{}, err
	}
	for _, action := range conversation.Actions {
		if action.ID == actionID {
			action.Chat = chat
			return action, nil
		}
	}
	return Action{}, ErrNotFound
}

// Resolve records the outcome of a proposed action: applied with what it did,
// failed with why, or dismissed. Only a proposed action can be resolved.
// Created names what an applied action created, so the app can open it.
type Created struct {
	WorkOrderID, ProjectID string
	// PlanID is the plan an update_plan wrote.
	PlanID string
	// WorkspaceID is the workspace a create_workspace card created.
	WorkspaceID string
	// Helper is a helper the action started, whose questions and results
	// come back to the assistant (helpers.go).
	Helper *Helper
}

// Resolve records an action's outcome and what it created.
func (service *Service) Resolve(ctx context.Context, scope, actionID string, status ActionStatus, result string, created Created) (Conversation, error) {
	if status != ActionApplied && status != ActionFailed && status != ActionDismissed {
		return Conversation{}, ErrInvalid
	}
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	chat, err := service.chatOfAction(ctx, scope, actionID)
	if err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != actionID {
			continue
		}
		if action.Status != ActionProposed {
			return Conversation{}, ErrNotPending
		}
		// The outcome shows on the action's card; the assistant reads the
		// work it changed from the project's state on its next turn.
		action.Status, action.Result, action.UpdatedAt = status, strings.TrimSpace(result), service.now()
		if status == ActionApplied {
			action.LeftForUser, action.LeftReason = false, ""
		}
		if created.WorkOrderID != "" {
			action.WorkOrderID = created.WorkOrderID
		}
		if created.ProjectID != "" {
			// What a create_app or plan_project card created; an action on
			// a project keeps the project it names.
			action.ProjectID = created.ProjectID
		}
		if created.WorkspaceID != "" {
			action.WorkspaceID = created.WorkspaceID
		}
		if created.PlanID != "" {
			// The plan has its ID once it is written: her offer to build it,
			// in the same reply, could not name it yet.
			action.PlanID = created.PlanID
		}
		if action.Type == featureartifact.AssistantUpdatePlan {
			// Her offer to build it, in the same reply, takes the plan's
			// ID now, or goes when the plan was not written.
			stored.dropUnboundOffers(service.now())
		}
		// A build the user asked for with the plan starts now that the
		// plan is written, rather than at the watcher's next look.
		buildsNow := action.Type == featureartifact.AssistantUpdatePlan && action.PlanID != "" &&
			slices.ContainsFunc(stored.Actions, func(offer Action) bool {
				return offer.Type == featureartifact.AssistantBuildPlan && offer.PlanID == action.PlanID &&
					offer.Status == ActionProposed && taken(offer) && !offer.AutoTried
			})
		if status == ActionApplied && created.Helper != nil {
			// Its questions and results come back to this chat.
			helper := *created.Helper
			helper.Chat = stored.Chat
			stored.follow(helper)
		}
		if status == ActionApplied && (action.Type == featureartifact.AssistantAcceptBrief ||
			action.Type == featureartifact.AssistantApplyStack) {
			// An accepted result ends its helper's work.
			for index := range stored.Helpers {
				if stored.Helpers[index].ID == action.Helper {
					stored.Helpers[index].Done = true
				}
			}
		}
		if status == ActionApplied && action.Type == featureartifact.AssistantCreateWorkOrder && stored.Goal.active() {
			// The goal item follows its new work order, a replacement too, at
			// once rather than at the next look at the vision.
			stored.Goal.follow(action.VisionItemID, action.WorkOrderID)
		}
		woken := false
		if event := settledCardsEvent(stored.Actions, *action); event != "" {
			// What the app applied is reported back to Mayka at once, so she
			// tells the user it is done (or what went wrong) and proposes
			// what follows, rather than leaving it until the user's next message.
			stored.PendingEvents = append(stored.PendingEvents, event)
			woken = true
		}
		stored.UpdatedAt = action.UpdatedAt
		if err := service.write(stored); err != nil {
			return Conversation{}, err
		}
		if woken || buildsNow {
			service.nudgeWatcher()
		}
		return stored.Conversation, nil
	}
	return Conversation{}, ErrNotFound
}

// settledCardsEvent is what Mayka hears once a server card has settled. A
// failed card is told at once. The cards the user asked for outright, which
// apply by themselves, are told together once the last of one reply's has
// settled, or come back for the user's approval; a card the user approved by
// hand says how it went on the card and needs no word from Mayka unless it
// failed.
func settledCardsEvent(actions []Action, settled Action) string {
	if !featureartifact.AppliedOnHost(settled.Type) || settled.Status == ActionDismissed {
		return ""
	}
	if !settled.Asked {
		if settled.Status != ActionFailed {
			return ""
		}
		return "Your card \"" + cardTitle(settled) + "\" did not go through. " + settled.Result +
			" Tell the user in a line or two what this means and the one thing to do next; propose the card " +
			"again only once that is done."
	}
	var lines []string
	failed, waiting := false, false
	for _, action := range actions {
		if action.MessageID != settled.MessageID || !action.Asked || !featureartifact.AppliedOnHost(action.Type) {
			continue
		}
		switch action.Status {
		case ActionProposed:
			if !action.LeftForUser {
				continue // a card for the user, as her reply said
			}
			// Handed back by the host: it would move or drop an address.
			waiting = true
			lines = append(lines, "- \""+cardTitle(action)+"\" waits for the user's approval: "+action.LeftReason)
		case ActionApplying:
			// the rest of the reply's changes are still being applied
			return ""
		case ActionApplied:
			lines = append(lines, "- \""+cardTitle(action)+"\" went through. "+action.Result)
		case ActionFailed:
			failed = true
			lines = append(lines, "- \""+cardTitle(action)+"\" did not go through. "+action.Result)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	next := "Tell the user in a line or two that it is done and what they can do with it now. If a step " +
		"should follow that is yours to take, propose it as a card rather than only mentioning it."
	switch {
	case failed:
		next = "Tell the user in a line or two what is done and what failed, what that means, and the one " +
			"thing to do next; propose a failed card again only once that is done."
	case waiting:
		next = "Tell the user in a line or two what is done, and that what waits needs their approval on its " +
			"card, and why."
	}
	return "The changes the user asked for were applied:\n" + strings.Join(lines, "\n") + "\n" + next
}

// cardTitle names a card for Mayka: its title, or its kind.
func cardTitle(action Action) string {
	if title := strings.TrimSpace(action.Title); title != "" {
		return title
	}
	return strings.ReplaceAll(string(action.Type), "_", " ")
}

// RecordStart records how what follows an applied create_app or
// plan_project went: failure says why it failed, and "" clears it once a
// retry finished it. The card is found in whichever chat of scope holds it.
func (service *Service) RecordStart(ctx context.Context, scope, actionID, failure string) (Conversation, error) {
	if err := service.checkScope(ctx, scope); err != nil {
		return Conversation{}, err
	}
	chat, err := service.chatOfAction(InChat(ctx, ""), scope, actionID)
	if err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	for index := range stored.Actions {
		action := &stored.Actions[index]
		if action.ID != actionID {
			continue
		}
		if action.Status != ActionApplied || (action.Type != featureartifact.AssistantCreateApp &&
			action.Type != featureartifact.AssistantPlanProject) {
			return Conversation{}, ErrNotPending
		}
		action.StartFailed, action.UpdatedAt = strings.TrimSpace(failure), service.now()
		stored.UpdatedAt = action.UpdatedAt
		return stored.Conversation, service.write(stored)
	}
	return Conversation{}, ErrNotFound
}

func (service *Service) checkScope(ctx context.Context, scope string) error {
	if !scopePattern.MatchString(scope) {
		return ErrNotFound
	}
	if scope == TopLevel {
		return nil
	}
	if IsGroup(scope) {
		if service.config.Groups == nil {
			return group.ErrNotFound
		}
		_, err := service.config.Groups.GetGroup(ctx, scope)
		return err
	}
	_, err := service.config.Projects.GetByID(ctx, scope)
	return err
}

// DeleteProject forgets a project's chats, or a workspace's.
func (service *Service) DeleteProject(_ context.Context, projectID string) error {
	if !scopePattern.MatchString(projectID) || projectID == TopLevel {
		return nil
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if shared, _, err := service.readShared(projectID); err == nil {
		// The directories general helpers stay with their files in go too.
		for _, helper := range shared.Helpers {
			if helper.Kind == HelperTask {
				service.removeHelperDirs(helper)
			}
		}
	}
	if err := os.Remove(service.legacyPath(projectID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	if err := os.RemoveAll(service.scopeDir(projectID)); err != nil {
		return ErrUnavailable
	}
	return nil
}

func messageID(stored record, index int) string {
	return fmt.Sprintf("msg_%s_%d", stored.idPart(), index+1)
}

// conversationID names a chat's provider session: its workspace and worker
// session. idPart is the scope for the main chat.
func conversationID(idPart string, session int) string {
	digest := sha256.Sum256([]byte("assistant\x00" + idPart + "\x00" + fmt.Sprint(session)))
	return "asc_" + hex.EncodeToString(digest[:12])
}

func writeJSON(path string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ErrUnavailable
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, encoded, 0o600); err != nil {
		return ErrUnavailable
	}
	if err := os.Rename(temporary, path); err != nil {
		return ErrUnavailable
	}
	return nil
}
