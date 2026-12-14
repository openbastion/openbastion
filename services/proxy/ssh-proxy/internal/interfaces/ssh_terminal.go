package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

const sshTerminalSubprotocol = terminalstream.ProxySubprotocol

type sshTerminalReady struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Channel  string `json:"channel"`
}

// handleSSHTerminal accepts only the Gateway's private mTLS channel. The
// connection ticket is consumed from the exact PendingSessions registry used
// by the native SSH listener; no target or identity fields are accepted here.
func (s *HTTPServer) handleSSHTerminal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.SSH == nil || s.pending == nil || s.SSH.Pending != s.pending || s.Live == nil || s.SSH.Listener == nil || s.SSH.Listener.Live != s.Live {
		http.Error(w, "terminal unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	authorization := r.Header.Get("Authorization")
	ticket, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || ticket == "" {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	pending, err := s.pending.Consume(ticket)
	if err != nil {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sshTerminalSubprotocol}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "session ended")
	conn.SetReadLimit(terminalstream.MaxFrameBytes)
	attachCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.SSH.serveWebTerminal(attachCtx, conn, pending)
}

type sshTerminalStream struct {
	ctx        context.Context
	conn       *websocket.Conn
	mu         sync.Mutex
	pending    []byte
	resizes    chan sshcodec.TerminalResize
	ready      chan struct{}
	readyOnce  sync.Once
	lastResize time.Time
}

func newSSHTerminalStream(ctx context.Context, conn *websocket.Conn) *sshTerminalStream {
	return &sshTerminalStream{ctx: ctx, conn: conn, resizes: make(chan sshcodec.TerminalResize, 1), ready: make(chan struct{})}
}

// MarkReady opens the outbound PTY gate only after the Gateway-facing ready
// control frame has been written successfully.
func (s *sshTerminalStream) MarkReady()                                      { s.readyOnce.Do(func() { close(s.ready) }) }
func (s *sshTerminalStream) TerminalResizes() <-chan sshcodec.TerminalResize { return s.resizes }
func (s *sshTerminalStream) Read(p []byte) (int, error) {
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
			if err := terminalstream.ValidateBinaryFrame(data); err != nil {
				return 0, err
			}
			if !utf8.Valid(data) {
				return 0, fmt.Errorf("terminal input is not valid UTF-8")
			}
			s.mu.Lock()
			s.pending = data
			s.mu.Unlock()
		case websocket.MessageText:
			r, err := terminalstream.DecodeResize(data)
			if err != nil {
				return 0, err
			}
			if !s.lastResize.IsZero() && time.Since(s.lastResize) < time.Second {
				return 0, fmt.Errorf("terminal resize rate exceeded")
			}
			s.lastResize = time.Now()
			select {
			case s.resizes <- sshcodec.TerminalResize{Columns: r.Cols, Rows: r.Rows}:
			case <-s.ctx.Done():
				return 0, s.ctx.Err()
			default:
				return 0, fmt.Errorf("terminal resize queue is full")
			}
		default:
			return 0, terminalstream.ErrUnsupportedFrame
		}
	}
}
func (s *sshTerminalStream) Write(p []byte) (int, error) {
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
		if n > terminalstream.MaxFrameBytes {
			n = terminalstream.MaxFrameBytes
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

func (s *SSHServer) serveWebTerminal(ctx context.Context, ws *websocket.Conn, pending *infrastructure.PendingSession) {
	if pending == nil || s.Listener == nil || s.Pending == nil || s.WebTerminalMaxBytesPerSecond < terminalstream.MinMaxBytesPerSecond || s.WebTerminalMaxBytesPerSecond > terminalstream.MaxMaxBytesPerSecond {
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid session")
		return
	}
	admission, err := s.Listener.AdmitSession(ctx, pending.SessionID, pending.BreakGlass)
	if err != nil {
		log.Printf("ssh-proxy: web terminal session %s refused: %v", pending.SessionID, err)
		_ = ws.Close(websocket.StatusPolicyViolation, "session unavailable")
		return
	}
	tap, err := s.Listener.Recording.NewTapFor(admission)
	if err != nil {
		log.Printf("ssh-proxy: web terminal recorder unavailable for session %s: %v", pending.SessionID, err)
		_ = ws.Close(websocket.StatusPolicyViolation, "recording unavailable")
		return
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	target, err := dialer.DialContext(ctx, "tcp", pending.TargetHost)
	if err != nil {
		log.Printf("ssh-proxy: web terminal target unavailable for session %s: %v", pending.SessionID, err)
		_ = ws.Close(websocket.StatusPolicyViolation, "target unavailable")
		return
	}
	defer target.Close()
	stream := newSSHTerminalStream(ctx, ws)
	ready := make(chan struct{})
	var readyOnce sync.Once
	codec := &sshcodec.Codec{TargetUser: pending.TargetUser, SessionID: pending.SessionID, SecretInputRecorder: tap, SecretTyperReady: s.SecretTyperReady, Recorder: tap, OutputObserver: tap.Output(), DialTimeout: s.DialTimeout, TargetHost: pending.TargetHost, MaxBytesPerSecond: s.WebTerminalMaxBytesPerSecond, Events: tap, OnReady: func() {
		log.Printf("ssh-proxy: web terminal session %s target shell ready", pending.SessionID)
		readyOnce.Do(func() { close(ready) })
	}}
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, TargetHost: pending.TargetHost, ScopeToken: pending.ScopeToken, ExpiresAt: pending.ExpiresAt, BreakGlass: pending.BreakGlass, Admission: admission}
	serveDone := make(chan error, 1)
	go func() { serveDone <- s.Listener.Serve(ctx, meta, codec, stream, target) }()
	select {
	case <-ready:
		msg, _ := json.Marshal(sshTerminalReady{Type: "ready", Protocol: "ssh", Channel: "terminal"})
		writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = ws.Write(writeCtx, websocket.MessageText, msg)
		cancel()
		if err != nil {
			_ = ws.Close(websocket.StatusInternalError, "terminal attach failed")
			return
		}
		stream.MarkReady()
	case err = <-serveDone:
		if err != nil {
			log.Printf("ssh-proxy: web terminal session %s failed before ready: %v", pending.SessionID, err)
		}
		_ = ws.Close(websocket.StatusPolicyViolation, "session unavailable")
		return
	case <-ctx.Done():
		_ = ws.Close(websocket.StatusNormalClosure, "session ended")
		return
	case <-time.After(terminalstream.ProxyReadyTimeoutSeconds * time.Second):
		_ = ws.Close(websocket.StatusPolicyViolation, "session setup timeout")
		return
	}
	select {
	case err = <-serveDone:
		if err != nil && !errors.Is(err, io.EOF) {
			log.Printf("ssh-proxy: web terminal session %s ended: %v", pending.SessionID, err)
		}
	case <-ctx.Done():
	}
}

var _ io.ReadWriter = (*sshTerminalStream)(nil)
