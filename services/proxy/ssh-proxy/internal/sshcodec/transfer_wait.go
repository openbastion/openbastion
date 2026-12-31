package sshcodec

import (
	"context"
	"errors"
	"io"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// How a transfer waits for its recording (ADR-0246).

// transferNoticeAfter is how long an event waits before the client is told.
const transferNoticeAfter = 2 * time.Second

const transferNotice = "openbastion: this transfer waits for its recording, which does not answer. " +
	"It goes on by itself, or the session ends after 30 seconds. Close your client to give it up.\n"

// TransferRecorder is an EventRecorder that can wait (proxycore.RecordingTap). The browser's file explorer
// has none: its evidence goes to the Audit Service, which would record it twice (ADR-0202).
type TransferRecorder interface {
	RecordTransfer(ctx context.Context, event proxycore.TransferEvent, left <-chan struct{}) error
	Settle(ctx context.Context) error
}

// patientEvents records the events of a native client's transfer.
type patientEvents struct {
	EventRecorder
	recorder TransferRecorder
	left     <-chan struct{}
	notice   func()
	after    time.Duration
}

// transferEvents is what records the transfer with client.
func (c *Codec) transferEvents(client io.ReadWriter) EventRecorder {
	recorder, ok := c.Events.(TransferRecorder)
	if !ok || c.BrowserSFTP {
		return c.Events
	}
	return &patientEvents{EventRecorder: c.Events, recorder: recorder, left: c.OperatorLeft, after: transferNoticeAfter,
		notice: func() { say(client, transferNotice) }}
}

func (p *patientEvents) record(ctx context.Context, event proxycore.TransferEvent, left <-chan struct{}) error {
	told := time.AfterFunc(p.after, p.notice)
	defer told.Stop()
	return p.recorder.RecordTransfer(ctx, event, left)
}

// recordBefore records what is about to reach the target. The client gives it up by leaving.
func recordBefore(ctx context.Context, events EventRecorder, line string) error {
	if p, ok := events.(*patientEvents); ok {
		return p.record(ctx, proxycore.TransferEvent{Line: line}, p.left)
	}
	return events.RecordEvent(ctx, line)
}

// recordFileEnd records a file whose content went through, before its end does.
func recordFileEnd(ctx context.Context, events EventRecorder, line string) error {
	if p, ok := events.(*patientEvents); ok {
		return p.record(ctx, proxycore.TransferEvent{Line: line, End: true}, p.left)
	}
	return events.RecordEvent(ctx, line)
}

// recordTransferEnd records what a transfer did. It is over: a client that leaves changes nothing to it.
func recordTransferEnd(ctx context.Context, events EventRecorder, line string) error {
	if p, ok := events.(*patientEvents); ok {
		return p.record(ctx, proxycore.TransferEvent{Line: line, End: true}, nil)
	}
	return events.RecordEvent(ctx, line)
}

// settle records what was given up, if anything was.
func settle(ctx context.Context, events EventRecorder) error {
	if p, ok := events.(*patientEvents); ok {
		return p.recorder.Settle(context.WithoutCancel(ctx))
	}
	return nil
}

// sayLimit bounds how long a session that ends waits for a client that reads nothing.
const sayLimit = time.Second

// say writes to the standard error of the client: its standard output carries the protocol.
func say(client io.ReadWriter, message string) {
	ch, ok := client.(ssh.Channel)
	if !ok || message == "" {
		return
	}
	said := make(chan struct{})
	go func() { // ends with the channel at the latest
		defer close(said)
		_, _ = io.WriteString(ch.Stderr(), message)
	}()
	select {
	case <-said:
	case <-time.After(sayLimit):
	}
}

// whyEnded is what ended a transfer: the session being cut, before what the cut broke.
func whyEnded(ctx context.Context, errs ...error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return proxycore.ErrSessionExpired
		}
		return context.Cause(ctx)
	}
	for _, err := range errs {
		if err != nil && err != io.EOF {
			return err
		}
	}
	return nil
}
