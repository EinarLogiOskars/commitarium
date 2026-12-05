package orchestration

import (
	"context"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// stoppingExecutions answers the session as running until the worker has the
// attempt, then as stopped: a stop that asked the worker before the PUT got
// "not found" and ended the session (projectdeletion's stopSession).
type stoppingExecutions struct {
	RemoteLeadExecution
	worker *stoppedSessionWorker
}

func (stub *stoppingExecutions) GetSession(context.Context, string) (execution.Session, error) {
	if stub.worker.puts > 0 {
		return execution.Session{Status: execution.SessionStatusStopped}, nil
	}
	return execution.Session{Status: execution.SessionStatusStarting}, nil
}

type stoppedSessionWorker struct {
	RemoteLeadWorker
	puts, stops int
	stopKey     string
}

func (stub *stoppedSessionWorker) PutAttempt(_ context.Context, identity workerhttp.MutationIdentity, _ workerhttp.PutAttemptRequest) (workerhttp.Attempt, bool, error) {
	stub.puts++
	return workerhttp.Attempt{AttemptReference: identity.AttemptReference, State: workerhttp.AttemptStateRunning}, true, nil
}

func (stub *stoppedSessionWorker) ForceStop(_ context.Context, identity workerhttp.MutationIdentity, _ workerhttp.ForceStopRequest) (workerhttp.Attempt, error) {
	stub.stops++
	stub.stopKey = identity.IdempotencyKey
	return workerhttp.Attempt{AttemptReference: identity.AttemptReference, State: workerhttp.AttemptStateTerminal}, nil
}

func stoppedSessionRequest() remoteLeadRequest {
	return remoteLeadRequest{runID: "run_x", identity: workerhttp.MutationIdentity{
		AttemptReference: workerhttp.AttemptReference{SessionID: "run_x:lead", AttemptID: "att_x"},
		IdempotencyKey:   "key_x",
	}}
}

func TestATurnAdmittedAfterItsSessionStoppedIsStopped(t *testing.T) {
	worker := &stoppedSessionWorker{}
	starter := &RemoteLeadStarter{worker: worker, executions: &stoppingExecutions{worker: worker},
		lifetime: t.Context(), reportError: func(err error) { t.Errorf("reported: %v", err) }}

	starter.launchAdmitted(stoppedSessionRequest())
	if worker.puts != 1 || worker.stops != 1 || worker.stopKey != "att_x:stopped-session" {
		t.Fatalf("puts=%d stops=%d key=%q", worker.puts, worker.stops, worker.stopKey)
	}
}

type stoppedExecutions struct{ RemoteLeadExecution }

func (stoppedExecutions) GetSession(context.Context, string) (execution.Session, error) {
	return execution.Session{Status: execution.SessionStatusStopped}, nil
}

func TestATurnOfAStoppedSessionIsNotSent(t *testing.T) {
	worker := &stoppedSessionWorker{}
	starter := &RemoteLeadStarter{worker: worker, executions: stoppedExecutions{},
		lifetime: t.Context(), reportError: func(err error) { t.Errorf("reported: %v", err) }}

	starter.launchAdmitted(stoppedSessionRequest())
	if worker.puts != 0 || worker.stops != 0 {
		t.Fatalf("puts=%d stops=%d", worker.puts, worker.stops)
	}
}
