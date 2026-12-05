// Package group keeps workspaces (ONE_MAYKA_PLAN.md, Decision 3): a layer
// above projects with its own chats, notes and say. The UI says Workspace;
// the code says group (grp_…), because "workspace" already names an agent's
// checkout. A project belongs to at most one group.
package group

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Group is a workspace.
type Group struct {
	ID   string
	Name string
	// AssistantMode is the level of Mayka's say in the workspace, which its
	// projects follow unless they set their own (project.Assistant). Her
	// words live in the workspace's chats' shared state, as a project's do.
	AssistantMode project.AssistantMode
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// IDPrefix starts every group's ID.
const IDPrefix = "grp_"

// maxNameLength bounds a name as a project's is bounded.
const maxNameLength = 120

var (
	ErrNotFound     = errors.New("workspace not found")
	ErrNameRequired = errors.New("workspace name is required")
	// ErrBusy is a workspace whose chat still answers: it is deleted once
	// Mayka has finished.
	ErrBusy = errors.New("the assistant is still answering in the workspace")
)

// Store keeps groups and which projects belong to them.
type Store interface {
	Create(ctx context.Context, group Group) error
	GetByID(ctx context.Context, id string) (Group, error)
	List(ctx context.Context) ([]Group, error)
	Rename(ctx context.Context, id, name string, at time.Time) (Group, error)
	SetAssistantMode(ctx context.Context, id string, mode project.AssistantMode, at time.Time) (Group, error)
	// Delete removes a group; its projects move out.
	Delete(ctx context.Context, id string) error
	// SetProjectGroup moves a project into a group, replacing any group it
	// was in, or out of every group when groupID is empty.
	SetProjectGroup(ctx context.Context, projectID, groupID string) error
}

// ChatRemover forgets a scope's chats: the conversations service, whose
// DeleteProject removes any scope's folder.
type ChatRemover interface {
	DeleteProject(ctx context.Context, scope string) error
}

// Service creates, renames and deletes groups and moves projects in and out.
type Service struct {
	store Store
	chats ChatRemover
	// files remove what the group's chats kept: its documents and what its
	// helpers made.
	files []ChatRemover
	now   func() time.Time
	newID func() string
}

func NewService(store Store) *Service {
	return &Service{
		store: store,
		now:   func() time.Time { return time.Now().UTC() },
		newID: func() string { return IDPrefix + rand.Text() },
	}
}

// BusyChats says whether a scope's chat still answers; the conversations
// service does.
type BusyChats interface {
	ScopeBusy(ctx context.Context, scope string) (bool, error)
}

// WithChats has deleting a group forget its chats too.
func (s *Service) WithChats(chats ChatRemover) *Service {
	s.chats = chats
	return s
}

// WithFiles has deleting a group remove its files too: the documents
// attached in its chats and what its helpers made. Each removes a scope's
// files as a project's deletion does.
func (s *Service) WithFiles(files ...ChatRemover) *Service {
	s.files = append(s.files, files...)
	return s
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrNameRequired
	}
	if len(name) > maxNameLength {
		return "", fmt.Errorf("%w: at most %d characters", ErrNameRequired, maxNameLength)
	}
	return name, nil
}

func (s *Service) CreateGroup(ctx context.Context, name string) (Group, error) {
	name, err := cleanName(name)
	if err != nil {
		return Group{}, err
	}
	now := s.now()
	created := Group{
		ID: s.newID(), Name: name, AssistantMode: project.DefaultAssistantMode(), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.Create(ctx, created); err != nil {
		return Group{}, fmt.Errorf("create workspace: %w", err)
	}
	return created, nil
}

func (s *Service) GetGroup(ctx context.Context, id string) (Group, error) {
	return s.store.GetByID(ctx, id)
}

func (s *Service) ListGroups(ctx context.Context) ([]Group, error) {
	return s.store.List(ctx)
}

func (s *Service) RenameGroup(ctx context.Context, id, name string) (Group, error) {
	name, err := cleanName(name)
	if err != nil {
		return Group{}, err
	}
	return s.store.Rename(ctx, id, name, s.now())
}

// SetAssistantMode sets the level of the workspace's say.
func (s *Service) SetAssistantMode(ctx context.Context, id string, mode project.AssistantMode) (Group, error) {
	if !mode.IsValid() {
		return Group{}, project.ErrInvalidAssistantMode
	}
	return s.store.SetAssistantMode(ctx, id, mode, s.now())
}

// DeleteGroup deletes a workspace: its projects stay, moved out, and only
// its own chats and files go. While one of its chats answers it is ErrBusy. The group goes first, so a failure leaves no group
// without its chats; chats left behind by a failure, or brought back by a
// write in flight, are forgotten by the assistant's watcher as a deleted
// project's are.
func (s *Service) DeleteGroup(ctx context.Context, id string) error {
	// A chat still answering would write itself back: the user deletes once
	// it has finished.
	if busy, ok := s.chats.(BusyChats); ok {
		if _, err := s.store.GetByID(ctx, id); err != nil {
			return err
		}
		running, err := busy.ScopeBusy(ctx, id)
		if err != nil {
			return fmt.Errorf("check the chats of workspace %s: %w", id, err)
		}
		if running {
			return ErrBusy
		}
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	if s.chats != nil {
		if err := s.chats.DeleteProject(ctx, id); err != nil {
			log.Printf("forget the chats of deleted workspace %s: %v", id, err)
		}
	}
	for _, files := range s.files {
		if err := files.DeleteProject(ctx, id); err != nil {
			log.Printf("remove the files of deleted workspace %s: %v", id, err)
		}
	}
	return nil
}

// MoveProject moves a project into a group, out of any other it was in; an
// empty groupID moves it out. Its chats stay its own.
func (s *Service) MoveProject(ctx context.Context, projectID, groupID string) error {
	return s.store.SetProjectGroup(ctx, projectID, groupID)
}
