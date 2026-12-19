package conversations

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// She keeps and drops memories with her turn: the user's own across
// projects, the project's here; the chat gets a line, and the next turn
// shows them (MAYKA_MEMORY_PLAN.md, Decision 5).
func TestHerTurnKeepsAndDropsMemories(t *testing.T) {
	state := "## This project: Calories"
	service, worker := newChangingService(t, &state)
	if _, err := service.Send(t.Context(), "prj_test", "Remember I like short replies, and that photos are optional.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Will do.",
		AssistantTurn: &featureartifact.AssistantTurn{Remember: []featureartifact.MemoryNote{
			{Title: "Prefers short replies", Scope: featureartifact.MemoryYou},
			{Title: "Photos are optional in v1", Detail: "Most meals are logged in a hurry.", Scope: featureartifact.MemoryHere},
		}},
	})
	conversation, err := service.Get(t.Context(), "prj_test")
	if err != nil {
		t.Fatal(err)
	}
	last := conversation.Messages[len(conversation.Messages)-1]
	if last.Role != "event" || !strings.Contains(last.Text, "Remembered: Prefers short replies; Photos are optional in v1.") {
		t.Fatalf("last message = %+v", last)
	}
	you, _ := service.Memories(t.Context(), YouMemory)
	here, _ := service.Memories(t.Context(), "prj_test")
	if len(you) != 1 || you[0].Title != "Prefers short replies" || len(here) != 1 || here[0].By != MemoryByMayka {
		t.Fatalf("you = %+v, here = %+v", you, here)
	}
	next := say(t, service, worker, "And?", "msg-2")
	part := turnPart(next)
	if !strings.Contains(part, "["+you[0].ID+"] Prefers short replies") ||
		!strings.Contains(part, "["+here[0].ID+"] Photos are optional in v1 — Most meals are logged in a hurry.") {
		t.Fatalf("the next turn does not show her memory: %q", part)
	}

	// Forgetting by ID drops it from whichever scope she sees holds it.
	if _, err := service.Send(t.Context(), "prj_test", "Forget the photos thing.", "msg-3"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Done.",
		AssistantTurn: &featureartifact.AssistantTurn{Forget: []string{here[0].ID}},
	})
	if _, err := service.Get(t.Context(), "prj_test"); err != nil {
		t.Fatal(err)
	}
	if here, _ := service.Memories(t.Context(), "prj_test"); len(here) != 0 {
		t.Fatalf("forgotten memory kept: %+v", here)
	}
	if you, _ := service.Memories(t.Context(), YouMemory); len(you) != 1 {
		t.Fatalf("the user's memory went too: %+v", you)
	}
}

// Another project sees the user's memories, never this one's.
func TestMemoriesStayInTheirScope(t *testing.T) {
	state := "## State"
	service, _ := newChangingService(t, &state)
	if _, err := service.keep(YouMemory, featureartifact.MemoryNote{Title: "Prefers dark themes"}, "", MemoryByMayka); err != nil {
		t.Fatal(err)
	}
	if _, err := service.keep("prj_test", featureartifact.MemoryNote{Title: "Calories uses kJ"}, "", MemoryByMayka); err != nil {
		t.Fatal(err)
	}
	other := service.memoryIndex(t.Context(), "prj_todo")
	if !strings.Contains(other, "Prefers dark themes") || strings.Contains(other, "kJ") {
		t.Fatalf("another project's memory = %q", other)
	}
	top := service.memoryIndex(t.Context(), TopLevel)
	if !strings.Contains(top, "Prefers dark themes") || strings.Contains(top, "kJ") {
		t.Fatalf("the top level's memory = %q", top)
	}
	// The same fact twice is kept once, and the user's edit names its ID.
	again, _ := service.keep("prj_test", featureartifact.MemoryNote{Title: "calories uses kJ", Detail: "Not kcal."}, "", MemoryByMayka)
	if memories, _ := service.Memories(t.Context(), "prj_test"); len(memories) != 1 || again.Detail != "Not kcal." {
		t.Fatalf("memories = %+v", memories)
	}
	if _, err := service.SaveMemory(t.Context(), "prj_test", "mem_none", "Nothing", ""); err != ErrMemoryNotFound {
		t.Fatalf("editing a memory that is not kept: %v", err)
	}
	edited, err := service.SaveMemory(t.Context(), "prj_test", again.ID, "Calories shows kJ and kcal", "")
	if err != nil || edited.By != MemoryByUser || edited.Title != "Calories shows kJ and kcal" {
		t.Fatalf("edited = %+v err=%v", edited, err)
	}
	if err := service.DeleteMemory(t.Context(), "prj_test", again.ID); err != nil {
		t.Fatal(err)
	}
}

// Memories about work that closes are marked to review.
func TestMemoriesAboutClosedWorkAreMarkedToReview(t *testing.T) {
	state := "## State"
	service, _ := newChangingService(t, &state)
	if _, err := service.keep("prj_test", featureartifact.MemoryNote{Title: "Sync waits on the API", About: "fea_sync"}, "", MemoryByMayka); err != nil {
		t.Fatal(err)
	}
	service.reviewClosed("prj_test", map[string]bool{"fea_sync": true})
	memories, _ := service.Memories(t.Context(), "prj_test")
	if len(memories) != 1 || !memories[0].Review ||
		!strings.Contains(service.memoryIndex(t.Context(), "prj_test"), "(to review: its work closed)") {
		t.Fatalf("memories = %+v", memories)
	}
}

// The librarian reads ten turns of talk, writes the handover note a new
// session starts from, and decides her memory (Decisions 4 and 6).
func TestTheLibrarianKeepsTheHandoverAndMemory(t *testing.T) {
	state := "## State"
	service, worker := newChangingService(t, &state)
	photos, err := service.keep("prj_test", featureartifact.MemoryNote{Title: "Photos are required"}, "", MemoryByMayka)
	if err != nil {
		t.Fatal(err)
	}
	for turn := range 9 {
		say(t, service, worker, fmt.Sprintf("Point %d", turn), fmt.Sprintf("msg-%d", turn))
	}
	service.tendLibrary(t.Context(), "prj_test")
	if stored, _ := service.read("prj_test"); stored.Librarian != nil {
		t.Fatal("the librarian started before ten turns of talk")
	}
	say(t, service, worker, "We dropped photos after all.", "msg-last")
	puts := len(worker.puts)
	service.tendLibrary(t.Context(), "prj_test")
	if len(worker.puts) != puts+1 {
		t.Fatal("the librarian did not start")
	}
	read := worker.puts[len(worker.puts)-1]
	if read.Assignment.Role != workerhttp.RoleConsultant || !read.NoProviderMemory || read.SystemPrompt != "" ||
		!strings.Contains(read.Instructions, "user: We dropped photos after all.") ||
		!strings.Contains(read.Instructions, "["+photos.ID+"] Photos are required") {
		t.Fatalf("librarian request = %+v", read)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: "```json\n" + `{"handover": "Photos were dropped; next is the meal log.", "memories": [` +
			`{"action": "update", "id": "` + photos.ID + `", "title": "Photos were dropped", "detail": "Too slow to log.", "scope": "here", "about": ""},` +
			`{"action": "add", "id": "", "title": "Works in short sessions", "detail": "", "scope": "you", "about": ""}]}` + "\n```",
	})
	service.tendLibrary(t.Context(), "prj_test")
	stored, err := service.read("prj_test")
	if err != nil || stored.Librarian != nil || stored.Handover == nil ||
		stored.Handover.Text != "Photos were dropped; next is the meal log." || stored.Handover.UpTo != len(stored.Messages) {
		t.Fatalf("after the read: %+v / %+v err=%v", stored.Librarian, stored.Handover, err)
	}
	here, _ := service.Memories(t.Context(), "prj_test")
	you, _ := service.Memories(t.Context(), YouMemory)
	if len(here) != 1 || here[0].Title != "Photos were dropped" || len(you) != 1 || you[0].By != MemoryByLibrarian {
		t.Fatalf("here = %+v, you = %+v", here, you)
	}

	// A new session starts from the note.
	stored.SessionTurns = maxSessionTurns
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	fresh := say(t, service, worker, "Where were we?", "msg-fresh")
	if !strings.Contains(turnPart(fresh), "from its handover note") ||
		!strings.Contains(turnPart(fresh), "Photos were dropped; next is the meal log.") {
		t.Fatalf("a new session's turn = %q", turnPart(fresh))
	}
}

// A chat that rests reads what it has, however little; a failed read waits
// before the next, and after a few the stretch counts as read.
func TestTheLibrarianReadsARestingChatAndMovesOnAfterFailing(t *testing.T) {
	state := "## State"
	service, worker := newChangingService(t, &state)
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	say(t, service, worker, "One thing.", "msg-1")
	service.tendLibrary(t.Context(), "prj_test")
	if stored, _ := service.read("prj_test"); stored.Librarian != nil {
		t.Fatal("the librarian read a chat still in use")
	}
	for try := range maxLibrarianTries {
		now = now.Add(librarianIdle + librarianBackOff)
		service.tendLibrary(t.Context(), "prj_test")
		if stored, _ := service.read("prj_test"); stored.Librarian == nil {
			t.Fatalf("try %d: the librarian did not read the resting chat", try+1)
		}
		worker.finish(workerhttp.TerminalResult{
			Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "not json",
		})
		service.tendLibrary(t.Context(), "prj_test")
		// Right after a failure it waits.
		puts := len(worker.puts)
		service.tendLibrary(t.Context(), "prj_test")
		if len(worker.puts) != puts {
			t.Fatal("the librarian did not wait after failing")
		}
	}
	stored, _ := service.read("prj_test")
	if stored.Handover == nil || stored.Handover.UpTo != len(stored.Messages) || stored.Handover.Text != "" {
		t.Fatalf("after failing: %+v", stored.Handover)
	}
}

// A chat moved with its earlier talk deleted loses its note, so nothing from
// the deleted talk is remembered.
func TestTalkThatIsDeletedLeavesNoNote(t *testing.T) {
	stored := record{Conversation: Conversation{Scope: "prj_test", Chat: MainChat}}
	stored.Handover = &Handover{Text: "About something else.", UpTo: 4}
	stored.Librarian = &librarianRun{SessionID: "lib_x"}
	_, chat := stored.split()
	if chat.Handover == nil || chat.Librarian == nil {
		t.Fatal("split lost the librarian's state")
	}
}

func TestLibrarianTalkFitsItsBudget(t *testing.T) {
	var messages []Message
	for range 30 {
		messages = append(messages, Message{Role: "user", Text: strings.Repeat("x", maxLibrarianMessage+100)})
	}
	talk, upTo := librarianTalk(messages, 2)
	if upTo <= 2 || upTo >= len(messages) || len(talk) > maxLibrarianBytes {
		t.Fatalf("upTo = %d, len = %d", upTo, len(talk))
	}
}

// During a turn she looks up what she remembers and what was said in her
// chats, never another project's.
func TestSheLooksUpHerMemoryAndChats(t *testing.T) {
	state := "## State"
	service, worker := newChangingService(t, &state)
	say(t, service, worker, "Let's drop the barcode scanner, it is too slow.", "msg-1")
	if _, err := service.keep("prj_test", featureartifact.MemoryNote{Title: "Barcode scanner dropped", Detail: "Too slow."}, "", MemoryByMayka); err != nil {
		t.Fatal(err)
	}
	if _, err := service.keep("prj_other", featureartifact.MemoryNote{Title: "Barcode labels for the shop"}, "", MemoryByMayka); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Why no scanner?", "msg-2"); err != nil {
		t.Fatal(err)
	}
	stored, _ := service.read("prj_test")
	found, err := service.LookUp(t.Context(), stored.AttemptID, "barcode scanner")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, "Barcode scanner dropped — Too slow.") ||
		!strings.Contains(found, "the user said:\n  Let's drop the barcode scanner, it is too slow.") ||
		strings.Contains(found, "shop") {
		t.Fatalf("found = %q", found)
	}
	if nothing, _ := service.LookUp(t.Context(), stored.AttemptID, "kubernetes"); !strings.Contains(nothing, "Nothing") {
		t.Fatalf("nothing = %q", nothing)
	}
	if _, err := service.LookUp(t.Context(), "asc_gone:turn:9", "barcode"); err != ErrNotHerTurn {
		t.Fatalf("a turn that ended: %v", err)
	}
}

// Two chats ready in one scope are read one after the other, the second
// against the memory the first left.
func TestTheLibrarianReadsOneChatOfAScopeAtATime(t *testing.T) {
	state := "## State"
	service, worker := newChangingService(t, &state)
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	say(t, service, worker, "Deploy only when I ask.", "msg-1")
	other, err := service.CreateChat(t.Context(), "prj_test", "Other")
	if err != nil {
		t.Fatal(err)
	}
	ctx := InChat(t.Context(), other.Chat)
	if _, err := service.Send(ctx, "prj_test", "Also deploy only when I ask.", "msg-2"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Noted."})
	if _, err := service.Get(ctx, "prj_test"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(librarianIdle + time.Minute)
	puts := len(worker.puts)
	service.tendLibrary(t.Context(), "prj_test")
	if len(worker.puts) != puts+1 {
		t.Fatalf("reads started = %d, want 1", len(worker.puts)-puts)
	}
	worker.finish(workerhttp.TerminalResult{
		Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded,
		Summary: `{"handover": "Deploys wait for the user.", "memories": [{"action": "add", "id": "", "title": "Deploy only when asked", "detail": "", "scope": "here", "about": ""}]}`,
	})
	service.tendLibrary(t.Context(), "prj_test")
	if len(worker.puts) != puts+2 {
		t.Fatalf("the second chat's read did not start after the first: %d", len(worker.puts)-puts)
	}
	if !strings.Contains(worker.puts[len(worker.puts)-1].Instructions, "Deploy only when asked") {
		t.Fatal("the second read does not see the first's memory")
	}
}
