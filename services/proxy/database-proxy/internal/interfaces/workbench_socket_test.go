package interfaces

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// more than the two ends of a connection hold: its write waits for the reader.
const unread = 32 << 20

// socketPair is the proxy's side of a workbench, and its browser.
func socketPair(t *testing.T) (socket, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
		}
		accepted <- conn
	}))
	t.Cleanup(server.Close)
	browser, _, err := websocket.Dial(context.Background(), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	browser.SetReadLimit(unread + 1)
	proxy := <-accepted
	t.Cleanup(func() { browser.CloseNow(); proxy.CloseNow() })
	return socket{proxy}, browser
}

func startWrite(ctx context.Context, s socket, data []byte) chan error {
	written := make(chan error, 1)
	go func() { written <- s.Write(ctx, data) }()
	return written
}

func TestSocket_ACutDuringAWriteLeavesTheEndToBeSaid(t *testing.T) {
	s, browser := socketPair(t)
	ctx, cut := context.WithCancel(context.Background())
	defer cut()
	written := startWrite(ctx, s, bytes.Repeat([]byte("x"), unread))
	// A slow browser has more than the time a cut leaves, as long as there is none.
	select {
	case err := <-written:
		t.Fatalf("the write did not wait for the browser: %v", err)
	case <-time.After(endWriteTimeout + 300*time.Millisecond):
	}
	cut()
	time.Sleep(50 * time.Millisecond)

	readCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, data, err := browser.Read(readCtx); err != nil || len(data) != unread {
		t.Fatalf("read %d bytes: %v", len(data), err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if err := s.Write(context.Background(), []byte("end")); err != nil {
		t.Fatal(err)
	}
	if _, data, err := browser.Read(readCtx); err != nil || string(data) != "end" {
		t.Fatalf("the browser was not told the end: %q %v", data, err)
	}
}

func TestSocket_ACutDoesNotWaitForABrowserThatNoLongerReads(t *testing.T) {
	s, _ := socketPair(t)
	ctx, cut := context.WithCancel(context.Background())
	written := startWrite(ctx, s, bytes.Repeat([]byte("x"), unread))
	time.Sleep(100 * time.Millisecond)
	cut()
	select {
	case err := <-written:
		if err == nil {
			t.Fatal("nobody read it")
		}
	case <-time.After(endWriteTimeout + 2*time.Second):
		t.Fatal("the session is still waiting for its browser")
	}
}

func TestSocket_NothingIsWrittenAfterACut(t *testing.T) {
	s, browser := socketPair(t)
	ctx, cut := context.WithCancel(context.Background())
	cut()
	if err := s.Write(ctx, []byte("rows")); err == nil {
		t.Error("written after the cut")
	}
	if err := s.Write(context.Background(), []byte("end")); err != nil {
		t.Fatal(err)
	}
	readCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, data, err := browser.Read(readCtx); err != nil || string(data) != "end" {
		t.Fatalf("%q %v", data, err)
	}
}
