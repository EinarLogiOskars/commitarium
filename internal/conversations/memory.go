package conversations

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Mayka's memory (MAYKA_MEMORY_PLAN.md, Decision 5): short facts she keeps
// across chats and sessions, in three scopes: the user's own (YouMemory),
// across every project; a workspace's; and a project's. Memory holds only
// what nothing else records: work orders, the vision, the code and the
// project's decision records are read from the source.

// YouMemory is the scope of what Mayka remembers about the user.
const YouMemory = "you"

const (
	// maxMemories bounds one scope's memories; past it the oldest go.
	maxMemories = 80
	// maxMemoryIndexBytes bounds what a turn shows of the memories.
	maxMemoryIndexBytes = 10 * 1024
)

// Memory is one fact Mayka keeps.
type Memory struct {
	ID     string `json:"id"`
	Scope  string `json:"scope"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	// About is the work order it concerns; once that closes the memory is
	// marked for review.
	About string `json:"about,omitempty"`
	// Chat is the chat it came from, and By who kept it: mayka, the
	// librarian, or the user (edited on the memory page).
	Chat      string    `json:"chat,omitempty"`
	By        string    `json:"by"`
	Review    bool      `json:"review,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

const (
	MemoryByMayka     = "mayka"
	MemoryByLibrarian = "librarian"
	MemoryByUser      = "user"
)

type memoryFile struct {
	Next     int      `json:"next"`
	Memories []Memory `json:"memories"`
}

// newMemoryID names a memory uniquely across scopes, so forgetting one by
// its ID never drops another scope's.
func newMemoryID() string {
	return "mem_" + strings.ToLower(rand.Text()[:10])
}

// memoryLocks orders writes to each scope's memory file.
var memoryLocks sync.Map

func memoryLock(path string) *sync.Mutex {
	lock, _ := memoryLocks.LoadOrStore(path, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// ErrMemoryNotFound is a memory that is not kept, or not in that scope.
var ErrMemoryNotFound = errors.New("memory not found")

func (service *Service) memoryPath(scope string) string {
	return filepath.Join(service.config.Root, "memory", scope+".json")
}

func validMemoryScope(scope string) bool {
	return scope == YouMemory || inProject(scope) || IsGroup(scope)
}

// Memories are a scope's memories, newest first.
func (service *Service) Memories(_ context.Context, scope string) ([]Memory, error) {
	if !validMemoryScope(scope) {
		return nil, ErrNotFound
	}
	stored, err := readMemoryFile(service.memoryPath(scope))
	if err != nil {
		return nil, err
	}
	memories := slices.Clone(stored.Memories)
	slices.SortStableFunc(memories, func(a, b Memory) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return memories, nil
}

func readMemoryFile(path string) (memoryFile, error) {
	encoded, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return memoryFile{}, nil
	}
	if err != nil {
		return memoryFile{}, ErrUnavailable
	}
	var stored memoryFile
	if err := json.Unmarshal(encoded, &stored); err != nil {
		return memoryFile{}, ErrUnavailable
	}
	return stored, nil
}

// changeMemories changes a scope's memories under its lock.
func (service *Service) changeMemories(scope string, change func(*memoryFile) error) error {
	if !validMemoryScope(scope) {
		return ErrNotFound
	}
	path := service.memoryPath(scope)
	lock := memoryLock(path)
	lock.Lock()
	defer lock.Unlock()
	stored, err := readMemoryFile(path)
	if err != nil {
		return err
	}
	if err := change(&stored); err != nil {
		return err
	}
	if len(stored.Memories) > maxMemories {
		// The oldest give way.
		slices.SortStableFunc(stored.Memories, func(a, b Memory) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		stored.Memories = stored.Memories[:maxMemories]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ErrUnavailable
	}
	return writeJSON(path, stored)
}

// keep adds a memory to scope, or replaces the one with note.ID there. It
// returns the memory as kept.
func (service *Service) keep(scope string, note featureartifact.MemoryNote, chat, by string) (Memory, error) {
	now := service.now()
	var kept Memory
	err := service.changeMemories(scope, func(stored *memoryFile) error {
		if note.ID != "" {
			for index := range stored.Memories {
				memory := &stored.Memories[index]
				if memory.ID != note.ID {
					continue
				}
				memory.Title, memory.Detail = note.Title, note.Detail
				// The memory page edits words, not what the memory concerns.
				if by != MemoryByUser {
					memory.About = note.About
				}
				memory.Review, memory.UpdatedAt = false, now
				if by == MemoryByUser {
					memory.By = by
				}
				kept = *memory
				return nil
			}
			if by == MemoryByUser {
				return ErrMemoryNotFound
			}
		}
		// The same fact kept twice is kept once.
		for index := range stored.Memories {
			memory := &stored.Memories[index]
			if strings.EqualFold(memory.Title, note.Title) {
				if note.Detail != "" {
					memory.Detail = note.Detail
				}
				memory.About, memory.Review, memory.UpdatedAt = note.About, false, now
				kept = *memory
				return nil
			}
		}
		stored.Next++
		kept = Memory{
			ID: newMemoryID(), Scope: scope, Title: note.Title, Detail: note.Detail,
			About: note.About, Chat: chat, By: by, CreatedAt: now, UpdatedAt: now,
		}
		stored.Memories = append(stored.Memories, kept)
		return nil
	})
	return kept, err
}

// forget drops a memory from scope; it reports whether one was kept.
func (service *Service) forget(scope, id string) (Memory, bool, error) {
	var dropped Memory
	found := false
	err := service.changeMemories(scope, func(stored *memoryFile) error {
		index := slices.IndexFunc(stored.Memories, func(memory Memory) bool { return memory.ID == id })
		if index < 0 {
			return nil
		}
		dropped, found = stored.Memories[index], true
		stored.Memories = slices.Delete(stored.Memories, index, index+1)
		return nil
	})
	return dropped, found, err
}

// SaveMemory is the user's edit on the memory page: a new memory when id is
// empty, else that one changed.
func (service *Service) SaveMemory(_ context.Context, scope, id, title, detail string) (Memory, error) {
	notes := featureartifact.NormalizeMemories([]featureartifact.MemoryNote{{ID: id, Title: title, Detail: detail}})
	if len(notes) == 0 {
		return Memory{}, ErrInvalidMemory
	}
	return service.keep(scope, notes[0], "", MemoryByUser)
}

// ErrInvalidMemory is a memory without a title.
var ErrInvalidMemory = errors.New("a memory needs a title")

// DeleteMemory is the user dropping a memory on the memory page.
func (service *Service) DeleteMemory(_ context.Context, scope, id string) error {
	_, found, err := service.forget(scope, id)
	if err == nil && !found {
		return ErrMemoryNotFound
	}
	return err
}

// memoryScopes are the scopes a chat in scope sees, its own first after the
// user's: the user's alone at the top level; a project's with its
// workspace's; a workspace's with its projects'.
func (service *Service) memoryScopes(ctx context.Context, scope string) []string {
	scopes := []string{YouMemory}
	switch {
	case inProject(scope):
		scopes = append(scopes, scope)
		if current, err := service.config.Projects.GetByID(ctx, scope); err == nil && current.GroupID != "" {
			scopes = append(scopes, current.GroupID)
		}
	case IsGroup(scope):
		scopes = append(scopes, scope)
		if projects, err := service.config.Projects.List(ctx); err == nil {
			for _, member := range projects {
				if member.GroupID == scope {
					scopes = append(scopes, member.ID)
				}
			}
		}
	}
	return scopes
}

// keepTurnMemories keeps and drops what her turn said to, in the scopes the
// chat sees, and returns a line for the chat saying so.
func (service *Service) keepTurnMemories(ctx context.Context, stored record, turn *featureartifact.AssistantTurn, by string) string {
	if turn == nil || (len(turn.Remember) == 0 && len(turn.Forget) == 0) {
		return ""
	}
	var kept, dropped []string
	for _, note := range turn.Remember {
		scope := stored.Scope
		if note.Scope == featureartifact.MemoryYou || stored.Scope == TopLevel {
			scope = YouMemory
		}
		if note.ID != "" && !strings.HasPrefix(note.ID, "mem_") {
			note.ID = ""
		}
		if note.ID != "" {
			// An ID names a memory in one of the scopes she sees.
			if owner := service.memoryOwner(ctx, stored.Scope, note.ID, note.Scope); owner != "" {
				scope = owner
			} else {
				note.ID = ""
			}
		}
		memory, err := service.keep(scope, note, stored.Chat, by)
		if err != nil {
			continue
		}
		kept = append(kept, memory.Title)
	}
	for _, id := range turn.Forget {
		for _, scope := range service.memoryScopes(ctx, stored.Scope) {
			if memory, found, err := service.forget(scope, id); err == nil && found {
				dropped = append(dropped, memory.Title)
				break
			}
		}
	}
	var lines []string
	if len(kept) > 0 {
		lines = append(lines, "Remembered: "+strings.Join(kept, "; ")+".")
	}
	if len(dropped) > 0 {
		lines = append(lines, "Forgot: "+strings.Join(dropped, "; ")+".")
	}
	return strings.Join(lines, " ")
}

// memoryOwner is the scope holding the memory id among those a chat in scope
// sees, preferring the user's for a note about them; "" when none does.
func (service *Service) memoryOwner(ctx context.Context, scope, id, noteScope string) string {
	scopes := service.memoryScopes(ctx, scope)
	if noteScope != featureartifact.MemoryYou {
		scopes = append(scopes[1:], YouMemory)
	}
	for _, candidate := range scopes {
		if stored, err := readMemoryFile(service.memoryPath(candidate)); err == nil &&
			slices.ContainsFunc(stored.Memories, func(memory Memory) bool { return memory.ID == id }) {
			return candidate
		}
	}
	return ""
}

// memoryIndex is what a turn shows of the memories a chat in scope sees, as
// a state section, so a session sees only what changed in it, as with the
// rest of the state. Newest first; past the limit, older ones show only
// their titles, then none.
func (service *Service) memoryIndex(ctx context.Context, scope string) string {
	var builder strings.Builder
	builder.WriteString("## What you remember\n")
	builder.WriteString("Facts you kept across chats and sessions (remember to add or replace one by its ID, forget to " +
		"drop one). Check one against the source when it matters; a memory marked to review concerns work that has closed.\n")
	shown := false
scopes:
	for index, memoryScope := range service.memoryScopes(ctx, scope) {
		memories, err := service.Memories(ctx, memoryScope)
		if err != nil || len(memories) == 0 {
			continue
		}
		shown = true
		switch {
		case memoryScope == YouMemory:
			builder.WriteString("### About the user (theirs across every project)\n")
		case index == 1:
			builder.WriteString("### Here\n")
		default:
			builder.WriteString(fmt.Sprintf("### %s\n", service.scopeName(ctx, memoryScope)))
		}
		for _, memory := range memories {
			line := fmt.Sprintf("- [%s] %s", memory.ID, memory.Title)
			if memory.Review {
				line += " (to review: its work closed)"
			}
			if memory.Detail != "" && builder.Len()+len(line)+len(memory.Detail) < maxMemoryIndexBytes*3/4 {
				line += " — " + strings.Join(strings.Fields(memory.Detail), " ")
			}
			line += " (" + memory.UpdatedAt.Format("2 Jan") + ")"
			if builder.Len()+len(line) > maxMemoryIndexBytes {
				builder.WriteString("- …older memories left out to fit\n")
				break scopes
			}
			builder.WriteString(line + "\n")
		}
	}
	if !shown {
		builder.WriteString("- none yet\n")
	}
	return strings.TrimRight(builder.String(), "\n")
}

// scopeName names a project or workspace for the memory index.
func (service *Service) scopeName(ctx context.Context, scope string) string {
	if inProject(scope) {
		if current, err := service.config.Projects.GetByID(ctx, scope); err == nil {
			return fmt.Sprintf("Project %s (%s)", current.Name, scope)
		}
	}
	if IsGroup(scope) && service.config.Groups != nil {
		if stored, err := service.config.Groups.GetGroup(ctx, scope); err == nil {
			return fmt.Sprintf("Workspace %s (%s)", stored.Name, scope)
		}
	}
	return scope
}

// reviewClosed marks for review the memories in scope about a work order
// that closed or merged.
func (service *Service) reviewClosed(scope string, closed map[string]bool) {
	if len(closed) == 0 || !validMemoryScope(scope) {
		return
	}
	path := service.memoryPath(scope)
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = service.changeMemories(scope, func(stored *memoryFile) error {
		for index := range stored.Memories {
			memory := &stored.Memories[index]
			if memory.About != "" && closed[memory.About] {
				memory.Review = true
			}
		}
		return nil
	})
}

// migrateNotes turns a scope's notes, from before memory, into a memory, once.
func (service *Service) migrateNotes(stored *record) {
	notes := strings.TrimSpace(stored.Notes)
	if notes == "" {
		return
	}
	scope := stored.Scope
	if scope == TopLevel {
		scope = YouMemory
	}
	note := featureartifact.MemoryNote{Title: "Notes kept before memory", Detail: notes}
	if len(note.Detail) > featureartifact.MaxMemoryDetailBytes {
		// Too long for one memory: it is kept whole, over a few.
		for part := 1; len(notes) > 0; part++ {
			cut := min(len(notes), featureartifact.MaxMemoryDetailBytes-8)
			for cut < len(notes) && cut > 0 && notes[cut]&0xC0 == 0x80 {
				cut--
			}
			chunk := featureartifact.MemoryNote{
				Title:  fmt.Sprintf("Notes kept before memory, part %d", part),
				Detail: strings.TrimSpace(notes[:cut]),
			}
			if _, err := service.keep(scope, chunk, stored.Chat, MemoryByMayka); err != nil {
				return
			}
			notes = notes[cut:]
		}
		stored.Notes = ""
		return
	}
	if _, err := service.keep(scope, note, stored.Chat, MemoryByMayka); err == nil {
		stored.Notes = ""
	}
}
