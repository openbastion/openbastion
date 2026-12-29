package sshcodec

// The session's throughput, bounded (ADR-0172).

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"testing"
	"time"
)

func TestParseSessionRate_NoLimitByDefault_AndAWrongValueIsAnError(t *testing.T) {
	for _, v := range []string{"", "0"} {
		if n, err := ParseSessionRate(v); err != nil || n != 0 {
			t.Errorf("%q: %d %v, want no limit", v, n, err)
		}
	}
	for _, v := range []string{strconv.Itoa(MinSessionBytesPerSecond), "1048576", strconv.Itoa(MaxSessionBytesPerSecond)} {
		if n, err := ParseSessionRate(v); err != nil || strconv.FormatInt(n, 10) != v {
			t.Errorf("%q: %d %v, want accepted", v, n, err)
		}
	}
	for _, v := range []string{strconv.Itoa(MinSessionBytesPerSecond - 1), strconv.Itoa(MaxSessionBytesPerSecond + 1),
		"-1", "abc", "1.5", " 65536", "65536 ", "1e6", "0x10000", "00"} {
		if _, err := ParseSessionRate(v); err == nil {
			t.Errorf("%q accepted: a limit written wrong must stop the proxy", v)
		}
	}
}

type rw struct {
	io.Reader
	io.Writer
}

func TestLimitedClient_BothWaysHoldTheRate(t *testing.T) {
	const rate = 100_000
	data := bytes.Repeat([]byte("x"), 3*rate) // one second free, then two at the rate
	var sink bytes.Buffer
	l := limitClient(context.Background(), rw{bytes.NewReader(data), &sink}, rate)

	start := time.Now()
	if n, err := l.Write(data); err != nil || n != len(data) {
		t.Fatalf("write: %d %v", n, err)
	}
	if took := time.Since(start); took < 1900*time.Millisecond || took > 3*time.Second {
		t.Fatalf("300 kB at 100 kB/s, after one second's burst, written in %s: want about 2 s", took)
	}
	if !bytes.Equal(sink.Bytes(), data) {
		t.Fatal("the bytes written are not the bytes given")
	}

	start = time.Now()
	got, err := io.ReadAll(l)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read: %d bytes %v", len(got), err)
	}
	// Taken after each read: the last read's tokens are waited for too.
	if took := time.Since(start); took < 1900*time.Millisecond || took > 3*time.Second {
		t.Fatalf("300 kB read in %s: want about 2 s", took)
	}
}

func TestLimitClient_NoLimit_TheClientUntouched(t *testing.T) {
	c := rw{bytes.NewReader(nil), io.Discard}
	if got := limitClient(context.Background(), c, 0); got != io.ReadWriter(c) {
		t.Fatalf("rate 0 wrapped the client: %T", got)
	}
}

type resizeReadWriter struct {
	io.ReadWriter
	events chan TerminalResize
}

func (r resizeReadWriter) TerminalResizes() <-chan TerminalResize { return r.events }

func TestLimitedClientPreservesTerminalResizeEvents(t *testing.T) {
	events := make(chan TerminalResize, 1)
	inner := resizeReadWriter{ReadWriter: bytes.NewBuffer(nil), events: events}
	limited := limitClient(context.Background(), inner, MinSessionBytesPerSecond)
	source, ok := limited.(terminalResizeSource)
	if !ok {
		t.Fatal("rate-limited client lost terminal resize interface")
	}
	events <- TerminalResize{Cols: 100, Rows: 30}
	got := <-source.TerminalResizes()
	if got.Cols != 100 || got.Rows != 30 {
		t.Fatalf("resize=%+v", got)
	}
}

type resizeSSHChannel struct {
	*testSSHChannel
	events chan TerminalResize
}

func (r *resizeSSHChannel) TerminalResizes() <-chan TerminalResize { return r.events }

type testSSHChannel struct {
	bytes.Buffer
	stderr bytes.Buffer
}

func (c *testSSHChannel) Close() error                                   { return nil }
func (c *testSSHChannel) CloseWrite() error                              { return nil }
func (c *testSSHChannel) SendRequest(string, bool, []byte) (bool, error) { return false, nil }
func (c *testSSHChannel) Stderr() io.ReadWriter                          { return &c.stderr }

func TestSessionRateLimiterPreservesTerminalResizeEventsForSSHChannel(t *testing.T) {
	events := make(chan TerminalResize, 1)
	channel := &resizeSSHChannel{testSSHChannel: &testSSHChannel{}, events: events}
	limited := NewSessionRateLimiter(64<<10).LimitChannel(context.Background(), channel)
	source, ok := limited.(terminalResizeSource)
	if !ok {
		t.Fatal("rate-limited SSH channel lost its terminal resize interface")
	}
	events <- TerminalResize{Rows: 24, Cols: 80}
	if got := <-source.TerminalResizes(); got.Rows != 24 || got.Cols != 80 {
		t.Fatalf("resize event = %+v", got)
	}
}
