package proxycore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// How a line waits for the recorder (ADR-0245). A recorder that knows request ids records a batch once
// however often it is sent, so the proxy may ask again until the Audit Service is back.

// PatientRecorder is a BatchRecorder that can also wait for a recorder that does not answer, for
// RecordingWait at most. The Recording Tap uses it for the lines the operator submits, because Relay lets
// them give the line up meanwhile, and for the events of a file transfer, given up by the client that leaves
// (ADR-0246); everything else keeps the short attempts of RecordBatch.
type PatientRecorder interface {
	RecordPatiently(ctx context.Context, entries []CommandEntry) (lastSequences map[string]int64, err error)
}

const (
	// RecordingWait is how long a line waits for its recording before the session is cut.
	RecordingWait = 30 * time.Second

	// RequestIDsHeader is how the Command Recorder says, on /readyz, that it knows request ids.
	RequestIDsHeader = "Openbastion-Request-Ids"

	recordAttempts   = 2
	recordBackoff    = 100 * time.Millisecond
	recordMaxBackoff = time.Second
	recordTimeout    = 3 * time.Second
)

// RecordFailure is a batch that was not acknowledged, and says whether to send the SAME batch again.
type RecordFailure struct {
	Err error
	// Retryable: safe with any recorder, since the batch was provably not stored, or is stored and waits
	// for its confirmation. Anything else but a refusal is ambiguous: only a recorder that knows request
	// ids may be sent it again, an earlier one could record it twice.
	Retryable bool
	// Refused: the recorder will never take this batch.
	Refused bool
}

func (e *RecordFailure) Error() string { return e.Err.Error() }
func (e *RecordFailure) Unwrap() error { return e.Err }

// RecordNotAnswered is the failure of a request that got no answer. A failed dial means that it never
// left; any other transport error may have happened after the recorder received it.
func RecordNotAnswered(err error) error {
	var op *net.OpError
	return &RecordFailure{Err: err, Retryable: errors.As(err, &op) && op.Op == "dial"}
}

// RecordNotAccepted is the failure of a request answered by anything but 202. The recorder says 500 when
// it stored nothing, and 503 when the Audit Service did not confirm; 502 and 504 come from something in
// front of it, which may have given up while the recorder went on to commit.
func RecordNotAccepted(status int, message []byte) error {
	return &RecordFailure{
		Err:       fmt.Errorf("command-recorder: status %d: %s", status, message),
		Retryable: status == http.StatusInternalServerError || status == http.StatusServiceUnavailable,
		Refused:   status < 500,
	}
}

// RecordRetry sends a batch again. Zero values are the defaults.
type RecordRetry struct {
	Attempts int           // of a recorder that does not know request ids, or when not waiting; 2
	Backoff  time.Duration // before the second attempt, doubled up to a second while waiting; 100ms
	Timeout  time.Duration // of one attempt; 3s

	// Wait is how long to go on, if KnowsIDs says so once the first attempt has failed. Zero does not wait.
	Wait     time.Duration
	KnowsIDs func(ctx context.Context) bool
}

// Do calls send, which must send the same batch under the same request id each time, until the batch is
// acknowledged, refused, or given up. It returns the last failure of the recorder.
func (r RecordRetry) Do(ctx context.Context, send func(context.Context) (map[string]int64, error)) (map[string]int64, error) {
	if r.Attempts <= 0 {
		r.Attempts = recordAttempts
	}
	if r.Backoff <= 0 {
		r.Backoff = recordBackoff
	}
	if r.Timeout <= 0 {
		r.Timeout = recordTimeout
	}
	if r.Wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Wait)
		defer cancel()
	}
	waits := false
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, r.Timeout)
		last, err := send(attemptCtx)
		cancel()
		if err == nil {
			return last, nil
		}
		var failure *RecordFailure
		if !errors.As(err, &failure) || failure.Refused || ctx.Err() != nil {
			return nil, err
		}
		if attempt == 1 && r.Wait > 0 && r.KnowsIDs != nil {
			waits = r.KnowsIDs(ctx)
		}
		if !waits && (!failure.Retryable || attempt >= r.Attempts) {
			return nil, err
		}
		pause := time.NewTimer(r.Backoff)
		select {
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return nil, err
		}
		if waits {
			r.Backoff = min(2*r.Backoff, max(r.Backoff, recordMaxBackoff))
		}
	}
}

// RequestIDSupport remembers whether the Command Recorder knows request ids, from its last answer on
// /readyz: it may be the one that does not answer when the question matters.
type RequestIDSupport struct{ known atomic.Bool }

// Learn reads an answer of /readyz, whatever its status.
func (s *RequestIDSupport) Learn(header http.Header) {
	s.known.Store(header.Get(RequestIDsHeader) == "1")
}

// Known is what the last answer said; false before any.
func (s *RequestIDSupport) Known() bool { return s.known.Load() }
