package terminalstream

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

// Stream is a proxy's side of a browser terminal: what the operator types is read from it, what the
// target answers is written to it, both within the bounds of this contract. It never logs either.
type Stream struct {
	ctx        context.Context
	conn       *websocket.Conn
	mu         sync.Mutex
	pending    []byte
	resizes    chan Resize
	ready      chan struct{}
	readyOnce  sync.Once
	lastResize time.Time
}

// NewStream serves conn until ctx ends.
func NewStream(ctx context.Context, conn *websocket.Conn) *Stream {
	return &Stream{ctx: ctx, conn: conn, resizes: make(chan Resize, 1), ready: make(chan struct{})}
}

// MarkReady opens the outbound PTY gate only after the Gateway-facing ready
// control frame has been written successfully.
func (s *Stream) MarkReady() { s.readyOnce.Do(func() { close(s.ready) }) }

// TerminalResizes gives each size the browser asks for.
func (s *Stream) TerminalResizes() <-chan Resize { return s.resizes }

// Read returns what the operator typed. It refuses, for good, whatever is not text or a resize.
func (s *Stream) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		if len(s.pending) > 0 {
			n := copy(p, s.pending)
			s.pending = s.pending[n:]
			s.mu.Unlock()
			return n, nil
		}
		s.mu.Unlock()
		typ, data, err := s.conn.Read(s.ctx)
		if err != nil {
			return 0, err
		}
		switch typ {
		case websocket.MessageBinary:
			if err := ValidateBinaryFrame(data); err != nil {
				return 0, err
			}
			if !utf8.Valid(data) {
				return 0, fmt.Errorf("terminal input is not valid UTF-8")
			}
			s.mu.Lock()
			s.pending = data
			s.mu.Unlock()
		case websocket.MessageText:
			r, err := DecodeResize(data)
			if err != nil {
				return 0, err
			}
			if !s.lastResize.IsZero() && time.Since(s.lastResize) < time.Second {
				return 0, fmt.Errorf("terminal resize rate exceeded")
			}
			s.lastResize = time.Now()
			select {
			case s.resizes <- r:
			case <-s.ctx.Done():
				return 0, s.ctx.Err()
			default:
				return 0, fmt.Errorf("terminal resize queue is full")
			}
		default:
			return 0, ErrUnsupportedFrame
		}
	}
}

// Write sends what the target answers, once MarkReady was called.
func (s *Stream) Write(p []byte) (int, error) {
	select {
	case <-s.ready:
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	}
	if len(p) == 0 {
		return 0, nil
	}
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > MaxFrameBytes {
			n = MaxFrameBytes
		}
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		err := s.conn.Write(ctx, websocket.MessageBinary, p[:n])
		cancel()
		if err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

var _ io.ReadWriter = (*Stream)(nil)
