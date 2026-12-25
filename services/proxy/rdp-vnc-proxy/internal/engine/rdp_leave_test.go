package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/rdp"
	"github.com/openbastion/openbastion/pkg/screenstream"
)

// logonDesktop is a target that says the user's session is open once its updates up to logonAfter
// were read, as Windows does: the notification comes on the same stream, behind the frames.
type logonDesktop struct {
	*fakeRDPDesktop
	logonAfter int // 0: never
	reads      atomic.Int64
}

func (d *logonDesktop) ReadBitmapUpdate(ctx context.Context, limit time.Duration) (rdp.RDPBitmapUpdate, error) {
	update, err := d.fakeRDPDesktop.ReadBitmapUpdate(ctx, limit)
	if err == nil {
		d.reads.Add(1)
	}
	return update, err
}

func (d *logonDesktop) LogonNotified() bool {
	return d.logonAfter > 0 && d.reads.Load() >= int64(d.logonAfter)
}

// openLogonDesktop opens the desktop through the codec; every update changes the screen, so that
// each is a frame the reader hands over before it reads on.
func openLogonDesktop(t *testing.T, desktop *logonDesktop, updates int) *rdpScreenSessionAdapter {
	t.Helper()
	desktop.fakeRDPDesktop = &fakeRDPDesktop{width: 1, height: 1}
	for i := 0; i < updates; i++ {
		desktop.updates = append(desktop.updates, rdp.RDPBitmapUpdate{Rectangles: []rdp.RDPBitmapRectangle{{
			Width: 1, Height: 1, Pixels: []byte{byte(i + 1), 0, 0, 0xff}}}})
	}
	codec := &RDPCodec{Dial: plainDial, TLSRoots: x509.NewCertPool(),
		openSession: func(context.Context, *proxycore.Credential) (rdpScreenSession, error) { return desktop, nil }}
	session, err := codec.Open(context.Background(), rdpTestCredential(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session.(*rdpScreenSessionAdapter)
}

func leaveWithin(t *testing.T, s *rdpScreenSessionAdapter, ctx context.Context, limit time.Duration) time.Duration {
	t.Helper()
	start, done := time.Now(), make(chan struct{})
	go func() { s.Leave(ctx); close(done) }()
	select {
	case <-done:
		return time.Since(start)
	case <-time.After(limit):
		t.Fatalf("still leaving after %v", limit)
		return 0
	}
}

// ADR-0232: closed before Windows says the session is open, a connection can leave it black. The
// operator gone, nobody reads the frames any more, and the notification is behind them.
func TestRDPLeave_WaitsUntilTheTargetSaysTheSessionIsOpen(t *testing.T) {
	desktop := &logonDesktop{logonAfter: 5}
	s := openLogonDesktop(t, desktop, 5)
	leaveWithin(t, s, context.Background(), 3*time.Second)
	if !desktop.LogonNotified() {
		t.Fatalf("left after %d of 5 updates: before Windows said the session is open", desktop.reads.Load())
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	if desktop.closed {
		t.Fatal("Leave closed the target: Close does")
	}
}

func TestRDPLeave_IsBoundedFromTheOpening(t *testing.T) {
	// A target that never says it, opened long ago: every session of xrdp would pay the wait at its end.
	s := openLogonDesktop(t, &logonDesktop{}, 1)
	s.openedAt = time.Now().Add(-rdpLogonGrace)
	if took := leaveWithin(t, s, context.Background(), 3*time.Second); took > time.Second {
		t.Fatalf("an old session was left after %v", took)
	}
	_ = s.Close() // the next connection to the account waits for this one
	// Opened just now, it gets what remains of the grace, and no more.
	s = openLogonDesktop(t, &logonDesktop{}, 1)
	s.openedAt = time.Now().Add(300*time.Millisecond - rdpLogonGrace)
	if took := leaveWithin(t, s, context.Background(), 3*time.Second); took < 200*time.Millisecond {
		t.Fatalf("left after %v: the target had 300 ms more to say it", took)
	}
}

func TestRDPLeave_EndsWithTheSessionsRight(t *testing.T) {
	s := openLogonDesktop(t, &logonDesktop{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if took := leaveWithin(t, s, ctx, 3*time.Second); took > time.Second {
		t.Fatalf("a revoked session was still being left after %v", took)
	}
}

// The target may end the session meanwhile: the stream closes, and there is nothing left to wait for.
func TestRDPLeave_EndsWithTheTargetsStream(t *testing.T) {
	desktop := &logonDesktop{}
	s := openLogonDesktop(t, desktop, 0)
	_ = s.Close()
	if took := leaveWithin(t, s, context.Background(), 3*time.Second); took > time.Second {
		t.Fatalf("a closed stream was still being left after %v", took)
	}
}

// Nothing acts on the target once its operator is gone, a Vault secret or a text included.
func TestRDPLeave_RefusesWhatWouldStillAct(t *testing.T) {
	desktop := &logonDesktop{logonAfter: 1}
	s := openLogonDesktop(t, desktop, 1)
	leaveWithin(t, s, context.Background(), 3*time.Second)
	key := screenstream.InputEvent{Type: screenstream.InputKey, Scancode: 0x1e, Flags: screenstream.KeyPressed}
	if err := s.Input(key); !errors.Is(err, errRDPLeaving) {
		t.Errorf("a key: %v", err)
	}
	if err := s.WithExclusiveInput(context.Background(), func() error {
		t.Error("a secret would have been typed")
		return nil
	}); !errors.Is(err, errRDPLeaving) {
		t.Errorf("a secret: %v", err)
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	if len(desktop.inputs) != 0 {
		t.Errorf("sent to the target: %v", desktop.inputs)
	}
}

// A size still wanted is not asked again of a target being left, nor a text offered to it: a
// resize under way as the connection closes is what leaves Windows black.
func TestRDPLeave_AsksNothingMoreOfTheTarget(t *testing.T) {
	at, sent := time.Now(), 0
	target := &rdpTargetSession{
		resize: true, width: 1280, height: 800, displayReady: true,
		displayCaps: rdp.RDPDisplayControlCaps{MaxNumMonitors: 1, MaxMonitorAreaFactorA: 4096, MaxMonitorAreaFactorB: 4096},
		now:         func() time.Time { return at },
		send:        func(context.Context, string, []byte, time.Duration) error { sent++; return nil },
	}
	s := &rdpScreenSessionAdapter{target: target, width: 1280, height: 800, inputTimeout: time.Second}
	if err := s.Input(screenstream.InputEvent{Type: screenstream.InputResize, X: 1024, Y: 888}); err != nil || sent != 1 {
		t.Fatalf("the operator's resize: %v, %d layouts", err, sent)
	}
	leaveWithin(t, s, context.Background(), 3*time.Second) // openedAt is long past: no wait
	at = at.Add(rdpResizeReask)
	if err := s.retryResize(context.Background()); err != nil || sent != 1 {
		t.Fatalf("while leaving: %v, %d layouts, want the first alone", err, sent)
	}
	desktop := &clipboardDesktop{fakeRDPDesktop: fakeRDPDesktop{width: 1, height: 1}}
	s = &rdpScreenSessionAdapter{target: desktop, inputTimeout: time.Second}
	leaveWithin(t, s, context.Background(), 3*time.Second)
	if err := s.OfferClipboardText("too late"); !errors.Is(err, errRDPLeaving) {
		t.Fatalf("a text offered while leaving: %v", err)
	}
}
