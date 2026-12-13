// Package serveractions keeps the server cards waiting for the host to apply
// them (THIN_CLIENT_PLAN.md, T1).
//
// The coordinator cannot reach the host; the host reaches the coordinator.
// So an approved server card, or one the user asked for outright, becomes a
// job here, and the host asks for pending jobs, claims one, applies it and
// reports how it went. A claim is taken once: a job is never handed out
// twice, so a card is applied at most once.
//
// The jobs live in one 0600 file in the assistant's own data directory, so
// they survive a restart of either side.
package serveractions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Status is where a job is.
type Status string

const (
	// Pending waits for the host to claim it.
	Pending Status = "pending"
	// Claimed is being applied by the host run that claimed it.
	Claimed Status = "claimed"
	// Done has its result, which the card has not shown yet.
	Done Status = "done"
)

var (
	ErrNotFound    = errors.New("no such server action")
	ErrConflict    = errors.New("the server action is not in that state")
	ErrUnavailable = errors.New("server actions are unavailable")
)

// Address is an address under one of the server's domains.
type Address struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

// Job is one server card for the host to apply: what it asks, and once
// done, how it went.
type Job struct {
	// ID is the card's.
	ID string `json:"id"`
	// Scope and Chat are where the card is.
	Scope string `json:"scope"`
	Chat  string `json:"chat,omitempty"`
	// Type is the card's kind, such as deploy_app.
	Type string `json:"type"`
	// ProjectID is the project it acts on, if any.
	ProjectID string    `json:"project_id,omitempty"`
	How       string    `json:"how,omitempty"`
	Domain    string    `json:"domain,omitempty"`
	Name      string    `json:"name,omitempty"`
	Aliases   []Address `json:"aliases,omitempty"`
	App       string    `json:"app,omitempty"`
	Groups    []string  `json:"groups,omitempty"`
	// KeepAddress, for a deploy the user did not approve by hand, asks the
	// host to hand it back for approval rather than move or drop an
	// address of the app.
	KeepAddress bool `json:"keep_address,omitempty"`

	Status Status `json:"status"`
	// HostRun is the host run that claimed it.
	HostRun   string    `json:"host_run,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Result    *Result   `json:"result,omitempty"`
}

// Result is how a job went.
type Result struct {
	// Outcome is what the host answered, or why it did not apply it.
	Outcome string `json:"outcome"`
	Failed  bool   `json:"failed,omitempty"`
	// NeedsApproval hands the card back to the user, unapplied.
	NeedsApproval bool `json:"needs_approval,omitempty"`
	// FromHost says the host answered; otherwise the coordinator gave up
	// on it.
	FromHost bool `json:"from_host,omitempty"`
}

// Store keeps the jobs in one file.
type Store struct {
	mu   sync.Mutex
	path string
	// added is closed, and replaced, when a job is added.
	added chan struct{}
}

// NewStore keeps the jobs at path, creating its directory.
func NewStore(path string) (*Store, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	if !filepath.IsAbs(path) {
		return nil, errors.New("the server actions file must be an absolute path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the server actions directory: %w", err)
	}
	return &Store{path: path, added: make(chan struct{})}, nil
}

// Add queues a job. A card has one job at a time.
func (store *Store) Add(job Job, now time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	jobs, err := store.read()
	if err != nil {
		return err
	}
	if find(jobs, job.ID) >= 0 {
		return ErrConflict
	}
	job.Status, job.HostRun, job.Result = Pending, "", nil
	job.CreatedAt, job.UpdatedAt = now.UTC(), now.UTC()
	if err := store.write(append(jobs, job)); err != nil {
		return err
	}
	close(store.added)
	store.added = make(chan struct{})
	return nil
}

// Added is closed once a job is added after the call.
func (store *Store) Added() <-chan struct{} {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.added
}

// List answers every job, oldest first.
func (store *Store) List() ([]Job, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.read()
}

// Claim hands a pending job to a host run, once.
func (store *Store) Claim(id, hostRun string, now time.Time) (Job, error) {
	if strings.TrimSpace(hostRun) == "" {
		return Job{}, ErrConflict
	}
	return store.move(id, func(job *Job) error {
		if job.Status != Pending {
			return ErrConflict
		}
		job.Status, job.HostRun, job.UpdatedAt = Claimed, hostRun, now.UTC()
		return nil
	})
}

// Finish records how a job went. From the host, only the run that claimed
// it may; the coordinator (an empty hostRun) may end any job not yet done.
func (store *Store) Finish(id, hostRun string, result Result, now time.Time) (Job, error) {
	return store.move(id, func(job *Job) error {
		switch {
		case job.Status == Done:
			return ErrConflict
		case hostRun != "" && (job.Status != Claimed || job.HostRun != hostRun):
			return ErrConflict
		}
		result.FromHost = hostRun != ""
		job.Status, job.Result, job.UpdatedAt = Done, &result, now.UTC()
		return nil
	})
}

// Remove drops a job once its card shows how it went.
func (store *Store) Remove(id string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	jobs, err := store.read()
	if err != nil {
		return err
	}
	index := find(jobs, id)
	if index < 0 {
		return nil
	}
	return store.write(slices.Delete(jobs, index, index+1))
}

func (store *Store) move(id string, change func(*Job) error) (Job, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	jobs, err := store.read()
	if err != nil {
		return Job{}, err
	}
	index := find(jobs, id)
	if index < 0 {
		return Job{}, ErrNotFound
	}
	if err := change(&jobs[index]); err != nil {
		return Job{}, err
	}
	if err := store.write(jobs); err != nil {
		return Job{}, err
	}
	return jobs[index], nil
}

func find(jobs []Job, id string) int {
	return slices.IndexFunc(jobs, func(job Job) bool { return job.ID == id })
}

func (store *Store) read() ([]Job, error) {
	contents, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Job{}, nil
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	var jobs []Job
	if err := json.Unmarshal(contents, &jobs); err != nil {
		return nil, ErrUnavailable
	}
	if jobs == nil {
		jobs = []Job{}
	}
	return jobs, nil
}

func (store *Store) write(jobs []Job) error {
	encoded, err := json.Marshal(jobs)
	if err != nil {
		return ErrUnavailable
	}
	temporary := store.path + ".tmp"
	if err := os.WriteFile(temporary, encoded, 0o600); err != nil {
		return ErrUnavailable
	}
	if err := os.Rename(temporary, store.path); err != nil {
		return ErrUnavailable
	}
	return nil
}
