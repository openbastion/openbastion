package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// refusing fails its first calls as a refused connection does: the body closed, nothing sent.
type refusing struct {
	times, calls int
	err          error
}

func (f *refusing) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	if f.calls > f.times {
		return http.DefaultTransport.RoundTrip(req)
	}
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	return nil, f.err
}

func TestARefusedConnectionIsTriedAgain(t *testing.T) {
	var bodies []string
	peer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
	}))
	defer peer.Close()
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	reset := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	post := func(url string, f *refusing, limit time.Duration, body io.Reader) error {
		c := &http.Client{Transport: &retryRefused{next: f, limit: limit}}
		resp, err := c.Post(url, "application/json", body)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}

	// Another instance refuses after a first one answered: each connection counts on its own.
	f := &refusing{times: 2, err: refused}
	if err := post(peer.URL, f, 5*time.Second, strings.NewReader("whole")); err != nil || f.calls != 3 {
		t.Fatalf("%d calls: %v", f.calls, err)
	}
	if len(bodies) != 1 || bodies[0] != "whole" {
		t.Fatalf("the peer read %q", bodies)
	}

	// Once something may have been sent, never twice.
	f = &refusing{times: 1, err: reset}
	if err := post(peer.URL, f, 5*time.Second, strings.NewReader("x")); !errors.Is(err, syscall.ECONNRESET) || f.calls != 1 {
		t.Fatalf("%d calls after a reset: %v", f.calls, err)
	}
	// A body that cannot be read again is not sent truncated.
	f = &refusing{times: 1, err: refused}
	if err := post(peer.URL, f, 5*time.Second, io.MultiReader(strings.NewReader("x"))); err == nil || f.calls != 1 {
		t.Fatalf("%d calls with a body read once: %v", f.calls, err)
	}
	// A peer that is not there is said, after the limit; one on a Unix socket at once.
	f = &refusing{times: 1 << 30, err: refused}
	start := time.Now()
	if err := post(peer.URL, f, 500*time.Millisecond, nil); !errors.Is(err, syscall.ECONNREFUSED) || f.calls < 2 || time.Since(start) > 3*time.Second {
		t.Fatalf("%d calls in %s: %v", f.calls, time.Since(start), err)
	}
	f = &refusing{times: 1 << 30, err: refused}
	if err := post("http://password-vault", f, 5*time.Second, nil); err == nil || f.calls != 1 {
		t.Fatalf("%d calls on a Unix socket: %v", f.calls, err)
	}
	if len(bodies) != 1 {
		t.Fatalf("the peer read %q", bodies)
	}
}
