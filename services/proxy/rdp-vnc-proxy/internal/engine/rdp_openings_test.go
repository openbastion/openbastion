package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/rdp"
)

// tellingDesktop is a target that says the session is open when the test wants it to.
type tellingDesktop struct {
	fakeRDPDesktop
	said atomic.Bool
}

func (d *tellingDesktop) LogonNotified() bool { return d.said.Load() }

func newTellingDesktop() *tellingDesktop {
	return &tellingDesktop{fakeRDPDesktop: fakeRDPDesktop{width: 1, height: 1}}
}

type openedRDP struct {
	session proxycore.ScreenSession
	err     error
}

// openInBackground opens the account through the codec; dialed closes when the target is reached.
func openInBackground(ctx context.Context, cred *proxycore.Credential, target rdpScreenSession, failure error) (dialed chan struct{}, result chan openedRDP) {
	dialed, result = make(chan struct{}), make(chan openedRDP, 1)
	codec := &RDPCodec{Dial: plainDial, TLSRoots: x509.NewCertPool(),
		openSession: func(context.Context, *proxycore.Credential) (rdpScreenSession, error) {
			close(dialed)
			return target, failure
		}}
	go func() {
		session, err := codec.Open(ctx, cred)
		result <- openedRDP{session, err}
	}()
	return dialed, result
}

func reached(t *testing.T, dialed <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-dialed:
	case <-time.After(3 * time.Second):
		t.Fatal("the target was not reached: " + what)
	}
}

func notReached(t *testing.T, dialed <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-dialed:
		t.Fatal("the target was reached: " + what)
	case <-time.After(200 * time.Millisecond):
	}
}

func mustOpen(t *testing.T, result <-chan openedRDP) proxycore.ScreenSession {
	t.Helper()
	select {
	case r := <-result:
		if r.err != nil {
			t.Fatal(r.err)
		}
		t.Cleanup(func() { _ = r.session.Close() })
		return r.session
	case <-time.After(3 * time.Second):
		t.Fatal("not opened")
		return nil
	}
}

// ADR-0232, the tab reloaded: Windows hands the second connection the session of the first and cuts
// that one off. Before the session is open, it is black for both.
func TestRDPOpenings_TheNextWaitsUntilTheSessionIsOpen(t *testing.T) {
	first := newTellingDesktop()
	_, opened := openInBackground(context.Background(), rdpTestCredential(t), first, nil)
	session := mustOpen(t, opened)
	go session.(proxycore.ScreenLeaver).Leave(context.Background()) // as the relay does

	// The same Windows user, whatever the case the account was written in.
	cred := rdpTestCredential(t)
	cred.TargetUser = strings.ToUpper(cred.TargetUser)
	dialed, next := openInBackground(context.Background(), cred, newTellingDesktop(), nil)
	notReached(t, dialed, "Windows had not said the first session is open")
	first.said.Store(true)
	reached(t, dialed, "the first session is open")
	mustOpen(t, next)
}

func TestRDPOpenings_TheNextDoesNotWaitForAConnectionThatEnded(t *testing.T) {
	_, opened := openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	_ = mustOpen(t, opened).Close()
	dialed, next := openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	reached(t, dialed, "the first connection is closed")
	_ = mustOpen(t, next).Close()

	// Nor for one that never opened.
	_, failed := openInBackground(context.Background(), rdpTestCredential(t), nil, rdp.ErrMCSConnection)
	if r := <-failed; r.err == nil {
		t.Fatal("opened")
	}
	dialed, next = openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	reached(t, dialed, "the connection before failed")
	mustOpen(t, next)
}

func TestRDPOpenings_AnotherAccountDoesNotWait(t *testing.T) {
	_, opened := openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	mustOpen(t, opened)
	user, machine := rdpTestCredential(t), rdpTestCredential(t)
	user.TargetUser = "someone-else"
	machine.TLSCertificateSHA256 = "another-pin"
	for what, cred := range map[string]*proxycore.Credential{"another user": user, "another machine": machine} {
		dialed, next := openInBackground(context.Background(), cred, newTellingDesktop(), nil)
		reached(t, dialed, what)
		mustOpen(t, next)
	}
}

// Revoked while it waits, a session never reaches the target; the one behind it still waits for the
// connection that is open.
func TestRDPOpenings_ARevokedOneLeavesTheQueueInOrder(t *testing.T) {
	first := newTellingDesktop()
	_, opened := openInBackground(context.Background(), rdpTestCredential(t), first, nil)
	mustOpen(t, opened)
	ctx, revoke := context.WithCancel(context.Background())
	revokedDialed, revoked := openInBackground(ctx, rdpTestCredential(t), newTellingDesktop(), nil)
	notReached(t, revokedDialed, "it was to wait")
	dialed, next := openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	revoke()
	select {
	case r := <-revoked:
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("revoked while waiting: %v", r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a revoked session still waits")
	}
	notReached(t, dialed, "the first session is not open yet")
	first.said.Store(true)
	reached(t, dialed, "the first session is open")
	mustOpen(t, next)
	notReached(t, revokedDialed, "it was revoked")
}

func TestRDPOpenings_TheWaitIsBounded(t *testing.T) {
	q := &rdpOpeningQueue{last: map[string]*rdpOpening{}}
	if _, err := q.enter(context.Background(), "a", time.Hour); err != nil { // never settled
		t.Fatal(err)
	}
	start := time.Now()
	second, err := q.enter(context.Background(), "a", 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 100*time.Millisecond || took > 2*time.Second {
		t.Fatalf("waited %v, want 100 ms", took)
	}

	// A target that never says its session is open settles at the deadline, and nothing is kept.
	start = time.Now()
	ended := make(chan struct{})
	second.settleOnceOpen(newTellingDesktop(), ended, start.Add(100*time.Millisecond))
	if took := time.Since(start); took < 100*time.Millisecond || took > 2*time.Second {
		t.Fatalf("settled after %v, want 100 ms", took)
	}
	if len(q.last) != 0 {
		t.Fatalf("%d account(s) kept", len(q.last))
	}
}

// A tab reloaded twice: the third connection waits for the second, though the first is long over.
func TestRDPOpenings_EachWaitsForTheOneBeforeIt(t *testing.T) {
	first, second := newTellingDesktop(), newTellingDesktop()
	_, opened := openInBackground(context.Background(), rdpTestCredential(t), first, nil)
	mustOpen(t, opened)
	secondDialed, next := openInBackground(context.Background(), rdpTestCredential(t), second, nil)
	notReached(t, secondDialed, "the first session is not open yet")
	first.said.Store(true)
	mustOpen(t, next)
	thirdDialed, last := openInBackground(context.Background(), rdpTestCredential(t), newTellingDesktop(), nil)
	notReached(t, thirdDialed, "the second session is not open yet")
	second.said.Store(true)
	reached(t, thirdDialed, "the second session is open")
	mustOpen(t, last)
}
