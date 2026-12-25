package proxycore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// leavingSession is a target that must not be left at any moment (ScreenLeaver): Leave waits for
// leave, or for the end of its context, and says whether the target was still open when it began.
type leavingSession struct {
	*fakeScreenSession
	leave     chan struct{}
	entered   chan struct{}
	closedCh  chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	calls     int
	wasClosed bool
	// stubborn does not end with its context: the cut must not depend on Leave's goodwill.
	stubborn bool
}

func newLeavingSession(frames chan screenstream.Message) *leavingSession {
	return &leavingSession{fakeScreenSession: &fakeScreenSession{frames: frames}, leave: make(chan struct{}),
		entered: make(chan struct{}, 1), closedCh: make(chan struct{})}
}

func (s *leavingSession) Leave(ctx context.Context) {
	s.mu.Lock()
	s.calls++
	select {
	case <-s.closedCh:
		s.wasClosed = true
	default:
	}
	s.mu.Unlock()
	s.entered <- struct{}{}
	if s.stubborn {
		<-s.leave
		return
	}
	select {
	case <-s.leave:
	case <-ctx.Done():
	}
}

func (s *leavingSession) Close() error {
	s.closeOnce.Do(func() { close(s.closedCh) })
	return nil
}

func (s *leavingSession) left() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.wasClosed
}

func (s *leavingSession) isClosed() bool {
	select {
	case <-s.closedCh:
		return true
	default:
		return false
	}
}

// goneSink is an operator whose browser went away: its input ends once a frame was shown.
type goneSink struct {
	fakeScreenSink
	gone chan struct{}
}

func (s *goneSink) ReceiveInput(ctx context.Context) ([]byte, error) {
	select {
	case <-s.gone:
		return nil, errors.New("websocket closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// deafSink takes the HELLO, then nothing: the browser went away as frames came.
type deafSink struct{ fakeScreenSink }

func (s *deafSink) Send(ctx context.Context, m screenstream.Message) error {
	if m.Type != screenstream.TypeHello {
		return errors.New("broken pipe")
	}
	return s.fakeScreenSink.Send(ctx, m)
}

func relayLeaving(ctx context.Context, session ScreenSession, recorder FrameRecorder, sink ScreenSink) chan error {
	done := make(chan error, 1)
	go func() {
		done <- relayScreen(ctx, context.Background(), screenMeta(), newScreenTestCredential(), &fakeScreenCodec{secretSession: session},
			recorder, sink, ScreenInputLimits{}, time.Second, nil, nil)
	}()
	return done
}

// ADR-0233: the operator is gone, the session is still allowed. The target is left, then closed.
func TestRelayScreen_AnOperatorWhoGoesLeavesTheTargetBeforeItCloses(t *testing.T) {
	for name, sink := range map[string]func() ScreenSink{
		"the browser closed": func() ScreenSink {
			s := &goneSink{gone: make(chan struct{})}
			close(s.gone)
			return s
		},
		"nothing can be sent":    func() ScreenSink { return &fakeScreenSink{err: errors.New("broken pipe")} },
		"a frame cannot be sent": func() ScreenSink { return &deafSink{} },
	} {
		t.Run(name, func(t *testing.T) {
			frames := make(chan screenstream.Message, 1)
			if name == "a frame cannot be sent" {
				frames <- validScreenFrame(1)
			}
			session := newLeavingSession(frames)
			done := relayLeaving(context.Background(), session, &fakeFrameRecorder{}, sink())
			select {
			case <-session.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("the target was not left: closed at once, which can leave a Windows session black")
			}
			select {
			case <-done:
				t.Fatal("the relay ended while the target was still being left")
			case <-time.After(50 * time.Millisecond):
			}
			if session.isClosed() {
				t.Fatal("the target was closed while it was still being left")
			}
			close(session.leave)
			if err := <-done; err == nil {
				t.Fatal("an operator gone is no error")
			}
			if calls, wasClosed := session.left(); calls != 1 || wasClosed || !session.isClosed() {
				t.Fatalf("left %d time(s), already closed %v, closed after %v", calls, wasClosed, session.isClosed())
			}
		})
	}
}

// ADR-0018: a session revoked while the target is being left is cut then, not at the end of the wait.
func TestRelayScreen_RevocationCutsATargetBeingLeft(t *testing.T) {
	for name, stubborn := range map[string]bool{"Leave ends with its context": false, "Leave does not": true} {
		t.Run(name, func(t *testing.T) {
			session := newLeavingSession(make(chan screenstream.Message))
			session.stubborn = stubborn
			sink := &goneSink{gone: make(chan struct{})}
			close(sink.gone)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			done := relayLeaving(ctx, session, &fakeFrameRecorder{}, sink)
			<-session.entered
			cancel(ErrSessionRevoked)
			select {
			case <-session.closedCh:
			case <-time.After(5 * time.Second):
				t.Fatal("the revoked session kept its target")
			}
			if stubborn {
				close(session.leave)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the relay outlived the revocation")
			}
		})
	}
}

// Every end the operator did not choose cuts the target at once: no wait is owed to it.
func TestRelayScreen_OnlyTheOperatorsDepartureIsWaitedFor(t *testing.T) {
	invalid := []byte{0xff}
	for name, c := range map[string]struct {
		ctx      func() (context.Context, context.CancelFunc)
		recorder *fakeFrameRecorder
		sink     func() ScreenSink
		want     error
	}{
		"revoked": {ctx: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(ErrSessionRevoked)
			return ctx, func() {}
		}, want: ErrSessionRevoked},
		"expired": {ctx: func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}, want: ErrSessionExpired},
		"recording lost": {recorder: &fakeFrameRecorder{err: errors.New("recorder gone")}, want: ErrRecordingLost},
		"invalid input": {sink: func() ScreenSink {
			return &fakeInputScreenSink{input: invalid, read: make(chan struct{}, 1)}
		}, want: ErrScreenInputInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if c.ctx != nil {
				cancel()
				ctx, cancel = c.ctx()
			}
			defer cancel()
			frames := make(chan screenstream.Message, 1)
			if c.recorder != nil {
				frames <- validScreenFrame(1)
			} else {
				c.recorder = &fakeFrameRecorder{}
			}
			var sink ScreenSink = &fakeScreenSink{}
			if c.sink != nil {
				sink = c.sink()
			}
			session := newLeavingSession(frames)
			close(session.leave)
			select {
			case err := <-relayLeaving(ctx, session, c.recorder, sink):
				if !errors.Is(err, c.want) {
					t.Fatalf("ended with %v, want %v", err, c.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the relay did not end")
			}
			if calls, _ := session.left(); calls != 0 || !session.isClosed() {
				t.Fatalf("left %d time(s), closed %v: this end cuts the target at once", calls, session.isClosed())
			}
		})
	}
}
