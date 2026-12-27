package conversations

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Helpers (ADR-035): the brief writer, the vision writer, the stack
// designer, and research (research.go), run in the background for the
// assistant. The user talks to the
// assistant, and the assistant to them: a helper's question wakes the
// assistant, which answers it with answer_helper, and a helper's result comes
// back as a card. Only helpers the assistant started are followed here; those
// the user starts on the Vision or Stack page keep their own chat.

type HelperKind string

const (
	HelperBrief  HelperKind = "brief"
	HelperVision HelperKind = "vision"
	HelperStack  HelperKind = "stack"
	// HelperResearch looks a question of fact up on the web; Title names it.
	HelperResearch HelperKind = "research"
)

// Helper is a helper session the assistant started.
type Helper struct {
	// ID is the helper's session, the name the assistant answers it by.
	ID   string     `json:"id"`
	Kind HelperKind `json:"kind"`
	// WorkOrderID and Title name the work order a brief writer writes for;
	// Title alone names what research looks up.
	WorkOrderID string `json:"work_order_id,omitempty"`
	Title       string `json:"title,omitempty"`
	// Agent is the agent research runs on, to read it back.
	Agent string `json:"agent,omitempty"`
	// Seen is the helper's state as last followed; Done ends following it.
	Seen string `json:"seen,omitempty"`
	Done bool   `json:"done,omitempty"`
	// SignIn names the agent whose login stopped the helper: the assistant
	// starts it again once the agent works (sign_in.go).
	SignIn string `json:"sign_in,omitempty"`
	// Chat is the chat whose action started it, where its questions and
	// results go (ADR-038).
	Chat string `json:"chat,omitempty"`
	// ProjectID names the project a helper a workspace's chat started works
	// for (the vision, brief or stack writer, or a helper testing an app),
	// while the workspace's chat follows it; empty when it works for its
	// chat's own scope.
	ProjectID string `json:"project_id,omitempty"`
	// TestApp marks a general helper that tests the app: it starts, on
	// Model with Brief, once its test preview runs (testapp.go).
	// A general helper keeps Model and Brief too, to continue from them
	// (together.go).
	TestApp bool   `json:"test_app,omitempty"`
	Model   string `json:"model,omitempty"`
	Brief   string `json:"brief,omitempty"`
	// A general helper stays with its files after it finishes (H8,
	// together.go). Turn is its latest turn, from 1, across Generation, the
	// fresh helpers it continued in once its session was gone; Session is
	// its provider session, and Kept says its directory and session are
	// still there to resume. Made names the outputs it made, RevisedAt is
	// when its last turn ended, and Changes are the changes asked of it,
	// oldest first: Change is the one its current turn makes, Waiting those
	// asked while it worked, which its next turn makes. Restarted marks a
	// turn that already continued in a fresh helper, and Closing a helper to
	// end once its turn ends.
	Turn       int        `json:"turn,omitempty"`
	Generation int        `json:"generation,omitempty"`
	Session    string     `json:"provider_session,omitempty"`
	Kept       bool       `json:"kept,omitempty"`
	Made       []string   `json:"made,omitempty"`
	RevisedAt  *time.Time `json:"revised_at,omitempty"`
	Changes    []string   `json:"changes,omitempty"`
	Change     string     `json:"change,omitempty"`
	Waiting    []string   `json:"waiting,omitempty"`
	Restarted  bool       `json:"restarted,omitempty"`
	Closing    bool       `json:"closing,omitempty"`
}

type HelperStatus string

const (
	HelperWorking  HelperStatus = "working"
	HelperAsks     HelperStatus = "asks"
	HelperProposes HelperStatus = "proposes"
	HelperFinished HelperStatus = "finished"
	HelperFailed   HelperStatus = "failed"
)

// HelperState is a helper as its service reports it. Turn counts its turns,
// so a new question or proposal differs from the last; Text is the question,
// the proposal in plain words, or why it stopped. Agent is the agent it runs
// on.
type HelperState struct {
	Status HelperStatus
	Turn   int
	Text   string
	Agent  string
	// Outputs name the files a general helper made or changed (task.go),
	// and Session is its provider session.
	Outputs []string
	Session string
}

// HelperReader reads a helper's state through its service.
type HelperReader func(ctx context.Context, projectID string, helper Helper) (HelperState, error)

// Name is how the user and the assistant hear of the helper.
func (helper Helper) Name() string {
	switch helper.Kind {
	case HelperBrief:
		return fmt.Sprintf("the brief writer for “%s”", helper.Title)
	case HelperVision:
		return "the vision writer"
	case HelperResearch:
		return fmt.Sprintf("the research on “%s”", helper.Title)
	case HelperTask:
		return fmt.Sprintf("the helper on “%s”", helper.Title)
	default:
		return "the stack designer"
	}
}

// projectOr is the project the helper works for: its own, or else the
// scope that follows it.
func (helper Helper) projectOr(scope string) string {
	if helper.ProjectID != "" {
		return helper.ProjectID
	}
	return scope
}

// restart is how the assistant starts the helper again.
func (helper Helper) restart() string {
	if helper.ProjectID != "" {
		return helper.restartIn() + ", for project " + helper.ProjectID
	}
	return helper.restartIn()
}

func (helper Helper) restartIn() string {
	switch helper.Kind {
	case HelperBrief:
		return fmt.Sprintf("write_brief for “%s” (%s)", helper.Title, helper.WorkOrderID)
	case HelperVision:
		return "write_vision"
	case HelperResearch:
		return "research, on the same question"
	case HelperTask:
		return "delegate, with the same brief"
	default:
		return "design_stack"
	}
}

// LookUpHelper returns a helper the assistant started in the scope, so only
// those are answered for it.
func (service *Service) LookUpHelper(_ context.Context, scope, id string) (Helper, error) {
	stored, err := service.sharedOf(scope)
	if err != nil {
		return Helper{}, err
	}
	for _, helper := range stored.Helpers {
		if helper.ID == id {
			return helper, nil
		}
	}
	return Helper{}, ErrNotFound
}

// HelpersOf lists the helpers the assistant started in the scope, finished
// ones too, for the Agents card (ADR-038).
func (service *Service) HelpersOf(_ context.Context, scope string) ([]Helper, error) {
	stored, err := service.sharedOf(scope)
	if err != nil {
		return nil, err
	}
	return slices.Clone(stored.Helpers), nil
}

// follow records a helper an applied action started, or follows it afresh
// when the action started it again.
func (stored *record) follow(helper Helper) {
	for index := range stored.Helpers {
		if stored.Helpers[index].ID == helper.ID {
			stored.Helpers[index].Done, stored.Helpers[index].SignIn = false, ""
			stored.Helpers[index].Chat = helper.Chat
			return
		}
	}
	stored.Helpers = append(stored.Helpers, helper)
}

// followHelpers looks at each helper the assistant started: a question wakes
// the assistant, a result becomes a card, and a helper that stopped short
// wakes it to decide what next.
func (watcher Watcher) followHelpers(ctx context.Context, scope string) {
	stored, err := watcher.Service.sharedOf(scope)
	if err != nil {
		return
	}
	states := map[string]HelperState{}
	for _, helper := range stored.Helpers {
		var state HelperState
		switch {
		case helper.Done:
			if expired(helper, watcher.Service.now()) {
				watcher.Service.endTaskLater(ctx, scope, helper.ID)
			}
			continue
		case helper.Kind == HelperResearch:
			state, err = watcher.Service.readResearch(ctx, helper)
		case helper.Kind == HelperTask:
			state, err = watcher.Service.readTask(ctx, scope, helper)
		case watcher.Helpers == nil:
			continue
		default:
			state, err = watcher.Helpers(ctx, helper.projectOr(scope), helper)
		}
		if err != nil {
			log.Printf("follow helper %s of %s: %v", helper.ID, scope, err)
			continue
		}
		states[helper.ID] = state
	}
	if len(states) == 0 {
		return
	}
	if err := watcher.Service.helpersChanged(ctx, scope, states); err != nil {
		log.Printf("helpers of %s: %v", scope, err)
	}
}

// helpersChanged tells each chat what became of the helpers it started.
func (service *Service) helpersChanged(ctx context.Context, scope string, states map[string]HelperState) error {
	shared, err := service.sharedOf(scope)
	if err != nil {
		return err
	}
	for _, chat := range service.helperChats(scope, shared.Helpers, func(helper Helper) bool {
		_, ok := states[helper.ID]
		return ok
	}) {
		if err := service.helpersChangedIn(ctx, scope, chat, states); err != nil {
			return err
		}
	}
	return nil
}

// helperChats lists the chats the helpers that match go to.
func (service *Service) helperChats(scope string, helpers []Helper, match func(Helper) bool) []string {
	chats := make([]string, 0)
	for _, helper := range helpers {
		if chat := service.helperChat(scope, helper); match(helper) && !slices.Contains(chats, chat) {
			chats = append(chats, chat)
		}
	}
	return chats
}

// helperChat is the chat a helper's news goes to: the one that started it
// while it is open, or else the most recently used.
func (service *Service) helperChat(scope string, helper Helper) string {
	if helper.Chat != "" {
		if chat, err := service.chatFor(InChat(context.Background(), helper.Chat), scope); err == nil {
			if state, err := service.readChatFile(scope, chat); err == nil && !state.Archived {
				return chat
			}
		}
	}
	chat, _ := service.recentChat(scope)
	return chat
}

func (service *Service) helpersChangedIn(ctx context.Context, scope, chat string, states map[string]HelperState) error {
	stored, done, err := service.open(scope, chat)
	if err != nil {
		return err
	}
	defer done()
	now, changed := service.now(), false
	for index := range stored.Helpers {
		helper := &stored.Helpers[index]
		state, ok := states[helper.ID]
		seen := fmt.Sprintf("%s:%d", state.Status, state.Turn)
		if !ok || helper.Done || helper.Seen == seen || service.helperChat(scope, *helper) != stored.Chat {
			continue
		}
		helper.Seen, changed = seen, true
		name := helper.Name()
		switch state.Status {
		case HelperAsks:
			stored.addEvent(capitalized(name)+" asks: "+state.Text, now)
			stored.PendingEvents = append(stored.PendingEvents, fmt.Sprintf(
				"%s (helper %s) asks: %s\nAnswer it with answer_helper (helper %s) from what you know of the project. "+
					"If only the user can answer, ask them in your message, and answer the helper on your next turn.",
				capitalized(name), helper.ID, state.Text, helper.ID))
		case HelperProposes:
			if helper.Kind == HelperTask {
				service.taskTurnEnded(ctx, &stored, helper, state, now)
				continue
			}
			if helper.Kind == HelperResearch {
				stored.found(helper, state.Text, now)
				service.noteResearch(ctx, helper.projectOr(scope), helper.Title, state.Text)
				continue
			}
			stored.propose(*helper, state.Text, service.Driving(ctx, helper.projectOr(scope)), now)
		case HelperFinished:
			helper.Done = true
		case HelperFailed:
			if helper.Kind == HelperTask && service.continueFailedTurn(ctx, &stored, helper, state, now) {
				continue
			}
			helper.Done = true
			if helper.Kind == HelperTask {
				service.taskFailed(ctx, helper, state, now)
			}
			if service.waitsForSignIn(ctx, &stored, helper, state, now) {
				continue
			}
			text := capitalized(name) + " stopped before it finished."
			if state.Text != "" {
				text += " " + state.Text
			}
			stored.addEvent(text, now)
			if len(state.Outputs) > 0 {
				stored.Messages[len(stored.Messages)-1].Outputs = state.Outputs
				text += " It left these files: " + strings.Join(state.Outputs, ", ") + "."
			}
			stored.PendingEvents = append(stored.PendingEvents,
				text+" Start it again if it is still needed, or tell the user plainly what is wrong.")
		}
	}
	if !changed {
		return nil
	}
	stored.UpdatedAt = now
	if len(stored.PendingEvents) > 0 {
		service.nudgeWatcher()
	}
	return service.write(stored)
}

// propose turns a helper's result into a card, taken where Mayka's say is
// handed work (a goal is on) and asked for otherwise (ADR-044). A newer result
// replaces an older card still waiting.
func (stored *record) propose(helper Helper, text string, take bool, now time.Time) {
	card := featureartifact.AssistantAction{Helper: helper.ID, Description: text, Take: take, ProjectID: helper.ProjectID}
	switch helper.Kind {
	case HelperBrief:
		card.Type, card.WorkOrderID, card.Title = featureartifact.AssistantAcceptBrief, helper.WorkOrderID, helper.Title
		card.Reason = "The brief writer wrote it from what you and Mayka settled."
		stored.addEvent(fmt.Sprintf("The brief for “%s” is ready.", helper.Title), now)
	case HelperStack:
		card.Type = featureartifact.AssistantApplyStack
		card.Reason = "The stack designer suggested it for the project."
		stored.addEvent("A stack is suggested for the project.", now)
	default:
		return
	}
	for index := range stored.Actions {
		older := &stored.Actions[index]
		if older.Helper == helper.ID && older.Type == card.Type && older.Status == ActionProposed {
			older.Status, older.Result, older.UpdatedAt = ActionDismissed, "A newer proposal replaced it.", now
		}
	}
	// The card follows the line that announces it.
	message := stored.Messages[len(stored.Messages)-1].ID
	stored.Actions = append(stored.Actions, Action{
		ID: fmt.Sprintf("act_%s_%s_%d", stored.idPart(), helper.ID, len(stored.Actions)+1), MessageID: message,
		AssistantAction: card, Status: ActionProposed, UpdatedAt: now,
	})
}

// writing reports whether a helper the assistant started still works on the
// work order, or waits to start again after a sign-in: one of the
// project's, or one its workspace's chat started for it (W3).
func (stored record) writing(workOrderID string) bool {
	return slices.ContainsFunc(stored.everyHelper(), func(helper Helper) bool {
		return helper.WorkOrderID == workOrderID && (!helper.Done || helper.SignIn != "")
	})
}

// designing reports whether the stack designer still works on the stack, or
// waits to start again after a sign-in, wherever it was started for the
// project.
func (stored record) designing() bool {
	return slices.ContainsFunc(stored.everyHelper(), func(helper Helper) bool {
		return helper.Kind == HelperStack && (!helper.Done || helper.SignIn != "")
	})
}

// everyHelper are the project's helpers and, when loaded, those its
// workspace's chats started for it.
func (stored record) everyHelper() []Helper {
	if len(stored.groupHelpers) == 0 {
		return stored.Helpers
	}
	return append(slices.Clone(stored.Helpers), stored.groupHelpers...)
}

func capitalized(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}
