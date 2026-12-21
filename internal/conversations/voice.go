package conversations

import "context"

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
- You can do everything you can in the written chat. What needs their approval still needs it on the screen; say that it is waiting there.`

// userSays opens the user's words in a turn's prompt.
func userSays(spoken bool) string {
	if spoken {
		return callManners + "\n\nThe user says, aloud:\n"
	}
	return "The user says:\n"
}
