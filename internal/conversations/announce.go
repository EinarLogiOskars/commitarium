package conversations

import (
	"context"
	"fmt"
	"strings"
)

// The app's standing call speaks up when something lands
// (MAYKA_EVERYWHERE_PLAN.md, E-D8): a line of the app's own, in her voice,
// with no turn of hers. It is kept in her own chat as hers, so the user can
// read it back, and told to her with the next thing the user says, so she
// knows what "tell me more" is about.

// maxAnnounced bounds a line the call may record.
const maxAnnounced = 2000

// Announce records in Mayka's own chat a line the standing call said.
func (service *Service) Announce(ctx context.Context, text string) (Conversation, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxAnnounced {
		return Conversation{}, fmt.Errorf("%w: nothing to announce", ErrInvalid)
	}
	if _, err := service.chatFor(InChat(ctx, OwnChat), TopLevel); err != nil {
		return Conversation{}, err
	}
	stored, done, err := service.open(TopLevel, OwnChat)
	if err != nil {
		return Conversation{}, err
	}
	defer done()
	now := service.now()
	stored.Messages = append(stored.Messages, Message{
		ID: messageID(stored, len(stored.Messages)), Role: "assistant", Text: text, Announced: true, OccurredAt: now,
	})
	stored.UpdatedAt = now
	if err := service.write(stored); err != nil {
		return Conversation{}, err
	}
	return stored.Conversation, nil
}

// announcedSince opens the user's turn with what the call said since her
// last turn: the announced lines at the end of the chat, before the user's
// new message. "" when there were none.
func announcedSince(messages []Message) string {
	var said []string
	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		if message.Role == "event" {
			continue
		}
		if message.Role != "assistant" || !message.Announced {
			break
		}
		said = append([]string{message.Text}, said...)
	}
	if len(said) == 0 {
		return ""
	}
	return "Since your last turn the call told the user this aloud, in your voice and by itself; it shows in " +
		"the chat as yours, and what the user says next may be about it:\n- " + strings.Join(said, "\n- ")
}
