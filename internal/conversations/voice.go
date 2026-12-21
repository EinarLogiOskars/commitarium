package conversations

import (
	"context"
	"slices"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// A call is the chat with speech at both ends: what the user says arrives as
// an ordinary message marked spoken, and the app reads her reply aloud as she
// writes it. She is the same assistant with the same tools; only how she
// words the reply changes, so the note rides with the message and her
// standing instructions stay as they are.

type spokenKey struct{}

// Spoken marks the message a request sends as said aloud on a call.
func Spoken(ctx context.Context) context.Context {
	return context.WithValue(ctx, spokenKey{}, true)
}

func spokenIn(ctx context.Context) bool {
	spoken, _ := ctx.Value(spokenKey{}).(bool)
	return spoken
}

// callManners is how a reply that will be heard differs from one read.
const callManners = `The user is on a voice call with you: they said this aloud, their words reached you through speech recognition, and your reply is read aloud to them as you write it. Answer the way you would speak on a phone call.

- Speak in plain sentences. No headings, lists, tables, code or links in what you say; nothing that only makes sense on a screen.
- Be brief by default, a few sentences, and let them ask for more. Give a real answer though: for a plan, a report or an explanation, say what it does and why, the steps in order and what you need from them, so they could decide without opening the chat. If they ask for all of it, say all of it, still as speech.
- Anything long or exact that you write (a plan, a file, a list of changes) still goes where it always does; tell them what it holds rather than reading its formatting.
- Before work that takes a while, say in a sentence what you are about to do, so they are not left in silence, and say so before you start work for them, since a word can be misheard. If what you heard makes no sense, ask rather than guess.
- Ask what you need to know aloud, one question at a time, and take the answer they say. Leave question cards out on a call: they cannot see or tap one while talking.
- When they ask you to end the call, or say goodbye, say goodbye in a few words and set hang_up; the call closes once you have said it. Never hang up on your own.
- You can do everything you can in the written chat. A card of yours that waits for their approval can be approved aloud: say what it does and ask, and when they clearly say yes, put its card ID in approve. A yes you are not sure you heard, or sure which card it was for, is not a yes: ask again. Cards marked "by a tap on the screen only" (closing or removing things, moving, access, Homelab, premium models) cannot be approved aloud; say that it waits on the screen.`

// userSays opens the user's words in a turn's prompt.
func userSays(spoken bool) string {
	if spoken {
		return callManners + "\n\nThe user says, aloud:\n"
	}
	return "The user says:\n"
}

// tapOnly says whether a card waiting for approval can be approved only by
// a tap, never by a word on a call: speech can be misheard, so what removes,
// closes or moves something, opens access, turns Homelab or costs more keeps
// the screen. A deploy the host sent back would move or drop an address.
func tapOnly(action Action) bool {
	if len(action.Premium) > 0 {
		return true
	}
	switch action.Type {
	case featureartifact.AssistantCloseWorkOrder, featureartifact.AssistantDropGoalItem,
		featureartifact.AssistantDeleteWorkspace, featureartifact.AssistantMoveProject,
		featureartifact.AssistantSetHomelab, featureartifact.AssistantSetAppAccess,
		featureartifact.AssistantInstallAuthentik, featureartifact.AssistantAddDomain,
		featureartifact.AssistantChangeModels:
		return true
	case featureartifact.AssistantSetAppsPage:
		return action.How == "off"
	case featureartifact.AssistantListOnAppsPage:
		return action.How == "hide"
	case featureartifact.AssistantDeployApp:
		return action.Result != ""
	}
	return false
}

// saidYesTo keeps, of the cards she says the user approved aloud, those that
// wait for approval and may be approved by voice.
func saidYesTo(actions []Action, ids []string) []string {
	var kept []string
	for _, action := range actions {
		if action.Status == ActionProposed && !action.Queued && !tapOnly(action) &&
			slices.Contains(ids, action.ID) && !slices.Contains(kept, action.ID) {
			kept = append(kept, action.ID)
		}
	}
	return kept
}
