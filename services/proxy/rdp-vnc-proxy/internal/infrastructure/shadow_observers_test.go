package infrastructure

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

func TestShadowObserverHubReplaysOnlySanitizedAcknowledgedFrames(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("session-1", screenstream.Message{Type: screenstream.TypeHello, SessionID: "session-1", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour), PasteKey: []byte("paste-key"), ClipboardToTarget: true, ClipboardFromTarget: true, Resizable: true})
	if err := hub.Arm("session-1", "request-1"); err != nil {
		t.Fatal(err)
	}
	hub.Publish("session-1", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: []byte("key-frame")})
	hub.Publish("session-1", screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: 2, Timestamp: now.Add(time.Second), Width: 1, Height: 1, Rects: []screenstream.Rect{{X: 0, Y: 0, Width: 1, Height: 1, PNG: []byte("delta")}}})
	stream, err := hub.Subscribe("session-1", "request-1")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	frames := stream.Frames()
	hello := <-frames
	if hello.Type != screenstream.TypeHello || len(hello.PasteKey) != 0 || hello.ClipboardToTarget || hello.ClipboardFromTarget || hello.Resizable {
		t.Fatalf("unsafe HELLO: %+v", hello)
	}
	key := <-frames
	if key.Type != screenstream.TypeFrame || string(key.PNG) != "key-frame" {
		t.Fatalf("key frame: %+v", key)
	}
	delta := <-frames
	if delta.Type != screenstream.TypeFrameDelta || string(delta.Rects[0].PNG) != "delta" {
		t.Fatalf("delta: %+v", delta)
	}
	// The hub never publishes clipboard messages to observers.
	hub.Publish("session-1", screenstream.Message{Type: screenstream.TypeClipboard, ClipboardText: "sensitive text"})
	select {
	case got := <-frames:
		t.Fatalf("unexpected non-frame message: %+v", got)
	default:
	}
}

func TestShadowObserverHubWaitsForKeyframeAndResynchronizesSlowObserver(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeHello, SessionID: "s", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: []byte("before-arm")})
	requestedKeyFrame := 0
	hub.SetKeyFrameRequester("s", func() { requestedKeyFrame++ })
	if err := hub.Arm("s", "r"); err != nil {
		t.Fatal(err)
	}
	if requestedKeyFrame != 1 {
		t.Fatalf("arming Shadow requested %d key frames, want exactly one", requestedKeyFrame)
	}
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: 2, Timestamp: now, Width: 1, Height: 1, Rects: []screenstream.Rect{{Width: 1, Height: 1, PNG: []byte("delta")}}})
	stream, err := hub.Subscribe("s", "r")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	<-stream.Frames() // HELLO
	select {
	case got := <-stream.Frames():
		t.Fatalf("stale frame before new key frame: %+v", got)
	default:
	}
	for i := 0; i < maxShadowObserverDeltas+1; i++ {
		hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: uint64(i + 1), Timestamp: now, Width: 1, Height: 1, Rects: []screenstream.Rect{{Width: 1, Height: 1, PNG: []byte("d")}}})
	}
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 100, Timestamp: now, Width: 1, Height: 1, PNG: []byte("resync")})
	got := <-stream.Frames()
	if got.Type != screenstream.TypeFrame || string(got.PNG) != "resync" {
		t.Fatalf("observer did not resync at key frame: %+v", got)
	}
}

func TestShadowObserverHubRequestsKeyFrameWhenRequesterRegistersAfterArm(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("late-session", screenstream.Message{Type: screenstream.TypeHello, SessionID: "late-session", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	if err := hub.Arm("late-session", "late-request"); err != nil {
		t.Fatal(err)
	}
	requestedKeyFrame := 0
	hub.SetKeyFrameRequester("late-session", func() { requestedKeyFrame++ })
	if requestedKeyFrame != 1 {
		t.Fatalf("late key-frame requester called %d times, want exactly one", requestedKeyFrame)
	}
}

func TestShadowObserverHubRejectsDuplicateAndClosesOnRevokeOrEnd(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeHello, SessionID: "s", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	if err := hub.Arm("s", "r"); err != nil {
		t.Fatal(err)
	}
	first, err := hub.Subscribe("s", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Subscribe("s", "r"); !errors.Is(err, ErrShadowObserverDuplicate) {
		t.Fatalf("duplicate observer: %v", err)
	}
	<-first.Frames() // HELLO
	// Fill the observer queue with one key frame and its maximum bounded delta set.
	// Revoke must drain the entire queue and still deliver its terminal marker.
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: []byte("queued-before-revoke")})
	for i := 0; i < maxShadowObserverDeltas; i++ {
		hub.Publish("s", screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: uint64(i + 2), Timestamp: now, Width: 1, Height: 1, Rects: []screenstream.Rect{{Width: 1, Height: 1, PNG: []byte("queued-delta")}}})
	}
	if n := hub.Revoke("s", "r"); n != 1 {
		t.Fatalf("revoked %d observers", n)
	}
	if end, ok := <-first.Frames(); !ok || end.Type != screenstream.TypeEnd || end.EndCode != screenstream.EndCodeSessionRevoked {
		t.Fatalf("revoke end: %+v open=%v", end, ok)
	} else if _, err := screenstream.Encode(end); err != nil {
		t.Fatalf("revoke END is not wire-encodable: %v", err)
	}
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeHello, SessionID: "s", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	if err := hub.Arm("s", "r2"); err != nil {
		t.Fatal(err)
	}
	second, err := hub.Subscribe("s", "r2")
	if err != nil {
		t.Fatal(err)
	}
	<-second.Frames() // HELLO
	hub.Publish("s", screenstream.Message{Type: screenstream.TypeEnd, Sequence: 1, Timestamp: now, EndCode: screenstream.EndCodeSessionEnded, Text: "session_ended"})
	if end, ok := <-second.Frames(); !ok || end.Type != screenstream.TypeEnd || end.EndCode != screenstream.EndCodeSessionEnded {
		t.Fatalf("session end: %+v open=%v", end, ok)
	} else if _, err := screenstream.Encode(end); err != nil {
		t.Fatalf("session END is not wire-encodable: %v", err)
	}
}

func TestShadowObserverHubLeaseExpiresAndClosesOnlyObserver(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("lease-session", screenstream.Message{Type: screenstream.TypeHello, SessionID: "lease-session", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	expired := make(chan struct{}, 1)
	if err := hub.ArmLease("lease-session", "request-lease", "lease-opaque", time.Second, now.Add(5*time.Second), func(sessionID, requestID string) {
		if sessionID != "lease-session" || requestID != "request-lease" {
			t.Errorf("expiry callback binding = %s/%s", sessionID, requestID)
		}
		expired <- struct{}{}
	}); err != nil {
		t.Fatal(err)
	}
	observer, err := hub.Subscribe("lease-session", "request-lease")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	<-observer.Frames() // HELLO
	select {
	case end, ok := <-observer.Frames():
		if !ok || end.Type != screenstream.TypeEnd || end.Text != "shadow_lease_expired" {
			t.Fatalf("observer did not receive lease-expiry END: %+v open=%v", end, ok)
		}
		if _, stillOpen := <-observer.Frames(); stillOpen {
			t.Fatal("observer stream remained open after lease-expiry END")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("observer WebSocket stream remained open after lease expiry")
	}
	select {
	case <-expired:
	case <-time.After(time.Second):
		t.Fatal("lease expiry callback was not delivered")
	}
	// The primary session remains active and can arm a later, distinct observation.
	if err := hub.Arm("lease-session", "request-next"); err != nil {
		t.Fatalf("lease expiry disarmed the primary screen session: %v", err)
	}
}

func TestShadowObserverHubRenewalExtendsLeaseButNeverPastBusinessDeadline(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	absoluteDeadline := now.Add(1800 * time.Millisecond)
	hub.Publish("renew-session", screenstream.Message{Type: screenstream.TypeHello, SessionID: "renew-session", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	expired := make(chan struct{}, 1)
	if err := hub.ArmLease("renew-session", "request-renew", "lease-renew", time.Second, absoluteDeadline, func(string, string) { expired <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	observer, err := hub.Subscribe("renew-session", "request-renew")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	<-observer.Frames() // HELLO
	time.Sleep(600 * time.Millisecond)
	deadline, err := hub.RenewLease("renew-session", "request-renew", "lease-renew", time.Second, now.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("renew valid lease: %v", err)
	}
	if deadline.After(absoluteDeadline) {
		t.Fatalf("renewal exceeded business deadline: got %s, max %s", deadline, absoluteDeadline)
	}
	time.Sleep(550 * time.Millisecond) // past the original one-second lease expiry
	select {
	case <-expired:
		t.Fatal("renewed lease expired at its previous deadline")
	default:
	}
	select {
	case <-expired:
	case <-time.After(time.Second):
		t.Fatal("renewed lease did not expire at its capped deadline")
	}
}

func TestShadowObserverHubRenewalRacingRevocationCannotRearmLease(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("race-session", screenstream.Message{Type: screenstream.TypeHello, SessionID: "race-session", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	expired := make(chan struct{}, 1)
	if err := hub.ArmLease("race-session", "request-race", "lease-race", time.Second, now.Add(5*time.Second), func(string, string) { expired <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	observer, err := hub.Subscribe("race-session", "request-race")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	<-observer.Frames() // HELLO

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	renewResult := make(chan error, 1)
	revokeResult := make(chan int, 1)
	go func() {
		defer wg.Done()
		<-start
		_, renewErr := hub.RenewLease("race-session", "request-race", "lease-race", time.Second, now.Add(5*time.Second))
		renewResult <- renewErr
	}()
	go func() {
		defer wg.Done()
		<-start
		revokeResult <- hub.Revoke("race-session", "request-race")
	}()
	close(start)
	wg.Wait()
	_ = <-renewResult // either order is valid; the terminal revoke must win.
	if removed := <-revokeResult; removed != 1 {
		t.Fatalf("revoked observers=%d, want 1", removed)
	}
	if _, err := hub.RenewLease("race-session", "request-race", "lease-race", time.Second, now.Add(5*time.Second)); err == nil {
		t.Fatal("renewal after concurrent revoke rearmed the lease")
	}
	if end, ok := <-observer.Frames(); !ok || end.Type != screenstream.TypeEnd || end.Text != "shadow_revoked" {
		t.Fatalf("observer did not receive revoke terminal frame: %+v open=%v", end, ok)
	}
	select {
	case <-expired:
		t.Fatal("revoked lease later fired its expiry callback")
	case <-time.After(1100 * time.Millisecond):
	}
}

func TestShadowObserverHubRenewalCannotResurrectRevokedLease(t *testing.T) {
	hub := NewShadowObserverHub()
	now := time.Now().UTC()
	hub.Publish("lease-session", screenstream.Message{Type: screenstream.TypeHello, SessionID: "lease-session", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	if err := hub.ArmLease("lease-session", "request-lease", "lease-opaque", time.Second, now.Add(5*time.Second), nil); err != nil {
		t.Fatal(err)
	}
	if n := hub.Revoke("lease-session", "request-lease"); n != 0 {
		t.Fatalf("revoke without an attached observer removed %d", n)
	}
	if _, err := hub.RenewLease("lease-session", "request-lease", "lease-opaque", time.Second, now.Add(5*time.Second)); err == nil {
		t.Fatal("renewal resurrected a revoked lease")
	}
	// A Proxy process restart loses its in-memory lease state; a delayed Broker
	// heartbeat cannot reconstruct that state from the opaque ID alone.
	restartedHub := NewShadowObserverHub()
	if _, err := restartedHub.RenewLease("lease-session", "request-lease", "lease-opaque", time.Second, now.Add(5*time.Second)); err == nil {
		t.Fatal("heartbeat recreated a lease after Proxy restart")
	}
}

func TestPendingShadowSessionsTicketIsOneUseBoundAndRevocable(t *testing.T) {
	pending := NewPendingShadowSessions()
	now := time.Now().UTC()
	ticket, err := pending.Register("session-1", "request-1", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pending.Register("session-1", "request-1", time.Minute, now); !errors.Is(err, ErrShadowObserverDuplicate) {
		t.Fatalf("duplicate ticket: %v", err)
	}
	got, err := pending.Consume(ticket, now.Add(time.Second))
	if err != nil || got.SessionID != "session-1" || got.RequestID != "request-1" {
		t.Fatalf("consume: %+v %v", got, err)
	}
	if _, err := pending.Consume(ticket, now.Add(time.Second)); !errors.Is(err, ErrInvalidShadowTicket) {
		t.Fatalf("ticket reused: %v", err)
	}
	ticket, err = pending.Register("session-1", "request-2", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if n := pending.Revoke("session-1", "request-2"); n != 1 {
		t.Fatalf("revoke removed %d", n)
	}
	if _, err := pending.Consume(ticket, now.Add(time.Second)); !errors.Is(err, ErrInvalidShadowTicket) {
		t.Fatalf("revoked ticket still valid: %v", err)
	}
	if _, err := pending.Register("session-1", "request-3", time.Hour+time.Second, now); !errors.Is(err, ErrInvalidShadowTicket) {
		t.Fatalf("oversized TTL accepted: %v", err)
	}
}
