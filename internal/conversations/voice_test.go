package conversations

import (
	"strings"
	"testing"
)

// A message said on a call reaches her with how to answer aloud; a written
// one in the same chat does not.
func TestASpokenMessageBringsCallManners(t *testing.T) {
	service, worker := newTestService(t)
	conversation, err := service.Send(Spoken(t.Context()), TopLevel, "How is the build going?", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if !conversation.Messages[0].Spoken {
		t.Fatal("the message is not marked spoken")
	}
	if len(worker.puts) != 1 {
		t.Fatalf("puts = %d", len(worker.puts))
	}
	prompt := worker.puts[0].Instructions
	if !strings.Contains(prompt, "on a voice call") ||
		!strings.Contains(prompt, "The user says, aloud:\nHow is the build going?") {
		t.Fatalf("the prompt does not say it was spoken:\n%s", prompt)
	}
	if strings.Contains(worker.puts[0].SystemPrompt, "on a voice call") {
		t.Fatal("the call manners are in her standing instructions")
	}
}

func TestAWrittenMessageBringsNoCallManners(t *testing.T) {
	service, worker := newTestService(t)
	conversation, err := service.Send(t.Context(), TopLevel, "How is the build going?", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if conversation.Messages[0].Spoken || strings.Contains(worker.puts[0].Instructions, "on a voice call") {
		t.Fatal("a written message is treated as spoken")
	}
}
