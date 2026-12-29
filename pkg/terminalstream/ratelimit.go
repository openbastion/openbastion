package terminalstream

// The throughput of a session, bounded by its proxy (ADR-0172): a token bucket for each way, filled at
// the rate the installation set, holding one second of it. A write over the bucket waits for its
// tokens; nothing is cut or refused. A cut session ends the wait at once.

import (
	"context"
	"io"
	"sync"
	"time"
)

// Bucket is a token bucket: rate tokens a second, at most rate of them held (one second).
type Bucket struct {
	mu     sync.Mutex
	rate   float64
	tokens float64
	last   time.Time
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error
}

// NewBucket is a full bucket of rate bytes.
func NewBucket(rate int64) *Bucket {
	return &Bucket{rate: float64(rate), tokens: float64(rate), now: time.Now, sleep: sleepCtx, last: time.Now()}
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

// Chunk is the most a single wait takes: the bucket's capacity, so that any write can be served.
func (b *Bucket) Chunk() int { return int(b.rate) }

// Take waits until n tokens (n <= Chunk()) are there, then takes them; ctx ends the wait.
func (b *Bucket) Take(ctx context.Context, n int) error {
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

// Limited is the client's side of a session under a rate: what it sends (Read, client to
// target) and what it is sent (Write, target to client) each from their own bucket.
type Limited struct {
	ctx      context.Context
	inner    io.ReadWriter
	up, down *Bucket
}

// NewLimited bounds inner by a bucket each way, which other streams may share.
func NewLimited(ctx context.Context, inner io.ReadWriter, up, down *Bucket) *Limited {
	return &Limited{ctx: ctx, inner: inner, up: up, down: down}
}

func (l *Limited) Read(p []byte) (int, error) {
	if c := l.up.Chunk(); len(p) > c {
		p = p[:c]
	}
	n, err := l.inner.Read(p)
	if n > 0 {
		// Taken after the read: the next read waits for what this one brought in.
		if werr := l.up.Take(l.ctx, n); werr != nil {
			return n, werr
		}
	}
	return n, err
}

// TerminalResizes preserves the terminal control side channel when a WebSocket
// stream is wrapped by the normal per-session byte limiter.
func (l *Limited) TerminalResizes() <-chan Resize {
	if source, ok := l.inner.(interface{ TerminalResizes() <-chan Resize }); ok {
		return source.TerminalResizes()
	}
	return nil
}

func (l *Limited) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := len(p)
		if c := l.down.Chunk(); n > c {
			n = c
		}
		if err := l.down.Take(l.ctx, n); err != nil {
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

// Limit bounds inner at rate bytes a second each way.
func Limit(ctx context.Context, inner io.ReadWriter, rate int64) *Limited {
	return NewLimited(ctx, inner, NewBucket(rate), NewBucket(rate))
}
