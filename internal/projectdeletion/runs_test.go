package projectdeletion

import (
	"context"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

type runExecutionStub struct {
	run           execution.Run
	session       execution.Session
	checkpoint    execution.WorkerAttemptCheckpoint
	checkpointErr error
}

func (stub *runExecutionStub) RunsForFeature(context.Context, string) ([]execution.Run, error) {
	return []execution.Run{stub.run}, nil
}
func (stub *runExecutionStub) SessionsForRun(context.Context, string) ([]execution.Session, error) {
	return []execution.Session{stub.session}, nil
}
func (stub *runExecutionStub) GetRun(context.Context, string) (execution.Run, error) {
	return stub.run, nil
}
func (stub *runExecutionStub) GetSession(context.Context, string) (execution.Session, error) {
	return stub.session, nil
}
func (stub *runExecutionStub) GetWorkerAttempt(context.Context, string) (execution.WorkerAttemptCheckpoint, error) {
	return stub.checkpoint, stub.checkpointErr
}

type emptyLiveSessionRegistryStub struct{}

func (emptyLiveSessionRegistryStub) Get(string) (worker.Session, bool) {
	return nil, false
}
func (stub *runExecutionStub) TransitionRun(_ context.Context, _ string, expected, status execution.RunStatus, reason string, _ ...execution.RunWaitKind) (execution.Run, error) {
	if stub.run.Status != expected {
		return execution.Run{}, execution.ErrStateConflict
	}
	stub.run.Status, stub.run.Reason = status, reason
	return stub.run, nil
}
func (stub *runExecutionStub) TransitionSession(_ context.Context, _ string, expected, status execution.SessionStatus, provider string) (execution.Session, error) {
	if stub.session.Status != expected {
		return execution.Session{}, execution.ErrStateConflict
	}
	stub.session.Status, stub.session.ProviderSessionID = status, provider
	return stub.session, nil
}

type workerStopperStub struct {
	attempt workerhttp.Attempt
	getErr  error
	// admitAfter is a launch's PUT reaching the worker after this many
	// lookups answered not found.
	admitAfter int
	gets       int
	forces     int
	key        string
	reason     string
}

func (stub *workerStopperStub) GetAttempt(context.Context, workerhttp.AttemptReference) (workerhttp.Attempt, error) {
	stub.gets++
	if stub.admitAfter > 0 && stub.gets > stub.admitAfter {
		return stub.attempt, nil
	}
	return stub.attempt, stub.getErr
}
func (stub *workerStopperStub) ForceStop(_ context.Context, identity workerhttp.MutationIdentity, request workerhttp.ForceStopRequest) (workerhttp.Attempt, error) {
	stub.forces++
	stub.key = identity.IdempotencyKey
	stub.reason = request.Reason
	stub.attempt.State = workerhttp.AttemptStateTerminal
	return stub.attempt, nil
}

func TestRunStopperUsesWorkOrderReasonForAForcedWorkOrderDeletion(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusRunning,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "codex-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusRunning,
			ProviderSessionID: "provider_test", StartedAt: now, UpdatedAt: now},
		checkpoint: execution.WorkerAttemptCheckpoint{SessionID: "run_test:lead", AttemptID: "att_test"},
	}
	remote := &workerStopperStub{attempt: workerhttp.Attempt{
		AttemptReference: workerhttp.AttemptReference{SessionID: "run_test:lead", AttemptID: "att_test"},
		State:            workerhttp.AttemptStateRunning,
	}}
	if err := NewRunStopper(executions, remote, nil).StopWorkOrderRuns(
		t.Context(), "fea_test", "delete-1",
	); err != nil {
		t.Fatalf("stop work-order runs: %v", err)
	}
	if remote.reason != "The user forced deletion of this work order." ||
		executions.run.Reason != remote.reason {
		t.Fatalf("unexpected stop reasons: remote=%q run=%q", remote.reason, executions.run.Reason)
	}
}

func TestRunStopperForceStopsExactAttemptThenMakesDatabaseTerminal(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusRunning,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "codex-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusRunning,
			ProviderSessionID: "provider_test", StartedAt: now, UpdatedAt: now},
		checkpoint: execution.WorkerAttemptCheckpoint{SessionID: "run_test:lead", AttemptID: "att_test"},
	}
	remote := &workerStopperStub{attempt: workerhttp.Attempt{
		AttemptReference: workerhttp.AttemptReference{SessionID: "run_test:lead", AttemptID: "att_test"},
		State:            workerhttp.AttemptStateRunning,
	}}
	if err := NewRunStopper(executions, remote, nil).StopFeatureRuns(t.Context(), "fea_test", "delete-1"); err != nil {
		t.Fatalf("stop feature runs: %v", err)
	}
	if remote.forces != 1 || remote.key == "" || executions.session.Status != execution.SessionStatusStopped ||
		executions.run.Status != execution.RunStatusStopped {
		t.Fatalf("unexpected stop remote=%+v session=%+v run=%+v", remote, executions.session, executions.run)
	}
}

func TestRunStopperStopsStrandedSessionAfterCoordinatorRestart(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusRunning,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "simulated-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusRunning,
			StartedAt: now, UpdatedAt: now},
		checkpointErr: execution.ErrNotFound,
	}
	err := NewRunStopper(executions, nil, nil, emptyLiveSessionRegistryStub{}).
		StopFeatureRuns(t.Context(), "fea_test", "delete-1")
	if err != nil {
		t.Fatalf("stop stranded session: %v", err)
	}
	if executions.session.Status != execution.SessionStatusStopped ||
		executions.run.Status != execution.RunStatusStopped {
		t.Fatalf("stranded work remained active: session=%+v run=%+v", executions.session, executions.run)
	}
}

// A worker that no longer knows the attempt (its container was replaced)
// runs nothing of it, so the session and run still end instead of the stop
// failing for good.
func TestRunStopperEndsASessionWhoseAttemptTheWorkerNoLongerKnows(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusWaitingForUser,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "codex-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusStarting,
			ProviderSessionID: "provider_test", StartedAt: now, UpdatedAt: now},
		checkpoint: execution.WorkerAttemptCheckpoint{SessionID: "run_test:lead", AttemptID: "att_test"},
	}
	remote := &workerStopperStub{getErr: &workerhttp.RemoteError{StatusCode: 404,
		ProtocolError: workerhttp.ProtocolError{Code: workerhttp.ErrorNotFound, Message: "worker attempt was not found"}}}
	if err := NewRunStopper(executions, remote, nil).StopWorkOrderRunsForReady(t.Context(), "fea_test", "close-1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if remote.forces != 0 || executions.session.Status != execution.SessionStatusStopped ||
		executions.run.Status != execution.RunStatusStopped {
		t.Fatalf("forces=%d session=%s run=%s", remote.forces, executions.session.Status, executions.run.Status)
	}
}

// Any other worker failure still stops the stop: the attempt may be running.
func TestRunStopperKeepsASessionWhenTheWorkerCannotAnswer(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusRunning,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "codex-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusRunning,
			ProviderSessionID: "provider_test", StartedAt: now, UpdatedAt: now},
		checkpoint: execution.WorkerAttemptCheckpoint{SessionID: "run_test:lead", AttemptID: "att_test"},
	}
	remote := &workerStopperStub{getErr: &workerhttp.RemoteError{StatusCode: 503,
		ProtocolError: workerhttp.ProtocolError{Code: "unavailable", Message: "busy"}}}
	if err := NewRunStopper(executions, remote, nil).StopWorkOrderRunsForReady(t.Context(), "fea_test", "close-1"); err == nil {
		t.Fatal("stopped although the worker could not answer")
	}
	if executions.session.Status != execution.SessionStatusRunning {
		t.Fatalf("session = %s", executions.session.Status)
	}
}

// A launch whose PUT reaches the worker just after the stop heard "not
// found" is caught by the stop's second look and force-stopped.
func TestRunStopperStopsAnAttemptAdmittedWhileItRetired(t *testing.T) {
	now := time.Now().UTC()
	executions := &runExecutionStub{
		run: execution.Run{ID: "run_test", FeatureID: "fea_test", Status: execution.RunStatusRunning,
			StartedAt: now, UpdatedAt: now},
		session: execution.Session{ID: "run_test:lead", RunID: "run_test", AgentID: "codex-lead",
			Role: worker.RoleLead, Status: execution.SessionStatusStarting,
			ProviderSessionID: "provider_test", StartedAt: now, UpdatedAt: now},
		checkpoint: execution.WorkerAttemptCheckpoint{SessionID: "run_test:lead", AttemptID: "att_test"},
	}
	remote := &workerStopperStub{admitAfter: 1,
		attempt: workerhttp.Attempt{AttemptReference: workerhttp.AttemptReference{SessionID: "run_test:lead", AttemptID: "att_test"},
			State: workerhttp.AttemptStateRunning},
		getErr: &workerhttp.RemoteError{StatusCode: 404,
			ProtocolError: workerhttp.ProtocolError{Code: workerhttp.ErrorNotFound, Message: "worker attempt was not found"}}}
	if err := NewRunStopper(executions, remote, nil).StopWorkOrderRunsForReady(t.Context(), "fea_test", "close-1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if remote.forces != 1 || executions.session.Status != execution.SessionStatusStopped ||
		executions.run.Status != execution.RunStatusStopped {
		t.Fatalf("forces=%d session=%s run=%s", remote.forces, executions.session.Status, executions.run.Status)
	}
}
