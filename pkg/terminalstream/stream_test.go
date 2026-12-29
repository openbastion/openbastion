package terminalstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestStreamSeparatesBinaryInputAndResize(t *testing.T) {
	got := make(chan *Stream, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{ProxySubprotocol}, InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		got <- NewStream(r.Context(), c)
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{Subprotocols: []string{ProxySubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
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
	if resize.Cols != 120 || resize.Rows != 40 {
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
	// This unit test exercises the post-handshake stream contract; the
	// proxy's handler opens this gate only after writing the ready frame.
	stream.MarkReady()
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

func TestStreamDoesNotSendPTYOutputBeforeReadyControlFrame(t *testing.T) {
	streamCh := make(chan *Stream, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		streamCh <- NewStream(r.Context(), conn)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()
	stream := <-streamCh
	written := make(chan error, 1)
	go func() { _, err := stream.Write([]byte("initial prompt")); written <- err }()
	select {
	case err := <-written:
		t.Fatalf("PTY output escaped before ready acknowledgement: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	stream.MarkReady()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("PTY output remained blocked after ready acknowledgement")
	}
	typ, data, err := client.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(data) != "initial prompt" {
		t.Fatalf("type=%v data=%q err=%v", typ, data, err)
	}
}
