package conversations

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// leftWorkspaceKeep is how old a working directory no chat names must be to
// go, by when the directory itself last changed (an entry added or removed
// at its top; work deeper inside does not count). That is enough for what
// it guards: a new provider session's directory is made a moment before its
// chat is written, and must not be taken for one that was left. It is not a
// promise that a left directory waits a day.
const leftWorkspaceKeep = 24 * time.Hour

// sessionWorkspace matches the working directories conversationID names.
var sessionWorkspace = regexp.MustCompile(`^asc_[0-9a-f]{24}$`)

// RemoveLeftWorkspaces deletes the working directories of provider sessions
// no chat is in any more. Each session of a chat works in its own checkout
// of the project, and a chat starts a new session every maxSessionTurns
// turns, when its agent or model changes, and after a failed turn; it never
// returns to an earlier one, and a deleted chat has none. Those checkouts
// would otherwise stay for good, one more for every thirty turns.
//
// A directory is only removed when every chat could be read, none of them
// is in the session it belongs to or about to enter the next, and it was
// not made within the last day. The chats themselves are never touched.
func (service *Service) RemoveLeftWorkspaces(ctx context.Context) error {
	entries, err := os.ReadDir(service.config.WorkspaceRoot)
	if err != nil {
		return ErrUnavailable
	}
	var candidates []string
	cutoff := service.now().Add(-leftWorkspaceKeep)
	for _, entry := range entries {
		if !entry.IsDir() || !sessionWorkspace.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
			candidates = append(candidates, entry.Name())
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	// Read after the directories were listed: a session entered since then
	// has a directory too new to be a candidate.
	current, err := service.currentWorkspaces()
	if err != nil {
		return err
	}
	for _, id := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if current[id] {
			continue
		}
		service.dropSiblings(ctx, id)
		if err := os.RemoveAll(filepath.Join(service.config.WorkspaceRoot, id)); err != nil {
			log.Printf("remove the left working directory %s: %v", id, err)
		}
	}
	return nil
}

// currentWorkspaces names the working directory of every chat's provider
// session, and of the session each would enter next. It fails when the
// chats of any project or workspace cannot be read, so that nothing is
// removed on a partial picture.
func (service *Service) currentWorkspaces() (map[string]bool, error) {
	if _, err := os.ReadDir(filepath.Join(service.config.Root, "conversations")); err != nil {
		return nil, ErrUnavailable
	}
	current := map[string]bool{}
	for _, scope := range service.storedScopes(func(string) bool { return true }) {
		if !scopePattern.MatchString(scope) {
			// Chats stored some way this does not know.
			return nil, ErrUnavailable
		}
		chats, err := service.chatsOf(scope)
		if err != nil {
			return nil, err
		}
		for _, chat := range chats {
			part := join(sharedState{Scope: scope}, chat).idPart()
			current[conversationID(part, chat.Session)] = true
			current[conversationID(part, chat.Session+1)] = true
		}
	}
	return current, nil
}
