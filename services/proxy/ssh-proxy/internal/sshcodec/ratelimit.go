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

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/terminalstream"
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

// limitedChannel is terminalstream.Limited for a client that is an ssh.Channel: the channel's other
// methods (exit status, standard error, close) stay the channel's, so the codec treats it as one.
type limitedChannel struct {
	ssh.Channel
	limited *terminalstream.Limited
}

func (l *limitedChannel) Read(p []byte) (int, error)  { return l.limited.Read(p) }
func (l *limitedChannel) Write(p []byte) (int, error) { return l.limited.Write(p) }

type limitedResizeChannel struct {
	*limitedChannel
	source terminalResizeSource
}

func (l *limitedResizeChannel) TerminalResizes() <-chan TerminalResize {
	return l.source.TerminalResizes()
}

func wrapLimitedChannel(ctx context.Context, channel ssh.Channel, up, down *terminalstream.Bucket) ssh.Channel {
	limited := terminalstream.NewLimited(ctx, channel, up, down)
	base := &limitedChannel{Channel: channel, limited: limited}
	if source, ok := channel.(terminalResizeSource); ok {
		return &limitedResizeChannel{limitedChannel: base, source: source}
	}
	return base
}

// SessionRateLimiter shares one upload and one download bucket across all channels belonging to
// the same SSH session. Local forwarding can open several direct-tcpip channels, but their
// aggregate throughput must remain bounded by SSH_SESSION_MAX_BYTES_PER_SECOND (ADR-0172).
type SessionRateLimiter struct {
	up, down *terminalstream.Bucket
	rate     int64
}

// NewSessionRateLimiter returns nil when rate is zero (no configured limit).
func NewSessionRateLimiter(rate int64) *SessionRateLimiter {
	if rate <= 0 {
		return nil
	}
	return &SessionRateLimiter{up: terminalstream.NewBucket(rate), down: terminalstream.NewBucket(rate), rate: rate}
}

// Rate returns the configured per-direction rate, or zero when unlimited.
func (r *SessionRateLimiter) Rate() int64 {
	if r == nil {
		return 0
	}
	return r.rate
}

// LimitChannel wraps a forwarded channel while preserving the ssh.Channel control methods.
func (r *SessionRateLimiter) LimitChannel(ctx context.Context, channel ssh.Channel) ssh.Channel {
	if r == nil || channel == nil {
		return channel
	}
	return wrapLimitedChannel(ctx, channel, r.up, r.down)
}

// limitClient bounds client at rate bytes a second each way; rate 0 leaves it as it is.
func limitClient(ctx context.Context, client io.ReadWriter, rate int64) io.ReadWriter {
	if rate <= 0 {
		return client
	}
	up, down := terminalstream.NewBucket(rate), terminalstream.NewBucket(rate)
	if ch, ok := client.(ssh.Channel); ok {
		return wrapLimitedChannel(ctx, ch, up, down)
	}
	return terminalstream.NewLimited(ctx, client, up, down)
}

// rateLimitLine is what the recording says of the limit, once, when the session opens.
func rateLimitLine(rate int64) string {
	return fmt.Sprintf("session rate limit: %d bytes/s each way", rate)
}
