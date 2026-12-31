package interfaces

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

const (
	// notTransmitted is the reason of a transfer that was audited and never reached the target.
	notTransmitted = "not_transmitted"
	// lastTry is what is left to write once an event has used up its wait.
	lastTry = 3 * time.Second
)

var errSFTPEventsClosed = errors.New("ssh-proxy: the SFTP session is over")

// sftpAuditor is the Audit Service. An event sent again under its request id is written once, if
// KnowsRequestIDs says so.
type sftpAuditor interface {
	sshcodec.BrowserSFTPTransferAuditor
	KnowsRequestIDs(ctx context.Context) bool
}

// browserSFTPEventRecorder writes the start and the end of each transfer to the Audit Service, then to the
// session recording, and waits for both (ADR-0247). A start given up, refused or cut never reaches the
// target. What could not be written during the session is written by settle, after it.
type browserSFTPEventRecorder struct {
	sessionID string
	recording interface {
		sshcodec.EventRecorder
		sshcodec.TransferRecorder
	}
	auditor sshcodec.BrowserSFTPTransferAuditor
	left    <-chan struct{} // closed once the explorer is
	wait    time.Duration   // of one event, for both writes; zero means proxycore.RecordingWait

	writing sync.Mutex // one event at a time, from its first attempt to its last
	closed  bool       // under writing: settle has begun

	mu        sync.Mutex
	transfers map[string]*sftpTransfer
	order     []*sftpTransfer
	exhausted bool // an event used up its wait
}

// sftpTransfer is what is known of the two events of a transfer.
type sftpTransfer struct{ start, end sftpEvent }

type sftpEvent struct {
	event    sshcodec.BrowserSFTPTransferEvent
	exists   bool
	sent     bool // at least once: the Audit Service may have it
	audited  bool
	recorded bool
	refused  bool // by the Audit Service: never sent again
}

func (r *browserSFTPEventRecorder) RecordEvent(ctx context.Context, event string) error {
	return r.recording.RecordEvent(ctx, event)
}

// transfer returns the one of an event. Callers hold r.mu.
func (r *browserSFTPEventRecorder) transfer(id string) *sftpTransfer {
	t := r.transfers[id]
	if t == nil {
		if r.transfers == nil {
			r.transfers = map[string]*sftpTransfer{}
		}
		t = &sftpTransfer{}
		r.transfers[id] = t
		r.order = append(r.order, t)
	}
	return t
}

// put names the event for the Audit Service: the same id at every attempt.
func (e *sftpEvent) put(sessionID string, event sshcodec.BrowserSFTPTransferEvent) {
	event.SessionID, event.RequestID = sessionID, proxycore.NewRequestID()
	*e = sftpEvent{event: event, exists: true}
}

// RecordBrowserSFTPTransfer returns once the event is written on both sides. On an error, what it is about
// must not go further, and the session ends.
func (r *browserSFTPEventRecorder) RecordBrowserSFTPTransfer(ctx context.Context, event sshcodec.BrowserSFTPTransferEvent) error {
	wait := r.wait
	if wait <= 0 {
		wait = proxycore.RecordingWait
	}
	begun := time.Now()
	limited, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	r.writing.Lock()
	defer r.writing.Unlock()
	if r.closed {
		return errSFTPEventsClosed
	}
	isStart := event.Phase == "intent"
	r.mu.Lock()
	t := r.transfer(event.OperationID)
	e := &t.end
	if isStart {
		e = &t.start
	}
	e.put(r.sessionID, event)
	r.mu.Unlock()

	waiting, stop := limited, context.CancelFunc(func() {})
	if isStart { // the bytes of an end went through already: leaving changes nothing to it
		waiting, stop = proxycore.GivenUpWhenLeft(limited, r.left)
	}
	defer stop()
	err := r.write(waiting, r.recording, e)
	if errors.Is(context.Cause(waiting), proxycore.ErrTransferGivenUp) {
		err = proxycore.ErrTransferGivenUp // even written meanwhile: nobody is there any more
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		if !isStart {
			delete(r.transfers, event.OperationID)
			r.order = without(r.order, t)
		}
		return nil
	}
	if ctx.Err() == nil && time.Since(begun) >= wait {
		r.exhausted = true
	}
	if isStart {
		end := event
		end.Phase, end.Status, end.Reason = "result", "incomplete", notTransmitted
		t.end.put(r.sessionID, end)
	}
	return err
}

func without(order []*sftpTransfer, done *sftpTransfer) []*sftpTransfer {
	for i, t := range order {
		if t == done {
			return append(order[:i:i], order[i+1:]...)
		}
	}
	return order
}

// OweBrowserSFTPTransfer keeps the end of an interrupted transfer for settle, unless its end is known.
func (r *browserSFTPEventRecorder) OweBrowserSFTPTransfer(event sshcodec.BrowserSFTPTransferEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.transfer(event.OperationID); !t.end.exists {
		t.end.put(r.sessionID, event)
	}
}

// write audits an event, then records it.
func (r *browserSFTPEventRecorder) write(ctx context.Context, recording sshcodec.TransferRecorder, e *sftpEvent) error {
	if err := r.audit(ctx, e); err != nil {
		return err
	}
	return record(ctx, recording, e)
}

func record(ctx context.Context, recording sshcodec.TransferRecorder, e *sftpEvent) error {
	if e.recorded {
		return nil
	}
	if err := recording.RecordTransfer(ctx, proxycore.TransferEvent{Line: e.event.String(), End: e.event.Phase == "result"}, nil); err != nil {
		return err
	}
	e.recorded = true
	return nil
}

func (r *browserSFTPEventRecorder) audit(ctx context.Context, e *sftpEvent) error {
	if e.audited {
		return nil
	}
	knows := func(context.Context) bool { return false }
	if asked, ok := r.auditor.(sftpAuditor); ok {
		knows = asked.KnowsRequestIDs
	}
	if e.refused || e.sent && !knows(ctx) {
		return fmt.Errorf("ssh-proxy: the Audit Service may not be sent this event again")
	}
	// An Audit Service that does not know request ids is asked once: it could write the event twice.
	retry := proxycore.RecordRetry{Attempts: 1, Wait: proxycore.RecordingWait, KnowsIDs: knows}
	_, err := retry.Do(ctx, func(ctx context.Context) (map[string]int64, error) {
		e.sent = true
		return nil, r.auditor.RecordBrowserSFTPTransfer(ctx, e.event)
	})
	var failure *proxycore.RecordFailure
	if errors.As(err, &failure) && failure.Refused {
		e.refused = true
	}
	e.audited = err == nil
	return err
}

// settle writes what the session left: the end of every transfer whose start may be in the audit. The
// target is closed: nobody waits for this but the evidence. recording is another tap: that of the session
// may have failed.
func (r *browserSFTPEventRecorder) settle(ctx context.Context, recording sshcodec.TransferRecorder) error {
	r.writing.Lock() // the event being written ends with the session
	defer r.writing.Unlock()
	r.closed = true
	r.mu.Lock()
	defer r.mu.Unlock()
	wait := r.wait
	if wait <= 0 {
		wait = proxycore.RecordingWait
	}
	if r.exhausted {
		wait = min(wait, lastTry)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wait)
	defer cancel()
	var failed error
	var ends []*sftpEvent
	for _, t := range r.order {
		if t.start.refused || !t.end.exists {
			continue
		}
		// A start that got no answer may be written or not: sent again, it is, once.
		err := r.audit(ctx, &t.start)
		if err == nil {
			err = r.audit(ctx, &t.end)
		}
		if failed = errors.Join(failed, err); err == nil {
			ends = append(ends, &t.end)
		}
	}
	for _, end := range ends { // the audit first: a recorder that does not answer must not delay it
		failed = errors.Join(failed, record(ctx, recording, end))
	}
	return errors.Join(failed, r.recording.Settle(ctx))
}
