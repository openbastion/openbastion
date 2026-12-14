package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

type sshSFTPReady struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Channel  string `json:"channel"`
}

// handleSSHSFTP accepts only the Gateway's private mTLS WebSocket. The same
// one-use Broker ticket registry as native SSH and the browser terminal is used.
func (s *HTTPServer) handleSSHSFTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.SSH == nil || !s.SSH.WebSFTPEnabled || s.pending == nil || s.SSH.Pending != s.pending || s.Live == nil || s.SSH.Listener == nil || s.SSH.Listener.Live != s.Live {
		http.Error(w, "SFTP unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	ticket := ""
	if value := r.Header.Get("Authorization"); len(value) > len("Bearer ") && value[:len("Bearer ")] == "Bearer " {
		ticket = value[len("Bearer "):]
	}
	if ticket == "" {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	pending, err := s.pending.Consume(ticket)
	if err != nil {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "SFTP session ended")
	conn.SetReadLimit(sftpstream.MaxFrameBytes)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.SSH.serveWebSFTP(ctx, conn, pending)
}

type sshSFTPStream struct {
	ctx       context.Context
	conn      *websocket.Conn
	mu        sync.Mutex
	pending   []byte
	ready     chan struct{}
	readyOnce sync.Once
}

func newSSHSFTPStream(ctx context.Context, conn *websocket.Conn) *sshSFTPStream {
	return &sshSFTPStream{ctx: ctx, conn: conn, ready: make(chan struct{})}
}

func (s *sshSFTPStream) MarkReady() { s.readyOnce.Do(func() { close(s.ready) }) }

func (s *sshSFTPStream) Read(p []byte) (int, error) {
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
		if typ != websocket.MessageBinary {
			return 0, sftpstream.ErrUnsupportedFrame
		}
		if err := sftpstream.ValidateBinaryFrame(data); err != nil {
			return 0, err
		}
		s.mu.Lock()
		s.pending = data
		s.mu.Unlock()
	}
}

func (s *sshSFTPStream) Write(p []byte) (int, error) {
	select {
	case <-s.ready:
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	}
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > sftpstream.MaxFrameBytes {
			n = sftpstream.MaxFrameBytes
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

func (s *SSHServer) serveWebSFTP(ctx context.Context, ws *websocket.Conn, pending *infrastructure.PendingSession) {
	if pending == nil || (!pending.BrowserSFTPUploadEnabled && !pending.BrowserSFTPDownloadEnabled) || s.Listener == nil || s.Pending == nil || s.SFTPTransferAudit == nil || s.WebSFTPMaxBytesPerSecond < sftpstream.MinMaxBytesPerSecond || s.WebSFTPMaxBytesPerSecond > sftpstream.MaxMaxBytesPerSecond {
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid SFTP session")
		return
	}
	admission, err := s.Listener.AdmitSession(ctx, pending.SessionID, pending.BreakGlass)
	if err != nil {
		log.Printf("ssh-proxy: browser SFTP session %s refused: %v", pending.SessionID, err)
		_ = ws.Close(websocket.StatusPolicyViolation, "session unavailable")
		return
	}
	tap, err := s.Listener.Recording.NewTapFor(admission)
	if err != nil {
		log.Printf("ssh-proxy: browser SFTP recorder unavailable for session %s: %v", pending.SessionID, err)
		_ = ws.Close(websocket.StatusPolicyViolation, "recording unavailable")
		return
	}
	events := &browserSFTPEventRecorder{sessionID: pending.SessionID, recording: tap, auditor: s.SFTPTransferAudit}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	target, err := dialer.DialContext(ctx, "tcp", pending.TargetHost)
	if err != nil {
		log.Printf("ssh-proxy: browser SFTP target unavailable for session %s", pending.SessionID)
		_ = ws.Close(websocket.StatusPolicyViolation, "target unavailable")
		return
	}
	defer target.Close()
	deadline := time.Now().Add(sftpstream.MaxSessionDuration)
	if pending.ExpiresAt.Before(deadline) {
		deadline = pending.ExpiresAt
	}
	streamCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	stream := newSSHSFTPStream(streamCtx, ws)
	codec := &sshcodec.Codec{
		TargetUser: pending.TargetUser, SessionID: pending.SessionID,
		Recorder: tap, Events: events, DialTimeout: s.DialTimeout, TargetHost: pending.TargetHost,
		MaxBytesPerSecond: s.WebSFTPMaxBytesPerSecond, Mode: sshcodec.ModeSFTP, BrowserSFTP: true,
		BrowserSFTPUploadEnabled: pending.BrowserSFTPUploadEnabled, BrowserSFTPDownloadEnabled: pending.BrowserSFTPDownloadEnabled,
		OnReady: func() {
			msg, _ := json.Marshal(sshSFTPReady{Type: "ready", Protocol: "ssh", Channel: "sftp"})
			writeCtx, writeCancel := context.WithTimeout(streamCtx, 2*time.Second)
			err := ws.Write(writeCtx, websocket.MessageText, msg)
			writeCancel()
			if err != nil {
				_ = ws.Close(websocket.StatusInternalError, "SFTP attach failed")
				cancel()
				return
			}
			stream.MarkReady()
		},
	}
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, TargetHost: pending.TargetHost, ScopeToken: pending.ScopeToken, ExpiresAt: pending.ExpiresAt, BreakGlass: pending.BreakGlass, Admission: admission}
	if err := s.Listener.Serve(streamCtx, meta, codec, stream, target); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		log.Printf("ssh-proxy: browser SFTP session %s ended: %v", pending.SessionID, err)
	}
}

var _ io.ReadWriter = (*sshSFTPStream)(nil)

// browserSFTPEventRecorder sends transfer intent/results to Audit Service and also keeps the
// human-readable event in the session recording. Audit is authoritative and fail-closed.
type browserSFTPEventRecorder struct {
	sessionID string
	recording sshcodec.EventRecorder
	auditor   sshcodec.BrowserSFTPTransferAuditor
}

func (r *browserSFTPEventRecorder) RecordEvent(ctx context.Context, event string) error {
	return r.recording.RecordEvent(ctx, event)
}

func (r *browserSFTPEventRecorder) RecordBrowserSFTPTransfer(ctx context.Context, event sshcodec.BrowserSFTPTransferEvent) error {
	event.SessionID = r.sessionID
	if err := r.auditor.RecordBrowserSFTPTransfer(ctx, event); err != nil {
		return err
	}
	if err := r.recording.RecordEvent(ctx, event.String()); err != nil {
		// An intent whose session recording was refused never reaches the target. Close its
		// audit lifecycle with a failed result so it cannot be mistaken for a completed transfer.
		if event.Phase == "intent" {
			failed := event
			failed.Phase = "result"
			failed.Status = "failed"
			failed.Bytes = 0
			failed.DurationMS = 0
			failed.SHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
			_ = r.auditor.RecordBrowserSFTPTransfer(ctx, failed)
		}
		return err
	}
	return nil
}
