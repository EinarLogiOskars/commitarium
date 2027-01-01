package workerservice

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/worker"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

// What the coordinator asks of an attempt long after it ended still answers
// once the journal dropped the attempt's events (workerjournal.TrimEnded).
func TestAnEndedAttemptStillAnswersOnceItsEventsAreTrimmed(t *testing.T) {
	clock := newStepClock()
	provider := worker.NewScriptedAdapter("codex", map[worker.Role]worker.Script{
		worker.RoleCoder: {
			Events:      []worker.Event{{Type: worker.EventActivity, Text: "resumed work"}},
			Disposition: worker.DispositionSucceeded,
			Summary:     "resumed session stopped",
		},
	})
	harness := newHTTPHarness(t, filepath.Join(t.TempDir(), "worker.db"), provider, clock)
	defer harness.close(t)
	request := validPutRequest()
	request.Mode = workerhttp.AttemptModeResume
	request.ProviderSessionID = "codex:coder:0:ses_trim"
	attempt, _, err := harness.client.PutAttempt(t.Context(), validLaunchIdentity("ses_trim", "att_trim", "launch_trim"), request)
	if err != nil {
		t.Fatalf("launch attempt: %v", err)
	}
	waitForAttemptState(t, harness.client, attempt.AttemptReference, workerhttp.AttemptStatePaused)
	if _, err := harness.client.SendCommand(t.Context(), commandIdentity(attempt.AttemptReference, "stop_trim"),
		workerhttp.CommandRequest{Type: workerhttp.CommandStop}); err != nil {
		t.Fatalf("stop attempt: %v", err)
	}
	ended := waitForAttemptState(t, harness.client, attempt.AttemptReference, workerhttp.AttemptStateTerminal)
	if ended.LatestEventSequence == 0 {
		t.Fatalf("the attempt recorded no events: %+v", ended)
	}

	if trimmed, err := harness.journal.TrimEnded(t.Context(), clock.Now().Add(time.Hour)); err != nil || trimmed != ended.LatestEventSequence {
		t.Fatalf("trim: trimmed=%d error=%v", trimmed, err)
	}

	after, err := harness.client.GetAttempt(t.Context(), attempt.AttemptReference)
	if err != nil || after.Result == nil || after.Result.Summary != ended.Result.Summary ||
		after.LatestEventSequence != ended.LatestEventSequence || after.ProviderSessionID != ended.ProviderSessionID {
		t.Fatalf("trimmed attempt = %+v, error %v", after, err)
	}
	// A coordinator that copied every event finds nothing more to copy.
	caughtUp, err := harness.client.OpenEventStream(t.Context(), attempt.AttemptReference, ended.LatestEventSequence)
	if err != nil {
		t.Fatalf("open the stream at the attempt's end: %v", err)
	}
	defer caughtUp.Close()
	if _, err := caughtUp.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("stream at the attempt's end: %v", err)
	}
	// One that did not is told the history is gone, not handed a short one.
	if stream, err := harness.client.OpenEventStream(t.Context(), attempt.AttemptReference, 0); err == nil {
		_ = stream.Close()
		t.Fatal("a trimmed history replayed from the start")
	}
}
