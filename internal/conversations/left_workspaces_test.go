package conversations

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

func workspaceExists(service *Service, id string) bool {
	info, err := os.Stat(filepath.Join(service.config.WorkspaceRoot, id))
	return err == nil && info.IsDir()
}

// ageWorkspace makes a working directory one nothing changed for days.
func ageWorkspace(t *testing.T, service *Service, id string) {
	t.Helper()
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(filepath.Join(service.config.WorkspaceRoot, id), old, old); err != nil {
		t.Fatal(err)
	}
}

func TestAWorkingDirectoryGoesOnceNoChatIsInItsSession(t *testing.T) {
	service, worker := newTestService(t)
	ctx := t.Context()
	done := workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Hi."}
	if _, err := service.Send(ctx, "prj_test", "First", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(done)
	stored, unlock, err := service.open("prj_test", MainChat)
	if err != nil {
		t.Fatal(err)
	}
	first := conversationID(stored.idPart(), stored.Session)
	second := conversationID(stored.idPart(), stored.Session+1)
	stored.SessionTurns = maxSessionTurns
	if err := service.write(stored); err != nil {
		t.Fatal(err)
	}
	unlock()
	// Other work in the same place, old as well, is not the chats' to remove.
	others := []string{"wsp_fea_one", "tsk_0123456789abcdef01234567", "asc_not-a-session"}
	for _, other := range others {
		if err := os.MkdirAll(filepath.Join(service.config.WorkspaceRoot, other), 0o700); err != nil {
			t.Fatal(err)
		}
		ageWorkspace(t, service, other)
	}

	// The chat is still in its first session: old as it is, it stays.
	ageWorkspace(t, service, first)
	if err := service.RemoveLeftWorkspaces(ctx); err != nil {
		t.Fatal(err)
	}
	if !workspaceExists(service, first) {
		t.Fatal("the working directory of the chat's session was removed")
	}

	// The next turn starts a new session and leaves the first behind.
	if _, err := service.Send(ctx, "prj_test", "Second", "msg-2"); err != nil {
		t.Fatal(err)
	}
	worker.finish(done)
	if !workspaceExists(service, second) {
		t.Fatal("the new session has no working directory")
	}
	// Left a moment ago: it waits a day.
	now := time.Now()
	if err := os.Chtimes(filepath.Join(service.config.WorkspaceRoot, first), now, now); err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveLeftWorkspaces(ctx); err != nil {
		t.Fatal(err)
	}
	if !workspaceExists(service, first) {
		t.Fatal("a working directory changed today was removed")
	}
	ageWorkspace(t, service, first)
	ageWorkspace(t, service, second)
	if err := service.RemoveLeftWorkspaces(ctx); err != nil {
		t.Fatal(err)
	}
	if workspaceExists(service, first) {
		t.Fatal("the left session's working directory stays")
	}
	if !workspaceExists(service, second) {
		t.Fatal("the working directory of the chat's session was removed")
	}
	for _, other := range others {
		if !workspaceExists(service, other) {
			t.Fatalf("%s was removed", other)
		}
	}

	// A deleted chat has no session; another chat keeps the project's chats.
	if _, err := service.CreateChat(ctx, "prj_test", "Other"); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteChat(ctx, "prj_test", MainChat); err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveLeftWorkspaces(ctx); err != nil {
		t.Fatal(err)
	}
	if workspaceExists(service, second) {
		t.Fatal("a deleted chat's working directory stays")
	}
}

func TestNoWorkingDirectoryGoesWhileAChatCannotBeRead(t *testing.T) {
	service, worker := newTestService(t)
	ctx := t.Context()
	if _, err := service.Send(ctx, "prj_test", "First", "msg-1"); err != nil {
		t.Fatal(err)
	}
	worker.finish(workerhttp.TerminalResult{Outcome: workerhttp.OutcomeCompleted, Disposition: workerhttp.DispositionSucceeded, Summary: "Hi."})
	left := "asc_0123456789abcdef01234567"
	if err := os.MkdirAll(filepath.Join(service.config.WorkspaceRoot, left), 0o700); err != nil {
		t.Fatal(err)
	}
	ageWorkspace(t, service, left)
	if err := os.WriteFile(service.chatPath("prj_test", MainChat), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveLeftWorkspaces(ctx); err == nil {
		t.Fatal("an unreadable chat was passed over")
	}
	if !workspaceExists(service, left) {
		t.Fatal("a working directory was removed on a partial picture")
	}
}
