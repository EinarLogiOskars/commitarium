package projectenvironment

import (
	"context"
	"errors"
	"testing"
	"time"
)

type memoryStore struct{ requests map[string]Request }

func (store *memoryStore) Create(_ context.Context, request Request) (Request, bool, error) {
	if stored, ok := store.requests[request.ID]; ok {
		return stored, false, nil
	}
	store.requests[request.ID] = request
	return request, true, nil
}

func (store *memoryStore) Get(_ context.Context, id string) (Request, error) {
	request, ok := store.requests[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	return request, nil
}

func (store *memoryStore) ListByProject(_ context.Context, projectID string) ([]Request, error) {
	requests := make([]Request, 0)
	for _, request := range store.requests {
		if request.ProjectID == projectID {
			requests = append(requests, request)
		}
	}
	return requests, nil
}

func (store *memoryStore) Transition(_ context.Context, id string, from, to Status, resolved map[string]string, detail string, occurredAt time.Time) (Request, bool, error) {
	request, ok := store.requests[id]
	if !ok {
		return Request{}, false, ErrNotFound
	}
	if request.Status == to {
		return request, false, nil
	}
	if request.Status != from {
		return Request{}, false, ErrConflict
	}
	request.Status, request.ResolvedPackages, request.Error, request.UpdatedAt = to, resolved, detail, occurredAt
	if to == StatusReady || to == StatusRejected {
		request.CompletedAt = &occurredAt
	}
	store.requests[id] = request
	return request, true, nil
}

func (store *memoryStore) ListApprovedPackages(context.Context) ([]string, error) {
	return nil, nil
}

func newTestRequest(id string) Request {
	return Request{
		ID: id, ProjectID: "project", FeatureID: "feature", RunID: "run",
		SessionID: "session", AttemptID: "attempt-" + id,
		SystemPackages: []string{"libvips-dev"}, Reason: "Image support needs libvips.",
	}
}

func TestFailedApprovedRequestCanBeRejected(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	request, _, err := service.Request(t.Context(), newTestRequest("failed"))
	if err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Approve(t.Context(), request.ID); err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.BeginProvisioning(t.Context(), request.ID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Fail(t.Context(), request.ID, "package not found"); err != nil {
		t.Fatal(err)
	}
	request, changed, err := service.Reject(t.Context(), request.ID, "Use a different dependency.")
	if err != nil || !changed || request.Status != StatusRejected || request.CompletedAt == nil {
		t.Fatalf("Reject failed request = %#v, %t, %v", request, changed, err)
	}
}

// A request is provisioned once: one host run claims it, and nobody else,
// not even the same run again, nor once it is ready.
func TestProvisioningIsClaimedOnce(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	request, _, err := service.Request(t.Context(), newTestRequest("once"))
	if err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Approve(t.Context(), request.ID); err != nil {
		t.Fatal(err)
	}
	if claimed, changed, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); err != nil || !changed || claimed.Status != StatusProvisioning {
		t.Fatalf("claim = %#v, %t, %v", claimed, changed, err)
	}
	if _, _, err := service.Complete(t.Context(), request.ID, map[string]string{"libvips-dev": "8.16.1-1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a ready request was claimed: %v", err)
	}
}

// A request provisioning for a host run that is gone fails in plain words,
// and runs again only once the user approves it again.
func TestAStaleProvisioningFailsAndCanBeApprovedAgain(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	request, _, err := service.Request(t.Context(), newTestRequest("stale"))
	if err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Approve(t.Context(), request.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a new run took over: %v", err)
	}
	failed, _ := service.Get(t.Context(), request.ID)
	if failed.Status != StatusFailed || failed.Error != RestartedWhileProvisioning {
		t.Fatalf("the stale request = %#v", failed)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a failed request was handed out: %v", err)
	}
	if stored, _ := service.Get(t.Context(), request.ID); stored.Status != StatusFailed {
		t.Fatalf("handing out a failed request changed it: %#v", stored)
	}
	approved, changed, err := service.Approve(t.Context(), request.ID)
	if err != nil || !changed || approved.Status != StatusApproved || approved.Error != "" {
		t.Fatalf("approve again = %#v, %t, %v", approved, changed, err)
	}
	if _, changed, err := service.BeginProvisioning(t.Context(), request.ID, "run-2"); err != nil || !changed {
		t.Fatalf("claim after approving again = %t, %v", changed, err)
	}
}

// The run holding a request asks again only once its provisioning ended
// without saying how: it fails in plain words instead of waiting forever.
func TestARunAskingAgainForItsOwnProvisioningFailsIt(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	request, _, err := service.Request(t.Context(), newTestRequest("interrupted"))
	if err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Approve(t.Context(), request.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("asked again: %v", err)
	}
	if failed, _ := service.Get(t.Context(), request.ID); failed.Status != StatusFailed || failed.Error != InterruptedWhileProvisioning {
		t.Fatalf("the interrupted request = %#v", failed)
	}
}

// On the user's computer, a restart means the app was closed.
func TestAStaleProvisioningOnTheComputerSaysTheAppClosed(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	service.KnowsPlace(func() bool { return true })
	request, _, err := service.Request(t.Context(), newTestRequest("closed"))
	if err != nil {
		t.Fatal(err)
	}
	if request, _, err = service.Approve(t.Context(), request.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BeginProvisioning(t.Context(), request.ID, "run-2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a new run took over: %v", err)
	}
	if failed, _ := service.Get(t.Context(), request.ID); failed.Status != StatusFailed || failed.Error != AppClosedWhileProvisioning {
		t.Fatalf("the stale request = %#v", failed)
	}
}

func TestRejectingWithoutAReasonRecordsTheDefault(t *testing.T) {
	store := &memoryStore{requests: map[string]Request{}}
	service := NewService(store)
	request, _, err := service.Request(t.Context(), newTestRequest("unexplained"))
	if err != nil {
		t.Fatal(err)
	}
	request, changed, err := service.Reject(t.Context(), request.ID, "  ")
	if err != nil || !changed || request.Status != StatusRejected || request.Error != DefaultRejectionReason {
		t.Fatalf("Reject without a reason = %#v, %t, %v", request, changed, err)
	}
}
