package rdp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
)

// rdpReadFailure is a read from the target that failed, said by a name from a fixed vocabulary:
// how the stream ended (closed, cut, reset, timed out, a TLS alert), never the error's own text,
// which carries addresses and ports. The error itself stays reachable to errors.Is and errors.As.
// A bare ErrMCSConnection once said nothing of a connection Windows had replaced: the CI's logs
// showed "malformed or unsupported" where the target had only closed the stream (#413).
type rdpReadFailure struct {
	name string
	err  error
}

func (f rdpReadFailure) Error() string { return f.name }
func (f rdpReadFailure) Unwrap() error { return f.err }

// nameRDPReadFailure names how a read ended; what it does not know is "the read failed".
func nameRDPReadFailure(err error) string {
	var op *net.OpError
	switch {
	case errors.Is(err, io.EOF):
		return "the target closed the connection"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection ended in the middle of a packet"
	case errors.Is(err, syscall.ECONNRESET):
		return "the connection was reset"
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "the read timed out"
	case errors.Is(err, net.ErrClosed):
		return "the connection was closed on this side"
	case errors.Is(err, context.Canceled):
		return "the read was cancelled"
	case errors.As(err, &op) && op.Op == "remote error":
		// crypto/tls reports an alert received from the peer this way; the alert's own text is
		// crypto/tls's fixed name for it ("tls: internal error"), not anything the target wrote.
		return "the target sent a TLS alert (" + op.Err.Error() + ")"
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "the read timed out"
	}
	return "the read failed"
}

// rdpReadError is ErrMCSConnection for a read that failed, with how: "rdp: malformed or
// unsupported MCS/GCC connection exchange: the target closed the connection". what, when given,
// names what was being read. An error that is not a read failure (a TPKT of the wrong length, a
// header refused) keeps its own words.
func rdpReadError(what string, err error) error {
	var failure rdpReadFailure
	if !errors.As(err, &failure) {
		if errors.Is(err, ErrMCSConnection) {
			if what == "" {
				return err
			}
			return fmt.Errorf("%s: %w", what, err)
		}
		failure = rdpReadFailure{name: nameRDPReadFailure(err), err: err}
	}
	if what == "" {
		return fmt.Errorf("%w: %w", ErrMCSConnection, failure)
	}
	return fmt.Errorf("%w: %s: %w", ErrMCSConnection, what, failure)
}
