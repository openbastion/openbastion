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

// fakeClock: time moves only when the bucket sleeps.
type fakeClock struct {
	t     time.Time
	slept []time.Duration
}

func (f *fakeClock) now() time.Time { return f.t }
func (f *fakeClock) sleep(_ context.Context, d time.Duration) error {
	f.slept = append(f.slept, d)
	f.t = f.t.Add(d)
	return nil
}

func fakeBucket(rate int64) (*bucket, *fakeClock) {
	c := &fakeClock{t: time.Unix(0, 0)}
	b := newBucket(rate)
	b.now, b.sleep, b.last = c.now, c.sleep, c.t
	return b, c
}

func TestBucket_OneSecondAtOnce_ThenTheRate(t *testing.T) {
	b, c := fakeBucket(1000)
	if err := b.take(context.Background(), 1000); err != nil || len(c.slept) != 0 {
		t.Fatalf("the first second's worth waited: %v %v", c.slept, err)
	}
	if err := b.take(context.Background(), 500); err != nil {
		t.Fatal(err)
	}
	if len(c.slept) != 1 || c.slept[0] != 500*time.Millisecond {
		t.Fatalf("500 bytes at 1000/s waited %v, want 500ms", c.slept)
	}
	// Idle for ten seconds: the bucket holds one second, not ten.
	c.t = c.t.Add(10 * time.Second)
	c.slept = nil
	if err := b.take(context.Background(), 1000); err != nil || len(c.slept) != 0 {
		t.Fatalf("a full bucket waited: %v", c.slept)
	}
	if err := b.take(context.Background(), 1); err != nil || len(c.slept) == 0 {
		t.Fatalf("the bucket held more than one second: %v", c.slept)
	}
}

func TestBucket_ACutEndsTheWaitAtOnce(t *testing.T) {
	b := newBucket(MinSessionBytesPerSecond)
	ctx, cut := context.WithCancel(context.Background())
	if err := b.take(ctx, b.chunk()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.take(ctx, b.chunk()) }() // a second's wait
	time.Sleep(50 * time.Millisecond)
	cutAt := time.Now()
	cut()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the wait ended without an error after the cut")
		}
		if took := time.Since(cutAt); took > 100*time.Millisecond {
			t.Fatalf("the wait ended %s after the cut", took)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the wait outlived the cut")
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
	events <- TerminalResize{Columns: 100, Rows: 30}
	got := <-source.TerminalResizes()
	if got.Columns != 100 || got.Rows != 30 {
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
	events <- TerminalResize{Rows: 24, Columns: 80}
	if got := <-source.TerminalResizes(); got.Rows != 24 || got.Columns != 80 {
		t.Fatalf("resize event = %+v", got)
	}
}
