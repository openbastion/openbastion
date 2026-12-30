package main

import (
	"net"
	"testing"
	"time"
)

func TestWaitWhileRefused(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := closed.Addr().String()
	_ = closed.Close()

	opened := make(chan time.Time, 1)
	go func() { // the peer takes connections a moment later
		time.Sleep(500 * time.Millisecond)
		l, err := net.Listen("tcp", address)
		if err != nil {
			t.Error(err)
			opened <- time.Now()
			return
		}
		opened <- time.Now()
		t.Cleanup(func() { _ = l.Close() })
	}()
	waitWhileRefused("https://"+address, 10*time.Second)
	select {
	case at := <-opened:
		if time.Since(at) > 2*time.Second {
			t.Fatalf("it waited %s after the peer opened", time.Since(at))
		}
	default:
		t.Fatal("it did not wait for the peer")
	}

	start := time.Now()
	waitWhileRefused("https://127.0.0.1:1", 600*time.Millisecond)
	if d := time.Since(start); d < 500*time.Millisecond || d > 3*time.Second {
		t.Fatalf("a peer that never opens was waited for %s", d)
	}
	start = time.Now()
	waitWhileRefused("https://password-vault", 10*time.Second) // a Unix socket's base URL
	if d := time.Since(start); d > time.Second {
		t.Fatalf("a Unix socket was waited for %s", d)
	}
}
