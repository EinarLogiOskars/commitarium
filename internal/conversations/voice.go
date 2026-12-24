package conversations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/redact"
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
- They hear your words as you write them, and nothing while you think, look things up or write out work orders and other actions: on a call that is silence, and a long one when you start work. Your message is the first thing you write in a reply, before its actions, so it is heard while you write the rest: open it with what you are about to do. And whenever a turn will use a tool before the reply, first write one short plain sentence as ordinary text, or say it with the say tool ("Whole week it is, I'm setting that up now."). It is spoken at once, while you work. After a long step, another short line the same way. Then give your answer as the message, without repeating what you already said. A turn you can answer at once needs none of this: just answer.
- The user sees a picture of the call: you in the middle and their projects around you. It stays as it is unless you choose otherwise. When this reply is about one project, put its ID in show and the picture turns to it and names it while you speak; set show_inside too when you are working in it or talking about its work, and it opens there. Leave show empty when you talk about several projects, list them, or about anything general: a project lit up says you are about to talk about it or work in it.
- Say so before you start work for them, since a word can be misheard.
- Ask what you need to know aloud, one question at a time, and take the answer they say. Leave question cards out on a call: they cannot see or tap one while talking.
- Speech recognition mishears, often badly: a word swapped for one that sounds like it, a "can" heard as "can't", the end of a sentence lost. Read what arrived for what they most likely said, by its sound and by what you were just talking about, and go with that when it is clear enough. Ask again only when you cannot tell, or when acting on a wrong guess would matter.
- When they ask you to end the call, close it or hang up, or say goodbye, say goodbye in a few words and set hang_up; the call closes once you have said it. Whenever you say goodbye yourself, set hang_up: a goodbye with the line left open leaves them talking to nobody. Never end a call they have not ended.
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
// VoiceOn is the Settings.Voice of a server that speaks and listens itself.
// It is off until the user turns it on: the voice service is a large
// download a server only takes when it is wanted.
const VoiceOn = "on"

// HearingModels are the recognition models a server may listen with,
// smallest first (docker/voice/server.py holds the same list). A larger one
// hears better and takes longer and more memory.
var HearingModels = []string{"tiny.en", "base.en", "small.en", "medium.en", "large-v3-turbo", "large-v3"}

// VoiceEngines are the experimental voices a server with a graphics card may
// speak with in place of Kokoro (docker/voice/server.py holds the same
// names): Chatterbox's Turbo model and its smaller Nano.
var VoiceEngines = []string{"chatterbox", "chatterbox-nano"}

// VoiceEngine is the experimental voice the user chose, or "" for Kokoro. It
// speaks only on the graphics card, so without the card asked for it is "".
func (service *Service) VoiceEngine(ctx context.Context) string {
	settings, err := service.storedSettings(ctx)
	if err != nil || settings.Voice != VoiceOn || !settings.VoiceCard {
		return ""
	}
	return settings.VoiceEngine
}

// VoiceChoice is what the user chose for the server's own voice: whether it
// is off, the recognition model it listens with (empty: its own), and
// whether it is to run on the server's graphics card.
func (service *Service) VoiceChoice(ctx context.Context) (off bool, hearing string, card bool) {
	settings, err := service.storedSettings(ctx)
	if err != nil {
		return true, "", false
	}
	return settings.Voice != VoiceOn, settings.Hearing, settings.VoiceCard
}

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

// maxSaid and maxSaidBytes bound what she says aloud during one turn.
const (
	maxSaid      = 12
	maxSaidBytes = 400
)

// SayAloud takes a sentence Mayka says with her tool while she works on the
// turn with this attempt. On a call the app says it at once; it is kept only
// while the turn runs, as her activity is. Her answer tells her what became
// of it.
func (service *Service) SayAloud(attemptID, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxSaidBytes {
		return "", fmt.Errorf("%w: say one short sentence", ErrInvalid)
	}
	scope, chat, err := service.chatOfAttempt(attemptID)
	if err != nil {
		return "", err
	}
	stored, err := service.readChat(scope, chat)
	if err != nil {
		return "", err
	}
	if last := len(stored.Messages); last == 0 || stored.Messages[last-1].Role != "user" || !stored.Messages[last-1].Spoken {
		return "The user is not on a call: nothing was said. Put it in your message.", nil
	}
	service.activityMu.Lock()
	defer service.activityMu.Unlock()
	live, ok := service.activity[stored.idPart()]
	if !ok || live.attemptID != attemptID {
		if service.activity == nil {
			service.activity = map[string]liveActivity{}
		}
		live = liveActivity{attemptID: attemptID}
	}
	if len(live.said) >= maxSaid {
		return "You have said enough for one turn; finish with your message.", nil
	}
	live.said = append(slices.Clone(live.said), redact.Secrets(text))
	service.activity[stored.idPart()] = live
	return "Said.", nil
}
