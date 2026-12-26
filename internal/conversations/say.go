package conversations

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Mayka's say (ADR-041): each project keeps how much she does there, a level
// and her own words. The level is the project's assistant mode (builds is
// Build everything, assists is Ask first, the default); the words are kept
// in the project's shared state. In every project she decides, action by
// action, whether to take it (applied right after her turn) or ask for it (a
// card), and the coordinator's hard limits (HardLimit) stop what is never
// hers to take.

// Say is Mayka's own words on how much she does in a project.
type Say struct {
	Words     string    `json:"words"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SayOf is a project's or workspace's say as she keeps it; empty when she
// has none.
func (service *Service) SayOf(scope string) Say {
	shared, err := service.sharedOf(scope)
	if err != nil || shared.Say == nil {
		return Say{}
	}
	return *shared.Say
}

// NotesOf is a scope's notes, as its chats keep them: a workspace's, for
// its projects' chats to read (W3).
func (service *Service) NotesOf(scope string) string {
	shared, err := service.sharedOf(scope)
	if err != nil {
		return ""
	}
	return shared.Notes
}

// OverviewOf is what a project does and offers other apps, as Mayka last
// wrote it (APP_OVERVIEW_PLAN.md).
func (service *Service) OverviewOf(scope string) string {
	shared, err := service.sharedOf(scope)
	if err != nil {
		return ""
	}
	return shared.Overview
}

// SeedOverview gives a new project its first overview, from what Mayka
// planned for it, unless it has one.
func (service *Service) SeedOverview(ctx context.Context, scope, overview string) error {
	overview = featureartifact.ShortOverview(overview)
	if overview == "" || !inProject(scope) {
		return nil
	}
	if err := service.checkScope(ctx, scope); err != nil {
		return err
	}
	return service.updateShared(scope, func(shared *sharedState) bool {
		if shared.Overview != "" {
			return false
		}
		shared.Overview = overview
		return true
	})
}

// MarkHandedOver records that a scope's say just became Build everything,
// without waking her: a workspace's raise, whose projects that follow it
// are each handed over on their own. Cards dismissed in its chats before no
// longer stand.
func (service *Service) MarkHandedOver(ctx context.Context, scope string) error {
	if err := service.checkScope(ctx, scope); err != nil {
		return err
	}
	return service.updateShared(scope, func(shared *sharedState) bool {
		now := service.now()
		shared.BuildEverythingSince = &now
		return true
	})
}

// SetSay replaces Mayka's words in a project's say, or a workspace's: a
// workspace keeps its words in its shared state as a project does, and its
// level on its own row (group.Group).
func (service *Service) SetSay(ctx context.Context, scope, words string) error {
	if scope == TopLevel {
		return fmt.Errorf("%w: a say belongs to a project or a workspace", ErrInvalid)
	}
	if err := service.checkScope(ctx, scope); err != nil {
		return err
	}
	words = strings.TrimSpace(words)
	if len(words) > featureartifact.MaxSayWordsBytes {
		return fmt.Errorf("%w: the say's words are too long", ErrInvalid)
	}
	return service.updateShared(scope, func(shared *sharedState) bool {
		shared.Say = &Say{Words: words, UpdatedAt: service.now()}
		return true
	})
}

// sayLevel names a project's say level in the user's words.
func sayLevel(builds bool) string {
	if builds {
		return "Build everything"
	}
	return "Ask first"
}

// Limits are what a hard limit is judged on, beyond the action itself.
type Limits struct {
	// Builds is the say's level: Build everything.
	Builds bool
	// Theirs is the title of the work order the action acts on when the
	// user created it by hand and did not hand it over with a goal; empty
	// when it is Mayka's, or the action names none.
	Theirs string
	// Premium names the models it runs that need the user's explicit
	// approval.
	Premium []string
}

// HardLimit says, in plain words, why an action Mayka took is not hers to
// apply on her own, whatever her say is (ADR-041): empty when nothing stops
// it. The watcher checks it before it applies a taken action, and the
// approve handler again when the watcher's approval reaches it. The loop
// bounds (SafetyCap, maxAutoContinues, maxRefusals) are the watcher's.
func HardLimit(action Action, limits Limits) string {
	switch action.Type {
	case featureartifact.AssistantCreateApp, featureartifact.AssistantPlanProject:
		return "a new app or project waits for your approval."
	case featureartifact.AssistantBuildPlan:
		return "building the plan waits for your approval."
	case featureartifact.AssistantStartAutopilot:
		// A goal is only ever the user's to hand her (ADR-041), from the
		// Vision page or by approving this card.
		return "an autopilot goal is yours to hand Mayka."
	case featureartifact.AssistantCreateWorkspace, featureartifact.AssistantMoveProject:
		// Moves wait for the user, also when they asked (WORKSPACE_ACTIONS_PLAN.md).
		return "moving projects between workspaces waits for your approval."
	case featureartifact.AssistantDeleteWorkspace:
		return "deleting a workspace waits for your approval."
	}
	if featureartifact.AppliedOnHost(action.Type) {
		// The server's host applies the server's cards once the user
		// approves them, the ones they asked for at once; never the
		// watcher.
		return "changes on the server wait for your approval."
	}
	if len(limits.Premium) > 0 {
		return fmt.Sprintf("it uses %s, which needs your approval.", strings.Join(limits.Premium, " and "))
	}
	if limits.Theirs != "" && !action.Asked {
		// The user's own work order waits for them, unless they asked her in
		// the chat to act on it: that hands it to her (handOver).
		return fmt.Sprintf("“%s” is your work order, so it waits for you.", limits.Theirs)
	}
	if action.Type == featureartifact.AssistantSetSay && action.Level == featureartifact.SayBuildEverything &&
		!limits.Builds && !action.Asked {
		// Build everything lets her start and merge work on her own: she
		// raises it only when the user plainly asked; otherwise she asks.
		return "building everything here waits for your yes."
	}
	if action.Type == featureartifact.AssistantMergeWorkOrder && !limits.Builds && !action.Asked {
		// Under Ask first a merge is the user's word: theirs to say, in the
		// chat or aloud, or to give with the card.
		return "merging it waits for your word."
	}
	if action.Type == featureartifact.AssistantRecoverWorkOrder && action.How == "back_to_ready" && !limits.Builds && !action.Asked {
		// Back to Ready throws work away: the user's call, unless they asked
		// for it or she builds everything here, where she may start stuck
		// work over as she may close and replace it.
		return "sending work back to Ready needs your approval."
	}
	return ""
}

// taken reports whether Mayka takes an action: she marked it take, or it is
// sent at once whatever she marked. A start_planning counts only as marked
// (admit marks every new one): one stored as a card, from when opening a
// plan waited for the user, stays theirs to press.
func taken(action Action) bool {
	return action.Take || (sentAtOnce(action.Type) && action.Type != featureartifact.AssistantStartPlanning)
}

// DoingOf says what a project's own chats are busy with, for Mayka's own
// chat, which sees the project's work orders and not its chats: a new app
// on its way, a goal being built, a turn running there now. "" for none.
func (service *Service) DoingOf(scope string) string {
	var doing []string
	if shared, err := service.sharedOf(scope); err == nil {
		if shared.Launch != nil {
			switch shared.Launch.Stage {
			case LaunchVision:
				doing = append(doing, "a new app on its way: its vision is being written, and no work order exists until it is")
			case LaunchSetup:
				doing = append(doing, "a new app on its way: it is being set up on its stack, and its building starts once that merges")
			}
		}
		if goal := shared.Goal; goal != nil && goal.Status == GoalActive {
			done := 0
			for _, item := range goal.Items {
				if item.Done {
					done++
				}
			}
			doing = append(doing, fmt.Sprintf("its own chat is building the goal %q by itself (%d of %d done)",
				goal.Title, done, len(goal.Items)))
		}
	}
	if chats, err := service.chatsOf(scope); err == nil {
		for _, chat := range chats {
			if chat.Status == StatusRunning && !chat.Archived {
				doing = append(doing, "a turn of yours is under way in its own chat, planning or starting what comes next")
				break
			}
		}
	}
	return strings.Join(doing, "; ")
}
