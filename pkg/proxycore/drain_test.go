package proxycore

// A proxy that is told to stop (ADR-0241 §17): no new session, the open ones finish, the Broker still
// ends them meanwhile, and what is left at the end is cut and says why.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

func TestParseDrain_TakesZeroToOneHour_AndNothingElse(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 0, "0": 0, "1": time.Second, "300": 5 * time.Minute, "3600": time.Hour} {
		if got, err := ParseDrain(value); err != nil || got != want {
			t.Errorf("%q: %v %v, want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"-1", "3601", "5m", "1.5", " 1", "9223372036854775808"} {
		if _, err := ParseDrain(value); err == nil || !strings.Contains(err.Error(), "PROXY_DRAIN_SECONDS") {
			t.Errorf("%q: %v, want a refusal that names the variable", value, err)
		}
	}
}

// draining starts a Drain and returns once the door is closed, with what gives its result.
func draining(t *testing.T, l *LiveSessions, ctx context.Context, d time.Duration) <-chan int {
	t.Helper()
	left := make(chan int, 1)
	go func() { left <- l.Drain(ctx, d) }()
	for until := time.Now().Add(5 * time.Second); l.Accepts("nobody"); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the door never closed")
		}
	}
	return left
}

func result(t *testing.T, left <-chan int) int {
	t.Helper()
	select {
	case n := <-left:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not end")
		return 0
	}
}

func TestDrain_RefusesNewSessions_LetsTheOpenOnesFinish_AndEndsWithTheLast(t *testing.T) {
	l := NewLiveSessions()
	ctxA, a1 := conn(t, l, "A")
	left := draining(t, l, context.Background(), time.Hour)

	if _, err := l.Begin("B", func(error) {}); !errors.Is(err, ErrProxyStopping) {
		t.Fatalf("a new session began while the proxy stops: %v", err)
	}
	if ctxA.Err() != nil {
		t.Fatal("the drain cut an open session")
	}
	// Another tab of an open session is part of it, and holds the proxy like the first.
	_, a2 := conn(t, l, "A")
	a1.End()
	select {
	case n := <-left:
		t.Fatalf("the drain ended (%d left) while a connection was open", n)
	case <-time.After(30 * time.Millisecond):
	}
	a2.End()
	if n := result(t, left); n != 0 {
		t.Fatalf("%d sessions left after the last one ended", n)
	}
	if _, err := l.Begin("A", func(error) {}); !errors.Is(err, ErrProxyStopping) {
		t.Fatalf("a session that had finished began again: %v", err)
	}
	if n := l.Drain(context.Background(), time.Hour); n != 0 { // nothing open: at once
		t.Fatal(n)
	}
}

func TestDrain_ATerminationIsStillImmediate_AndStillRemembered(t *testing.T) {
	l := NewLiveSessions()
	ctxA, a := conn(t, l, "A")
	left := draining(t, l, context.Background(), time.Hour)
	if n := l.Revoke("A", time.Now().Add(time.Hour)).Cut(); n != 1 || !errors.Is(context.Cause(ctxA), ErrSessionRevoked) {
		t.Fatalf("cut %d, cause %v", n, context.Cause(ctxA))
	}
	if _, err := l.Begin("A", func(error) {}); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("%v, want the reason of the Broker", err)
	}
	a.End()
	if n := result(t, left); n != 0 {
		t.Fatal(n)
	}
}

func TestDrain_EndsAtItsTimeOrWhenToldAgain_AndSaysWhatIsLeft(t *testing.T) {
	l := NewLiveSessions()
	conn(t, l, "A")
	conn(t, l, "A")
	conn(t, l, "B")
	start := time.Now()
	if n := l.Drain(context.Background(), 40*time.Millisecond); n != 2 || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("%d sessions left after %s, want 2 after the delay", n, time.Since(start))
	}
	if n := l.Drain(context.Background(), 0); n != 2 {
		t.Fatal(n)
	}
	ctx, again := context.WithCancel(context.Background())
	left := draining(t, l, ctx, time.Hour)
	again()
	if n := result(t, left); n != 2 {
		t.Fatal(n)
	}
}

func TestDrainUntilSignalled_ASecondSignalEndsIt(t *testing.T) {
	l := NewLiveSessions()
	conn(t, l, "A")
	var mu sync.Mutex
	var lines []string
	said := make(chan struct{}, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.DrainUntilSignalled(time.Hour, func(format string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, fmt.Sprintf(format, args...))
			said <- struct{}{}
		})
	}()
	<-said // the signals are watched before this is said
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a second signal did not end the drain")
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "1 open, given 1h0m0s") || !strings.Contains(got, "1 session(s) still open are cut") {
		t.Fatal(got)
	}
}

func TestCutRemaining_EndsServedSessions_WaitsForThem_AndTheAuditSaysAFailure(t *testing.T) {
	audit := &flagAudit{}
	l := flagged(audit)
	codec := newHoldCodec()
	done := make(chan error, 1)
	go func() { done <- serve(l, "A", codec) }()
	<-codec.started
	if n := l.Live.CutRemaining(); n != 0 {
		t.Fatalf("%d sessions had not ended", n)
	}
	// It waited: the credential and the audit are already done with.
	if got := audit.snapshot(); !codec.cred.Purged() || !reflect.DeepEqual(got, []string{"session.terminate:false"}) {
		t.Fatalf("purged %v, audit %v", codec.cred.Purged(), got)
	}
	if err := <-done; !errors.Is(err, ErrProxyStopping) {
		t.Fatalf("Serve returned %v", err)
	}
}

func TestHold_TheProxyWaitsUntilTheOperatorIsTold(t *testing.T) {
	l := NewLiveSessions()
	_, a := conn(t, l, "A")
	told, other := l.Hold(), l.Hold()
	left := draining(t, l, context.Background(), time.Hour)
	a.End()
	told()
	told() // counted once: the other operator is still to be told
	select {
	case <-left:
		t.Fatal("the proxy left before both operators were told")
	case <-time.After(30 * time.Millisecond):
	}
	other()
	if n := result(t, left); n != 0 {
		t.Fatal(n)
	}
	l.Hold()() // a late refusal: nothing is closed twice
}

func TestServe_AStoppingProxyFetchesNothingForANewSession(t *testing.T) {
	vault := &fakeVault{material: []byte("ephemeral-secret")}
	l, _ := revocable(vault)
	l.Live.Drain(context.Background(), 0)
	codec := newHoldCodec()
	if err := serve(l, "A", codec); !errors.Is(err, ErrProxyStopping) || vault.calls != 0 || codec.called {
		t.Fatalf("%v; %d credential(s) fetched; relayed %v", err, vault.calls, codec.called)
	}
}

func TestServeScreen_AStoppingProxySaysSo(t *testing.T) {
	l, _ := screenListener(&fakeVault{material: []byte("ephemeral-secret")})
	l.Live.Drain(context.Background(), 0)
	sink := &fakeScreenSink{}
	if err := l.ServeScreen(context.Background(), screenMeta(), &fakeScreenCodec{}, &fakeFrameRecorder{}, &fakeScreenGate{}, sink); !errors.Is(err, ErrProxyStopping) {
		t.Fatal(err)
	}
	if last := sink.messages[len(sink.messages)-1]; last.EndCode != screenstream.EndCodeProxyStopping || last.Text != "proxy_stopping" {
		t.Fatalf("END = %#v", last)
	}
}

// The cut lands while the credential is fetched, or just after: the target is never contacted, what was
// fetched is purged, and neither is a failed connection.
func TestServe_AStopAroundTheFetch_NeverContactsTheTarget(t *testing.T) {
	for name, tt := range map[string]struct {
		fetch func(context.Context) error
		audit []string
	}{
		"during": {func(ctx context.Context) error { return ctx.Err() }, nil},
		"after":  {func(context.Context) error { return nil }, []string{"session.terminate:false"}},
	} {
		t.Run(name, func(t *testing.T) {
			audit := &flagAudit{}
			l := flagged(audit)
			l.Fetcher = NewCredentialFetcher(&hookVault{fakeVault: fakeVault{material: []byte("ephemeral-secret")}, onFetch: func(ctx context.Context) error {
				go l.Live.CutRemaining()
				<-ctx.Done()
				return tt.fetch(ctx)
			}}, "ssh-proxy-instance-1")
			codec := newHoldCodec()
			if err := serve(l, "A", codec); !errors.Is(err, ErrProxyStopping) || codec.called {
				t.Fatalf("%v; relayed %v", err, codec.called)
			}
			if got := audit.snapshot(); !reflect.DeepEqual(got, tt.audit) {
				t.Fatalf("audit %v, want %v", got, tt.audit)
			}
		})
	}
}
