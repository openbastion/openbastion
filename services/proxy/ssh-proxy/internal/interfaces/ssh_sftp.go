package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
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

// sshSFTPStream reads its frames ahead, so that the departure of the explorer is known while nothing reads.
type sshSFTPStream struct {
	ctx       context.Context
	conn      *websocket.Conn
	pending   []byte
	frames    chan []byte
	failure   error         // why there is no other frame; read once frames is closed
	left      chan struct{} // closed with frames
	ready     chan struct{}
	readyOnce sync.Once
}

// sftpFramesAhead bounds what is read ahead. The portal sends one request at a time: a client that fills
// this only delays the news of its own departure.
const sftpFramesAhead = 8

func newSSHSFTPStream(ctx context.Context, conn *websocket.Conn) *sshSFTPStream {
	s := &sshSFTPStream{ctx: ctx, conn: conn, ready: make(chan struct{}), frames: make(chan []byte, sftpFramesAhead), left: make(chan struct{})}
	go s.receive()
	return s
}

func (s *sshSFTPStream) MarkReady() { s.readyOnce.Do(func() { close(s.ready) }) }

// receive ends with the connection or with ctx.
func (s *sshSFTPStream) receive() {
	defer close(s.left)
	defer close(s.frames)
	for {
		typ, data, err := s.conn.Read(s.ctx)
		if err == nil && typ != websocket.MessageBinary {
			err = sftpstream.ErrUnsupportedFrame
		}
		if err == nil {
			err = sftpstream.ValidateBinaryFrame(data)
		}
		if err != nil {
			s.failure = err
			return
		}
		select {
		case s.frames <- data:
		case <-s.ctx.Done():
			s.failure = s.ctx.Err()
			return
		}
	}
}

func (s *sshSFTPStream) Read(p []byte) (int, error) {
	if len(s.pending) == 0 {
		data, ok := <-s.frames
		if !ok {
			return 0, s.failure
		}
		s.pending = data
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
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
	target, err := s.dialTarget(ctx, pending)
	if err != nil {
		_ = ws.Close(websocket.StatusPolicyViolation, unavailableReason(err))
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
	events := &browserSFTPEventRecorder{sessionID: pending.SessionID, recording: tap, auditor: s.SFTPTransferAudit, left: stream.left}
	if asked, ok := s.SFTPTransferAudit.(sftpAuditor); ok {
		asked.KnowsRequestIDs(ctx) // now: it may be the one that does not answer when the question matters
	}
	codec := &sshcodec.Codec{
		TargetUser: pending.TargetUser, AccountID: pending.AccountID, SessionID: pending.SessionID,
		Recorder: tap, Events: events, DialTimeout: s.DialTimeout, TargetHost: pending.TargetHost, Site: pending.Site,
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
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, TargetHost: pending.TargetHost, Site: pending.Site, ScopeToken: pending.ScopeToken, ExpiresAt: pending.ExpiresAt, BreakGlass: pending.BreakGlass, Admission: admission}
	defer s.Listener.Live.Hold()() // until the audit has the end of every transfer
	served := s.Listener.Serve(streamCtx, meta, codec, stream, target)
	if served != nil && !errors.Is(served, io.EOF) && !errors.Is(served, context.Canceled) {
		log.Printf("ssh-proxy: browser SFTP session %s ended: %v", pending.SessionID, served)
	}
	_ = target.Close()
	go ws.Close(websocket.StatusNormalClosure, "SFTP session ended") // the explorer does not wait for the audit
	last, err := s.Listener.Recording.NewTapFor(admission)
	if err == nil {
		err = events.settle(ctx, last)
	}
	if err != nil {
		log.Printf("ssh-proxy: browser SFTP session %s: the end of a transfer was not written: %v", pending.SessionID, err)
		if errors.Is(err, proxycore.ErrRecordingUnavailable) && !errors.Is(served, proxycore.ErrRecordingUnavailable) {
			_ = s.Listener.Terminator.EmitRecordingLost(ctx, pending.SessionID)
		}
	}
}

var _ io.ReadWriter = (*sshSFTPStream)(nil)
