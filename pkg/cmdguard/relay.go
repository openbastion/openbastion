package cmdguard

import (
	"bytes"
	"context"
	"io"
	"log"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// The wait of a line for its recording (ADR-0245): Input.Write is held until the recorder answers, and
// Relay goes on reading the operator meanwhile, because Ctrl-C must be seen.

const (
	// waitOrdinary is how long a recording may take before Ctrl-C gives the line up. Below, Ctrl-C comes
	// after the line, as it was typed: it is for the program that the line runs.
	waitOrdinary = 500 * time.Millisecond
	// waitNotice is when the operator is told, and what they type is no longer kept for later.
	waitNotice = 2 * time.Second
	waitPoll   = 100 * time.Millisecond

	// maxTypedAhead bounds what is read of the operator before the target takes it.
	maxTypedAhead = 256 << 10
)

const (
	waitingNotice = "\r\nopenbastion: this command waits for its recording, which does not answer. It is not sent yet, and the session ends after 30 seconds. " +
		"Ctrl-C gives it up; other keys are ignored.\r\n"
	givenUpNotice = "\r\nopenbastion: given up, nothing was run. Press Enter for a prompt.\r\n"
)

// waitingLines is what Relay needs of the Recording Tap.
type waitingLines interface {
	Follow(ctx context.Context)
	WaitingSince() (time.Time, bool)
	GiveUp(since time.Time) bool
	Settle(ctx context.Context) error
}

// noLines is a recorder that never makes a line wait.
type noLines struct{}

func (noLines) Follow(context.Context)          {}
func (noLines) WaitingSince() (time.Time, bool) { return time.Time{}, false }
func (noLines) GiveUp(time.Time) bool           { return false }
func (noLines) Settle(context.Context) error    { return nil }

// typed is a chunk of what the operator types, or how their input ended.
type typed struct {
	keys []byte
	err  error
}

// Relay writes what the operator types to the target, until source ends, whose error it returns, or a line
// cannot be recorded, or ctx, which is that of the session, is over. screen is what the operator reads.
// left, which may be nil, is closed when the operator is gone: the end of source alone does not say so, a
// client may end its input and still wait for the output.
func (w *Input) Relay(ctx context.Context, source io.Reader, screen io.Writer, left <-chan struct{}) error {
	lines, ok := w.recorder.(waitingLines)
	if !ok {
		lines = noLines{}
	}
	lines.Follow(ctx)
	defer func() {
		go func() { // nobody waits for it: the session may be cut
			if err := lines.Settle(context.WithoutCancel(ctx)); err != nil {
				log.Printf("command-guard: the recording does not say that a command was given up: %v", err)
			}
		}()
	}()

	over := make(chan struct{})
	defer close(over)
	incoming := make(chan typed)
	go func() {
		buffer := make([]byte, 32<<10)
		for {
			n, err := source.Read(buffer)
			for _, t := range []typed{{keys: bytes.Clone(buffer[:n])}, {err: err}} {
				if len(t.keys) == 0 && t.err == nil {
					continue
				}
				select {
				case incoming <- t:
				case <-over:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	r := relay{input: w, lines: lines, screen: screen, incoming: incoming, left: left}
	for {
		if len(r.ahead) == 0 {
			if r.ended != nil {
				return r.ended
			}
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case t := <-incoming:
				r.take(t)
			}
			continue
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		keys := r.ahead[0]
		r.ahead, r.size = r.ahead[1:], r.size-len(keys)
		if err := r.write(keys); err != nil {
			return err
		}
	}
}

// relay is a Relay in progress.
type relay struct {
	input    *Input
	lines    waitingLines
	screen   io.Writer
	incoming <-chan typed
	left     <-chan struct{}

	ahead [][]byte // read, not written yet. Not joined: a guard tells a lone ESC by the end of its chunk
	size  int
	ended error // how the operator's input ended
	gone  bool  // the operator is
}

func (r *relay) take(t typed) {
	if t.err != nil {
		r.ended, r.incoming = t.err, nil
		// A terminal in a browser has no other end than its closing, which is not io.EOF.
		r.gone = r.gone || t.err != io.EOF
		return
	}
	r.ahead, r.size = append(r.ahead, t.keys), r.size+len(t.keys)
}

func (r *relay) forget() { r.ahead, r.size = nil, 0 }

func (r *relay) interrupted() bool {
	for _, keys := range r.ahead {
		if bytes.IndexByte(keys, ctrlC) >= 0 {
			return true
		}
	}
	return false
}

// write gives a chunk to the target, and reads the operator until it is taken.
func (r *relay) write(keys []byte) error {
	written := make(chan error, 1)
	go func() {
		_, err := r.input.Write(keys)
		written <- err
	}()
	tick := time.NewTicker(waitPoll)
	defer tick.Stop()
	var told time.Time // the line the operator was told of
	var givenUp bool
	for {
		incoming := r.incoming
		if r.size >= maxTypedAhead {
			incoming = nil
		}
		left := r.left
		if r.gone {
			left = nil
		}
		select {
		case err := <-written:
			if givenUp && err == nil {
				_, _ = io.WriteString(r.screen, givenUpNotice)
			}
			return err
		case t := <-incoming:
			r.take(t)
		case <-left:
			r.gone = true
		case <-tick.C:
		}
		since, waits := r.lines.WaitingSince()
		if !waits {
			continue
		}
		waited := time.Since(since)
		if waited >= waitOrdinary && (r.gone || r.interrupted()) && r.lines.GiveUp(since) {
			givenUp = true
			r.forget()
			continue
		}
		if waited >= waitNotice {
			r.forget()
			if !told.Equal(since) {
				told = since
				_, _ = io.WriteString(r.screen, waitingNotice)
			}
		}
	}
}

var _ waitingLines = (*proxycore.RecordingTap)(nil)
