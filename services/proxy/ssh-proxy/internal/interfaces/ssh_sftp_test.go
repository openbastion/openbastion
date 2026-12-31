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

// The explorer is read ahead: its departure is known while nothing reads, and what it sent before stays.
func TestSSHSFTPStreamKnowsThatTheExplorerLeft(t *testing.T) {
	streams, done := make(chan *sshSFTPStream, 1), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		streams <- newSSHSFTPStream(r.Context(), conn)
		<-done
	}))
	defer server.Close()
	defer close(done)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	stream := <-streams
	if err := client.Write(ctx, websocket.MessageBinary, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stream.left:
		t.Fatal("it did not leave")
	case <-time.After(50 * time.Millisecond):
	}
	_ = client.Close(websocket.StatusNormalClosure, "")
	select {
	case <-stream.left:
	case <-ctx.Done():
		t.Fatal("its departure is not known")
	}
	buf := make([]byte, 8)
	if n, err := stream.Read(buf); err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("what it sent before: %q %v", buf[:n], err)
	}
	if _, err := stream.Read(buf); err == nil {
		t.Fatal("the stream goes on")
	}
}
