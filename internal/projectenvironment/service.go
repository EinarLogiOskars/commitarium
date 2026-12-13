package projectenvironment

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

type Store interface {
	Create(context.Context, Request) (Request, bool, error)
	Get(context.Context, string) (Request, error)
	ListByProject(context.Context, string) ([]Request, error)
	Transition(context.Context, string, Status, Status, map[string]string, string, time.Time) (Request, bool, error)
	ListApprovedPackages(context.Context) ([]string, error)
}

type Service struct {
	store Store
	now   func() time.Time

	// mu orders claims, so a request is provisioned once.
	mu sync.Mutex
	// holders are the host runs provisioning each request, since the
	// coordinator started (THIN_CLIENT_PLAN.md, T2).
	holders map[string]string
	// onComputer says the host runs on the user's computer, for the words
	// of a provisioning cut off by a restart.
	onComputer func() bool
}

func NewService(store Store) *Service {
	return &Service{store: store, now: func() time.Time { return time.Now().UTC() }, holders: map[string]string{}}
}

// Why a request fails whose provisioning stopped with the host that ran it,
// on a server or on the user's computer, or stopped within the same run.
const (
	RestartedWhileProvisioning   = "The server restarted while installing these packages. Approve again to try again."
	AppClosedWhileProvisioning   = "The Commitarium app was closed while installing these packages. Approve again to try again."
	InterruptedWhileProvisioning = "Installing these packages stopped before it finished. Approve again to try again."
)

// KnowsPlace gives the service where the host runs, for its words.
func (service *Service) KnowsPlace(onComputer func() bool) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.onComputer = onComputer
}

func (service *Service) Request(ctx context.Context, request Request) (Request, bool, error) {
	request.SystemPackages, _ = NormalizePackages(request.SystemPackages)
	request.Reason = strings.TrimSpace(request.Reason)
	request.Status = StatusRequested
	request.ResolvedPackages = map[string]string{}
	request.RequestedAt = service.now()
	request.UpdatedAt = request.RequestedAt
	request.CompletedAt = nil
	request.Error = ""
	if err := request.Validate(); err != nil {
		return Request{}, false, err
	}
	return service.store.Create(ctx, request)
}

func (service *Service) Get(ctx context.Context, id string) (Request, error) {
	if strings.TrimSpace(id) == "" {
		return Request{}, ErrInvalid
	}
	return service.store.Get(ctx, id)
}

func (service *Service) ListByProject(ctx context.Context, projectID string) ([]Request, error) {
	if strings.TrimSpace(projectID) == "" {
		return nil, ErrInvalid
	}
	return service.store.ListByProject(ctx, projectID)
}

// Approve approves a request, or approves again one that failed, so the
// host provisions it.
func (service *Service) Approve(ctx context.Context, id string) (Request, bool, error) {
	request, err := service.Get(ctx, id)
	if err != nil {
		return Request{}, false, err
	}
	from := StatusRequested
	if request.Status == StatusFailed {
		from = StatusFailed
	}
	return service.store.Transition(ctx, id, from, StatusApproved, map[string]string{}, "", service.now())
}

// DefaultRejectionReason is recorded when the user declines without saying why.
const DefaultRejectionReason = "The user declined these packages."

func (service *Service) Reject(ctx context.Context, id, reason string) (Request, bool, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = DefaultRejectionReason
	}
	if len(reason) > 1000 {
		return Request{}, false, ErrInvalid
	}
	request, err := service.Get(ctx, id)
	if err != nil {
		return Request{}, false, err
	}
	if request.Status == StatusRejected {
		return request, false, nil
	}
	if request.Status != StatusRequested && request.Status != StatusApproved && request.Status != StatusFailed {
		return Request{}, false, ErrConflict
	}
	return service.store.Transition(ctx, id, request.Status, StatusRejected, map[string]string{}, reason, service.now())
}

// BeginProvisioning hands an approved request to a host run,
// once: anyone else gets ErrConflict. A request still provisioning for a run
// that is gone, or that this coordinator never heard of, failed with it,
// and is not provisioned again until the user approves it again.
func (service *Service) BeginProvisioning(ctx context.Context, id, hostRun string) (Request, bool, error) {
	if strings.TrimSpace(hostRun) == "" {
		return Request{}, false, ErrInvalid
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	request, err := service.Get(ctx, id)
	if err != nil {
		return Request{}, false, err
	}
	switch request.Status {
	case StatusApproved:
		// A failed request runs again only once the user approves it again.
		claimed, changed, err := service.store.Transition(ctx, id, StatusApproved, StatusProvisioning, map[string]string{}, "", service.now())
		if err != nil {
			return Request{}, false, err
		}
		if !changed {
			return Request{}, false, ErrConflict
		}
		service.holders[id] = hostRun
		return claimed, true, nil
	case StatusProvisioning:
		// The run that holds it asks only once its provisioning ended
		// without saying how; another run asks after a restart.
		reason := InterruptedWhileProvisioning
		if service.holders[id] != hostRun {
			reason = RestartedWhileProvisioning
			if service.onComputer != nil && service.onComputer() {
				reason = AppClosedWhileProvisioning
			}
		}
		delete(service.holders, id)
		if _, _, err := service.store.Transition(ctx, id, StatusProvisioning, StatusFailed, map[string]string{}, reason, service.now()); err != nil {
			return Request{}, false, err
		}
	}
	return Request{}, false, ErrConflict
}

func (service *Service) Complete(ctx context.Context, id string, resolved map[string]string) (Request, bool, error) {
	request, err := service.Get(ctx, id)
	if err != nil {
		return Request{}, false, err
	}
	if request.Status == StatusReady {
		return request, false, nil
	}
	if len(resolved) == 0 {
		return Request{}, false, ErrInvalid
	}
	for name, version := range resolved {
		if !packageName.MatchString(name) || strings.TrimSpace(version) == "" ||
			len(version) > 256 || strings.ContainsRune(version, '\x00') {
			return Request{}, false, ErrInvalid
		}
	}
	for _, name := range request.SystemPackages {
		if strings.TrimSpace(resolved[name]) == "" {
			return Request{}, false, ErrInvalid
		}
	}
	service.release(id)
	return service.store.Transition(ctx, id, StatusProvisioning, StatusReady, resolved, "", service.now())
}

func (service *Service) release(id string) {
	service.mu.Lock()
	delete(service.holders, id)
	service.mu.Unlock()
}

func (service *Service) Fail(ctx context.Context, id, detail string) (Request, bool, error) {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = "Environment provisioning failed."
	}
	if len(detail) > 1000 {
		detail = detail[:1000]
	}
	service.release(id)
	return service.store.Transition(ctx, id, StatusProvisioning, StatusFailed, map[string]string{}, detail, service.now())
}

func (service *Service) ApprovedPackages(ctx context.Context) ([]string, error) {
	packages, err := service.store.ListApprovedPackages(ctx)
	if err != nil {
		return nil, err
	}
	sort.Strings(packages)
	return packages, nil
}

func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
