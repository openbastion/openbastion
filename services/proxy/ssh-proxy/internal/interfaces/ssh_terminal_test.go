package interfaces

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
)

func TestSSHTerminalEndpointRejectsQueryAndMissingTicket(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	listener := proxycore.NewListener(nil, nil)
	server := NewHTTPServer(pending, "")
	server.SSH = &SSHServer{Listener: listener, Pending: pending}
	server.Live = listener.Live
	for _, tc := range []struct {
		name, path, authorization string
		want                      int
	}{{"query", "/internal/v1/terminal?ticket=secret", "Bearer ticket", http.StatusBadRequest}, {"missing bearer", "/internal/v1/terminal", "", http.StatusUnauthorized}, {"invalid bearer", "/internal/v1/terminal", "Bearer invalid", http.StatusUnauthorized}} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec := httptest.NewRecorder()
			server.handleSSHTerminal(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSSHTerminalStreamSeparatesBinaryInputAndResize(t *testing.T) {
	got := make(chan *sshTerminalStream, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sshTerminalSubprotocol}, InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		got <- newSSHTerminalStream(r.Context(), c)
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{Subprotocols: []string{sshTerminalSubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(websocket.StatusNormalClosure, "")
	stream := <-got
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	type readResult struct {
		data string
		err  error
	}
	read := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 16)
		n, err := stream.Read(buf)
		read <- readResult{data: string(buf[:n]), err: err}
	}()
	resize := <-stream.TerminalResizes()
	if resize.Columns != 120 || resize.Rows != 40 {
		t.Fatalf("resize=%+v", resize)
	}
	result := <-read
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.data != "ls\n" {
		t.Fatalf("input=%q", result.data)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":121,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	_, err = stream.Read(make([]byte, 1))
	if err == nil || !strings.Contains(err.Error(), "resize rate") {
		t.Fatalf("expected resize rate rejection, got %v", err)
	}
	if n, err := stream.Write([]byte("output")); err != nil || n != 6 {
		t.Fatalf("write n=%d err=%v", n, err)
	}
	typ, payload, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageBinary || string(payload) != "output" {
		t.Fatalf("frame type=%v payload=%q", typ, payload)
	}
}
