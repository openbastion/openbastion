package proxycore

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrTransferGivenUp is a transfer whose client left while an event of it waited for its recording: what
// the event is about, and all that follows, must not reach the target (ADR-0246).
var ErrTransferGivenUp = errors.New("proxycore: the client left while the transfer waited for its recording")

// transferGiveUpAfter is how long an event must have waited for the departure of the client to give it up:
// a client may send its last request and close at once, which is no change of mind.
const transferGiveUpAfter = 500 * time.Millisecond

// TransferEvent is a file opened, changed or closed, or a transfer that begins.
type TransferEvent struct {
	Line string
	// End says that the content went through already: only the end is held back.
	End bool
}

// RecordTransfer is RecordEvent for a file transfer: it waits for a recorder that does not answer, as a
// typed line does (ADR-0245), until ctx, the session's, is over. left is closed once the client is gone;
// what waits is then given up, and so is every later event. Nil: the client cannot give the event up.
func (t *RecordingTap) RecordTransfer(ctx context.Context, event TransferEvent, left <-chan struct{}) error {
	t.mu.Lock()
	failed := t.failed
	t.mu.Unlock()
	if failed != nil {
		return failed
	}
	entry := CommandEntry{SessionID: t.sessionID, Timestamp: time.Now().UTC(), Command: event.Line}
	if t.strict == nil {
		_ = t.recorder.Record(ctx, entry)
		return nil
	}

	waiting, stop := GivenUpWhenLeft(ctx, left)
	defer stop()

	var err error
	if patient, ok := t.strict.(PatientRecorder); ok {
		_, err = patient.RecordPatiently(waiting, []CommandEntry{entry})
	} else {
		err = t.strict.RecordBatch(waiting, []CommandEntry{entry})
	}
	givenUp := errors.Is(context.Cause(waiting), ErrTransferGivenUp)
	if err == nil {
		err = context.Cause(ctx) // the session was cut: acknowledged or not, nothing more leaves
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case givenUp:
		t.owed = append(t.owed, CommandEntry{SessionID: t.sessionID, Timestamp: time.Now().UTC(), Command: transferGivenUpMark(event)})
		t.failed = ErrTransferGivenUp
	case err != nil:
		t.failed = fmt.Errorf("%w: %v", ErrRecordingUnavailable, err)
	}
	return t.failed
}

// GivenUpWhenLeft is ctx, cancelled with ErrTransferGivenUp once left is closed, and no sooner than half a
// second from now.
func GivenUpWhenLeft(ctx context.Context, left <-chan struct{}) (context.Context, context.CancelFunc) {
	begun := time.Now()
	waiting, stop := context.WithCancelCause(ctx)
	go func() {
		select {
		case <-left:
		case <-waiting.Done():
			return
		}
		pause := time.NewTimer(transferGiveUpAfter - time.Since(begun))
		defer pause.Stop()
		select {
		case <-pause.C:
			stop(ErrTransferGivenUp)
		case <-waiting.Done():
		}
	}()
	return waiting, func() { stop(nil) }
}

// transferGivenUpMark repeats the event: nobody knows whether the recorder has it.
func transferGivenUpMark(event TransferEvent) string {
	what := "it did not reach the target"
	if event.End {
		what = "its content went through, its end did not"
	}
	return "[the client left before this was recorded, and " + what + ": " + event.Line + "]"
}
