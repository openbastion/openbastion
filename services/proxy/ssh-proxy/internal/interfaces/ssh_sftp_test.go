package interfaces

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func TestSSHSFTPEndpointRejectsDisabledQueryAndMissingTicket(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	live := proxycore.NewLiveSessions()
	ssh := &SSHServer{Pending: pending, WebSFTPEnabled: true, Listener: &proxycore.Listener{Live: live}}
	srv := NewHTTPServer(pending, "")
	srv.SSH = ssh
	srv.Live = live

	for _, tc := range []struct {
		name   string
		path   string
		auth   string
		status int
	}{
		{name: "query", path: "/internal/v1/sftp?ticket=secret", auth: "Bearer ticket", status: http.StatusBadRequest},
		{name: "missing bearer", path: "/internal/v1/sftp", status: http.StatusUnauthorized},
		{name: "invalid bearer", path: "/internal/v1/sftp", auth: "Bearer invalid", status: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			srv.Routes().ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s want=%d", rec.Code, rec.Body.String(), tc.status)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatal("response reflected a connection ticket")
			}
		})
	}
}

func TestSSHSFTPEndpointIsDisabledByDefault(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	live := proxycore.NewLiveSessions()
	ssh := &SSHServer{Pending: pending, Listener: &proxycore.Listener{Live: live}}
	srv := NewHTTPServer(pending, "")
	srv.SSH = ssh
	srv.Live = live
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/v1/sftp", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled SFTP status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSSHSFTPStreamAcceptsOnlyBinaryFramesAndSplitsWrites(t *testing.T) {
	streams := make(chan *sshSFTPStream, 1)
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}})
		if err != nil {
			return
		}
		streams <- newSSHSFTPStream(r.Context(), conn)
		<-done
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(websocket.StatusNormalClosure, "test complete")
	client.SetReadLimit(sftpstream.MaxFrameBytes)
	defer close(done)
	stream := <-streams

	if err := client.Write(ctx, websocket.MessageBinary, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	n, err := stream.Read(buf)
	if err != nil || n != 2 || string(buf) != "ab" {
		t.Fatalf("first read=(%d,%q,%v)", n, buf, err)
	}
	n, err = stream.Read(buf)
	if err != nil || n != 1 || string(buf[:n]) != "c" {
		t.Fatalf("second read=(%d,%q,%v)", n, buf[:n], err)
	}

	stream.MarkReady()
	want := bytes.Repeat([]byte{0x5a}, sftpstream.MaxFrameBytes+7)
	written := make(chan error, 1)
	go func() {
		n, err := stream.Write(want)
		if err == nil && n != len(want) {
			err = errors.New("short SFTP stream write")
		}
		written <- err
	}()
	var got []byte
	for len(got) < len(want) {
		typ, frame, err := client.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != websocket.MessageBinary || len(frame) == 0 || len(frame) > sftpstream.MaxFrameBytes {
			t.Fatalf("unexpected SFTP frame type=%v size=%d", typ, len(frame))
		}
		got = append(got, frame...)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("SFTP stream changed bytes while splitting WebSocket frames")
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
}

func TestSSHSFTPStreamRejectsTextFrames(t *testing.T) {
	streams := make(chan *sshSFTPStream, 1)
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}})
		if err != nil {
			return
		}
		streams <- newSSHSFTPStream(r.Context(), conn)
		<-done
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(websocket.StatusNormalClosure, "test complete")
	client.SetReadLimit(sftpstream.MaxFrameBytes)
	defer close(done)
	stream := <-streams
	if err := client.Write(ctx, websocket.MessageText, []byte("resize")); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Read(make([]byte, 16)); !errors.Is(err, sftpstream.ErrUnsupportedFrame) {
		t.Fatalf("text frame error=%v", err)
	}
}

type sftpTransferAuditStub struct {
	events []sshcodec.BrowserSFTPTransferEvent
	err    error
	order  *[]string
}

func (s *sftpTransferAuditStub) RecordBrowserSFTPTransfer(_ context.Context, event sshcodec.BrowserSFTPTransferEvent) error {
	if s.order != nil {
		*s.order = append(*s.order, "audit")
	}
	s.events = append(s.events, event)
	return s.err
}

type sftpRecordingStub struct {
	events []string
	err    error
	order  *[]string
}

func (s *sftpRecordingStub) RecordEvent(_ context.Context, event string) error {
	if s.order != nil {
		*s.order = append(*s.order, "recording")
	}
	s.events = append(s.events, event)
	return s.err
}

func TestBrowserSFTPEventRecorderAuditsBeforeRecordingAndBindsSession(t *testing.T) {
	var order []string
	audit := &sftpTransferAuditStub{order: &order}
	recording := &sftpRecordingStub{order: &order}
	recorder := &browserSFTPEventRecorder{sessionID: "session-1", recording: recording, auditor: audit}
	event := sshcodec.BrowserSFTPTransferEvent{OperationID: strings.Repeat("a", 32), Phase: "intent", Direction: "upload", Path: "report.txt"}
	if err := recorder.RecordBrowserSFTPTransfer(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(audit.events) != 1 || audit.events[0].SessionID != "session-1" {
		t.Fatalf("audit event not bound to session: %#v", audit.events)
	}
	if strings.Join(order, ",") != "audit,recording" {
		t.Fatalf("event order=%v, want audit before recording", order)
	}
	if len(recording.events) != 1 || !strings.Contains(recording.events[0], "sftp browser transfer intent") {
		t.Fatalf("recording event=%v", recording.events)
	}
}

func TestBrowserSFTPEventRecorderStopsBeforeTargetWhenAuditFails(t *testing.T) {
	var order []string
	audit := &sftpTransferAuditStub{err: errors.New("audit unavailable"), order: &order}
	recording := &sftpRecordingStub{order: &order}
	recorder := &browserSFTPEventRecorder{sessionID: "session-1", recording: recording, auditor: audit}
	err := recorder.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{OperationID: strings.Repeat("b", 32), Phase: "intent", Direction: "upload", Path: "report.txt"})
	if err == nil {
		t.Fatal("expected audit failure")
	}
	if len(recording.events) != 0 {
		t.Fatalf("recording must not run after audit failure: %v", recording.events)
	}
}

func TestBrowserSFTPEventRecorderClosesIntentWhenSessionRecordingFails(t *testing.T) {
	audit := &sftpTransferAuditStub{}
	recording := &sftpRecordingStub{err: errors.New("recorder unavailable")}
	recorder := &browserSFTPEventRecorder{sessionID: "session-1", recording: recording, auditor: audit}
	err := recorder.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{OperationID: strings.Repeat("c", 32), Phase: "intent", Direction: "upload", Path: "report.txt"})
	if err == nil {
		t.Fatal("expected recording failure")
	}
	if len(audit.events) != 2 || audit.events[1].Phase != "result" || audit.events[1].Status != "failed" {
		t.Fatalf("intent lifecycle was not closed: %#v", audit.events)
	}
}
