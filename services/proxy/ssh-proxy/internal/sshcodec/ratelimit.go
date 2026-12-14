package sshcodec

// The session's throughput, bounded by the proxy (ADR-0172): a token bucket for each way, filled
// at the rate the installation set, holding one second of it. A write over the bucket waits for
// its tokens; nothing is cut or refused. A cut session (revoked, expired) ends the wait at once:
// bounding the rate never delays a cut.

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// The bounds of SSH_SESSION_MAX_BYTES_PER_SECOND (ADR-0172 § 2): below 64 KiB/s a shell is
// already slow; above 10 GiB/s no link of today is bounded by it.
const (
	MinSessionBytesPerSecond = 64 << 10
	MaxSessionBytesPerSecond = 10 << 30
)

// ParseSessionRate reads SSH_SESSION_MAX_BYTES_PER_SECOND: absent or "0" is no limit (0);
// anything else must be an integer within the bounds, or it is an error — a limit written wrong
// must stop the proxy, not become no limit.
func ParseSessionRate(v string) (int64, error) {
	if v == "" || v == "0" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < MinSessionBytesPerSecond || n > MaxSessionBytesPerSecond {
		return 0, fmt.Errorf("SSH_SESSION_MAX_BYTES_PER_SECOND must be 0 (no limit) or an integer from %d to %d bytes per second, got %q",
			MinSessionBytesPerSecond, int64(MaxSessionBytesPerSecond), v)
	}
	return n, nil
}

// bucket is a token bucket: rate tokens a second, at most rate of them held (one second).
type bucket struct {
	mu     sync.Mutex
	rate   float64
	tokens float64
	last   time.Time
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error
}

func newBucket(rate int64) *bucket {
	return &bucket{rate: float64(rate), tokens: float64(rate), now: time.Now, sleep: sleepCtx, last: time.Now()}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// chunk is the most a single wait takes: the bucket's capacity, so that any write can be served.
func (b *bucket) chunk() int { return int(b.rate) }

// take waits until n tokens (n <= chunk()) are there, then takes them; ctx ends the wait.
func (b *bucket) take(ctx context.Context, n int) error {
	for {
		b.mu.Lock()
		now := b.now()
		b.tokens += now.Sub(b.last).Seconds() * b.rate
		if b.tokens > b.rate {
			b.tokens = b.rate
		}
		b.last = now
		if b.tokens >= float64(n) {
			b.tokens -= float64(n)
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((float64(n) - b.tokens) / b.rate * float64(time.Second))
		b.mu.Unlock()
		if err := b.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// limitedClient is the client's side of a session under a rate: what it sends (Read, client to
// target) and what it is sent (Write, target to client) each from their own bucket.
type limitedClient struct {
	ctx      context.Context
	inner    io.ReadWriter
	up, down *bucket
}

func (l *limitedClient) Read(p []byte) (int, error) {
	if c := l.up.chunk(); len(p) > c {
		p = p[:c]
	}
	n, err := l.inner.Read(p)
	if n > 0 {
		// Taken after the read: the next read waits for what this one brought in.
		if werr := l.up.take(l.ctx, n); werr != nil {
			return n, werr
		}
	}
	return n, err
}

// TerminalResizes preserves the terminal control side channel when a WebSocket
// stream is wrapped by the normal per-session byte limiter.
func (l *limitedClient) TerminalResizes() <-chan TerminalResize {
	if source, ok := l.inner.(terminalResizeSource); ok {
		return source.TerminalResizes()
	}
	return nil
}

func (l *limitedClient) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := len(p)
		if c := l.down.chunk(); n > c {
			n = c
		}
		if err := l.down.take(l.ctx, n); err != nil {
			return written, err
		}
		m, err := l.inner.Write(p[:n])
		written += m
		if err != nil {
			return written, err
		}
		p = p[n:]
	}
	return written, nil
}

// limitedChannel is limitedClient for a client that is an ssh.Channel: the channel's other
// methods (exit status, standard error, close) stay the channel's, so the codec treats it as one.
type limitedChannel struct {
	ssh.Channel
	limited *limitedClient
}

func (l *limitedChannel) Read(p []byte) (int, error)  { return l.limited.Read(p) }
func (l *limitedChannel) Write(p []byte) (int, error) { return l.limited.Write(p) }

// limitClient bounds client at rate bytes a second each way; rate 0 leaves it as it is.
func limitClient(ctx context.Context, client io.ReadWriter, rate int64) io.ReadWriter {
	if rate <= 0 {
		return client
	}
	l := &limitedClient{ctx: ctx, inner: client, up: newBucket(rate), down: newBucket(rate)}
	if ch, ok := client.(ssh.Channel); ok {
		return &limitedChannel{Channel: ch, limited: l}
	}
	return l
}

// rateLimitLine is what the recording says of the limit, once, when the session opens.
func rateLimitLine(rate int64) string {
	return fmt.Sprintf("session rate limit: %d bytes/s each way", rate)
}
