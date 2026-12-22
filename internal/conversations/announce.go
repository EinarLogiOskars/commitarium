package conversations

import (
	"context"
	"fmt"
	"strings"
)

// The app's standing call speaks up when something lands
// (MAYKA_EVERYWHERE_PLAN.md, E-D8). The app tells her own chat what landed
// and she is woken for a turn, as other events wake her: so what she says
// is hers, in her chat and in her context, and "tell me more" has something
// to go on.

// maxAnnounced bounds what the call may tell her in one go.
const maxAnnounced = 2000

// toldOnCall is how she is to speak of what landed.
const toldOnCall = `The user is on a voice call with you, standing by while they do other things, and has not heard of this. Tell them now: your reply is read aloud to them at once. Open with a few words that get their attention, then say what happened in a sentence or two, in plain speech with nothing that only makes sense on a screen, and leave the detail for when they ask. Do no more than tell them, unless your say in the project already has you act on it.`

// Announce tells Mayka's own chat what landed while the user is on the
// standing call, and wakes her to say it.
func (service *Service) Announce(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxAnnounced {
		return fmt.Errorf("%w: nothing to announce", ErrInvalid)
	}
	if _, err := service.chatFor(InChat(ctx, OwnChat), TopLevel); err != nil {
		return err
	}
	stored, done, err := service.open(TopLevel, OwnChat)
	if err != nil {
		return err
	}
	now := service.now()
	stored.addEvent("Landed during the call: "+text, now)
	stored.PendingEvents = append(stored.PendingEvents, text+"\n  "+toldOnCall)
	stored.UpdatedAt = now
	err = service.write(stored)
	done()
	if err == nil {
		service.nudgeWatcher()
	}
	return err
}

// lastSaidTo is the message a turn's reply answers: the chat's last one,
// past the notes that landed while she worked.
func lastSaidTo(messages []Message) (Message, bool) {
	for index := len(messages) - 1; index >= 0; index-- {
		if message := messages[index]; message.Role != "event" {
			return message, true
		}
	}
	return Message{}, false
}
