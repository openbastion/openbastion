package rdp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
)

// A read that fails ends as ErrMCSConnection, says how by a name from a fixed vocabulary, keeps the
// error for errors.Is, and never prints the error's own text: an address or a port of the target
// stays out of the message, and so out of the proxy's logs.

// failingReader gives prefix, then fails with err.
type failingReader struct {
	prefix []byte
	err    error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		return n, nil
	}
	return 0, r.err
}

func target(err error) error {
	addr := &net.TCPAddr{IP: net.IPv4(10, 0, 4, 12), Port: 3389}
	return &net.OpError{Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.IPv4(172, 18, 0, 1), Port: 50211}, Addr: addr, Err: err}
}

var readEnds = []struct {
	name string
	err  error
	is   error
	want string
}{
	{"closed", io.EOF, io.EOF, "the target closed the connection"},
	{"reset", target(os.NewSyscallError("read", syscall.ECONNRESET)), syscall.ECONNRESET, "the connection was reset"},
	{"timed out", target(os.ErrDeadlineExceeded), os.ErrDeadlineExceeded, "the read timed out"},
	{"closed here", target(net.ErrClosed), net.ErrClosed, "the connection was closed on this side"},
	{"cancelled", context.Canceled, context.Canceled, "the read was cancelled"},
	{"TLS alert", &net.OpError{Op: "remote error", Err: errors.New("tls: internal error")}, nil, "the target sent a TLS alert (tls: internal error)"},
	{"unknown", target(errors.New("something else at 10.0.4.12:3389")), nil, "the read failed"},
}

func requireNamedReadFailure(t *testing.T, err error, is error, want string) {
	t.Helper()
	if !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("%v: not ErrMCSConnection", err)
	}
	if is != nil && !errors.Is(err, is) {
		t.Fatalf("%v: the read's own error is lost", err)
	}
	if !strings.HasSuffix(err.Error(), ": "+want) {
		t.Fatalf("%q does not say %q", err, want)
	}
	for _, leak := range []string{"10.0.4.12", "3389", "172.18.0.1", "50211", "something else"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("%q prints the read's own error (%s)", err, leak)
		}
	}
}

func TestRDPReadFailure_TheUpdateStreamSaysHowItEnded(t *testing.T) {
	for _, c := range readEnds {
		t.Run(c.name, func(t *testing.T) {
			// Fast-Path and slow-path, at the first byte and between header bytes. The end of the
			// stream after part of a field is io.ErrUnexpectedEOF (io.ReadFull): in the middle.
			for _, prefix := range [][]byte{nil, {0x00}, {0x03, 0x00}, {0x00, 0x80}} {
				_, _, err := readRDPServerUpdatePacket(&failingReader{prefix: prefix, err: c.err}, maxRDPFastPathPacket)
				is, want := c.is, c.want
				if c.err == io.EOF && len(prefix) == 2 && prefix[0] == 0x03 {
					is, want = io.ErrUnexpectedEOF, "the connection ended in the middle of a packet"
				}
				requireNamedReadFailure(t, err, is, want)
			}
		})
	}
}

func TestRDPReadFailure_ATPKTSaysHowItEnded_AndWhatWasRead(t *testing.T) {
	for _, c := range readEnds {
		t.Run(c.name, func(t *testing.T) {
			_, headerErr := readTPKTPacket(&failingReader{err: c.err}, maxTPKTPacket)
			requireNamedReadFailure(t, headerErr, c.is, c.want)
			err := headerErr
			if !strings.Contains(err.Error(), ": reading TPKT header: ") {
				t.Fatalf("%q does not say what was read", err)
			}
			_, err = readTPKTPacket(&failingReader{prefix: []byte{3, 0, 0, 20, 1}, err: c.err}, maxTPKTPacket)
			if c.err == io.EOF {
				requireNamedReadFailure(t, err, io.ErrUnexpectedEOF, "the connection ended in the middle of a packet")
			} else {
				requireNamedReadFailure(t, err, c.is, c.want)
			}
			if !strings.Contains(err.Error(), ": reading TPKT payload (16 bytes): ") {
				t.Fatalf("%q does not say what was read", err)
			}
			// A step that read nothing says which, and keeps the name.
			err = rdpReadError("waiting for the Demand Active", headerErr)
			requireNamedReadFailure(t, err, c.is, c.want)
			if !strings.Contains(err.Error(), ": waiting for the Demand Active: ") {
				t.Fatalf("%q does not say the step", err)
			}
		})
	}
}

// A packet cut short by the end of the stream says so, not that the target closed between two.
func TestRDPReadFailure_APacketCutShortSaysSo(t *testing.T) {
	_, err := readTPKTPacket(bytes.NewReader([]byte{3, 0, 0, 20, 1, 2}), maxTPKTPacket)
	requireNamedReadFailure(t, err, io.ErrUnexpectedEOF, "the connection ended in the middle of a packet")
	_, _, err = readRDPServerUpdatePacket(bytes.NewReader([]byte{0x00, 0x09, 1, 2}), maxRDPFastPathPacket)
	requireNamedReadFailure(t, err, io.ErrUnexpectedEOF, "the connection ended in the middle of a packet")
}

// What is not a read that failed keeps its own words: a refusal stays a refusal.
func TestRDPReadFailure_ARefusalIsNotNamedAsAReadThatFailed(t *testing.T) {
	_, err := readTPKTPacket(bytes.NewReader([]byte{4, 0, 0, 20}), maxTPKTPacket)
	if !errors.Is(err, ErrMCSConnection) || !strings.Contains(err.Error(), "unexpected response header") {
		t.Fatalf("%v", err)
	}
	stepped := rdpReadError("finalization", err)
	if !errors.Is(stepped, ErrMCSConnection) || !strings.Contains(stepped.Error(), "finalization: ") ||
		!strings.Contains(stepped.Error(), "unexpected response header") || strings.Contains(stepped.Error(), "the read failed") {
		t.Fatalf("%v", stepped)
	}
	_, _, err = readRDPServerUpdatePacket(bytes.NewReader([]byte{0x03, 0x00, 0xff, 0xff}), 0x1000)
	if !errors.Is(err, ErrMCSConnection) || !strings.Contains(err.Error(), "TPKT of 65535 bytes") {
		t.Fatalf("%v", err)
	}
}
