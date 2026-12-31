package cmdguard

import (
	"context"
	"errors"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// Input is the one way to the target's input: what the operator types, recorded and under the policy of
// the account if there is one, and a secret the proxy types, never recorded, cannot interleave.
type Input struct {
	mu       sync.Mutex
	writer   io.Writer
	guard    *Guard // nil without a policy
	recorder io.Writer
}

// NewInput serves target. The guard is that of New, nil included; it records what it lets through by
// itself, and recorder is used without one.
func NewInput(target io.Writer, guard *Guard, recorder io.Writer) *Input {
	in := &Input{writer: target, guard: guard, recorder: recorder}
	if guard != nil {
		guard.lock = &in.mu
	}
	return in
}

// Write passes on what the operator types. An error ends the session: a line was not recorded
// (ADR-0008), or the target is gone.
func (w *Input) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.guard != nil {
		if err := w.guard.write(p, w.writer); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if w.recorder != nil {
		n, err := w.recorder.Write(p)
		if errors.Is(err, proxycore.ErrLineGivenUp) {
			// The target has the beginning of the line: it is given the Ctrl-C, recorded like any other.
			interrupt := []byte{ctrlC}
			if _, err = w.recorder.Write(interrupt); err == nil {
				_, err = w.writer.Write(interrupt)
			}
			return len(p), err
		}
		if err != nil {
			return 0, err
		}
		if n != len(p) {
			return 0, io.ErrShortWrite
		}
	}
	return w.writer.Write(p)
}

// End is called when the operator's input ends, before the target's is closed.
func (w *Input) End() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.guard != nil {
		w.guard.end(w.writer)
	}
}

// Stop is called when the session is over. It is not waited for: whoever has the lock may be writing to
// an operator who no longer reads.
func (w *Input) Stop() {
	if w.guard != nil {
		go w.guard.stop()
	}
}

// Leave is Stop for a proxy that types something to end the shell of a session that is over: a line the
// operator did not submit is erased on target first, or a shell could run it. erased is closed once it is,
// and over once the audit and the recording also have what did not run. Neither needs to be waited for
// longer than is reasonable.
func (w *Input) Leave(target io.Writer) (erased, over <-chan struct{}) {
	first, last := make(chan struct{}), make(chan struct{})
	if w.guard == nil {
		close(first)
		close(last)
		return first, last
	}
	go func() {
		defer close(last)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.guard.eraseUnsent(target)
		close(first)
		w.guard.endHeld()
	}()
	return first, last
}

// Resize runs send, which changes the size of the target's terminal, and must be called for each such change:
// a shell may lose what is typed. It waits for a line that is being decided of or sent.
func (w *Input) Resize(send func() error) error {
	if w.guard == nil {
		return send()
	}
	return w.guard.resize(send)
}

// WithExclusiveInput runs operation while the operator can type nothing.
func (w *Input) WithExclusiveInput(ctx context.Context, operation func() error) error {
	if w == nil || ctx == nil || operation == nil {
		return proxycore.ErrSecretInjectionInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// Revocation can cancel the relay while this operation waits behind ordinary
	// operator input. Recheck after acquiring the mutex so a queued secret is
	// never written into a session that has already been cut.
	if err := ctx.Err(); err != nil {
		return err
	}
	return operation()
}

// TypeSecret types one line into the active terminal. The caller owns and purges the supplied buffer;
// this method neither copies nor retains it.
func (w *Input) TypeSecret(ctx context.Context, secret []byte) error {
	if w == nil || w.writer == nil || ctx == nil || ctx.Err() != nil || len(secret) == 0 || !utf8.Valid(secret) {
		return proxycore.ErrSecretInjectionInvalid
	}
	for remaining := secret; len(remaining) > 0; {
		r, size := utf8.DecodeRune(remaining)
		if size == 0 || (r == utf8.RuneError && size == 1) || r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
			return proxycore.ErrSecretInjectionInvalid
		}
		remaining = remaining[size:]
	}
	if w.guard != nil {
		// The Enter that ends the secret would run what the operator typed before it, unjudged.
		if w.guard.pendingLine() || w.guard.openConstruct() {
			return proxycore.ErrSecretInjectionInvalid
		}
		if err := w.guard.beforeSecret(w.writer); err != nil {
			return err
		}
	}
	if _, err := w.writer.Write(secret); err != nil {
		return err
	}
	_, err := io.WriteString(w.writer, "\r")
	return err
}

var (
	_ proxycore.SecretTyper            = (*Input)(nil)
	_ proxycore.SecretInputTransaction = (*Input)(nil)
)
