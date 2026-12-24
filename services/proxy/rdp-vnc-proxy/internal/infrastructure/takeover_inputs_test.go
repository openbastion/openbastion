package infrastructure

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

func prepareActiveTakeover(t *testing.T, mode string) (*TakeoverInputHub, string, TakeoverAttachment) {
	t.Helper()
	hub := NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("session-1", "requester-1", screenstream.ProtocolRDP, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ticket, expires, err := hub.Prepare("session-1", "tak_123", "admin-1", "requester-1", "rdp", mode, "lease_"+strings.Repeat("a", 64), 15*time.Second, now.Add(10*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.After(now) {
		t.Fatalf("ticket expiry %s is not in the future", expires)
	}
	if err := hub.Activate("session-1", "tak_123", "lease_"+strings.Repeat("a", 64), now); err != nil {
		t.Fatal(err)
	}
	attachment, err := hub.ConsumeTicket(ticket, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return hub, ticket, attachment
}

func TestTakeoverInputHub_OneShotTicketAndAttributedAdminInput(t *testing.T) {
	hub, ticket, attachment := prepareActiveTakeover(t, "exclusive")
	if _, err := hub.ConsumeTicket(ticket, time.Now().UTC()); !errors.Is(err, ErrTakeoverTicket) {
		t.Fatalf("ticket replay = %v", err)
	}
	if err := attachment.Validate(); err != nil {
		t.Fatal(err)
	}
	encoded, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61})
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.PublishAdminInput(context.Background(), attachment.SessionID, attachment.RequestID, encoded); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-hub.AdminInputs(attachment.SessionID):
		if input.ActorKind != "administrator" || input.ActorUserID != "admin-1" || input.TakeoverRequestID != "tak_123" || input.TakeoverMode != "exclusive" {
			t.Fatalf("untrusted input provenance: %+v", input)
		}
	case <-time.After(time.Second):
		t.Fatal("admin input was not delivered to the active relay")
	}
}

func TestTakeoverInputHub_RejectsForbiddenChannelsAndModes(t *testing.T) {
	hub, _, attachment := prepareActiveTakeover(t, "shared")
	clipboard := make([]byte, screenstream.InputMessageSize+1)
	if err := hub.PublishAdminInput(context.Background(), attachment.SessionID, attachment.RequestID, clipboard); !errors.Is(err, ErrTakeoverInput) {
		t.Fatalf("clipboard channel = %v", err)
	}
	resize, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputResize, X: 800, Y: 600})
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.PublishAdminInput(context.Background(), attachment.SessionID, attachment.RequestID, resize); !errors.Is(err, ErrTakeoverInput) {
		t.Fatalf("resize channel = %v", err)
	}
	if err := hub.PublishAdminInput(context.Background(), attachment.SessionID, "other-request", make([]byte, screenstream.InputMessageSize)); !errors.Is(err, ErrTakeoverInput) {
		t.Fatalf("foreign request = %v", err)
	}
}

func TestTakeoverInputHub_RevokeWaitsForReleaseAllBarrier(t *testing.T) {
	hub, _, attachment := prepareActiveTakeover(t, "exclusive")
	if err := hub.SetAdminTransport(attachment.SessionID, attachment.RequestID, func() {}, func(context.Context, screenstream.Message) error { return nil }); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		confirmed, err := hub.Revoke(context.Background(), attachment.SessionID, attachment.RequestID, attachment.LeaseID)
		if err != nil {
			result <- err
			return
		}
		if !confirmed {
			result <- errors.New("revoke not confirmed")
			return
		}
		result <- nil
	}()
	select {
	case input := <-hub.AdminInputs(attachment.SessionID):
		event, err := screenstream.DecodeInput(input.Data, 65535, 65535)
		if err != nil || event.Type != screenstream.InputReleaseAll {
			t.Fatalf("revoke barrier = %#v err=%v", event, err)
		}
		if input.Ack == nil {
			t.Fatal("release-all barrier has no acknowledgement")
		}
		input.Ack <- nil
		close(input.Ack)
	case <-time.After(time.Second):
		t.Fatal("revoke did not enqueue release-all barrier")
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("revoke did not wait for acknowledgement")
	}
	if active, _, _ := hub.State(attachment.SessionID); active {
		t.Fatal("lease remains active after confirmed revocation")
	}
}

func TestTakeoverInputHub_RejectsSecondLeaseForSameScreen(t *testing.T) {
	hub := NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("session-1", "requester-1", screenstream.ProtocolVNC, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hub.Prepare("session-1", "tak-1", "admin-1", "requester-1", "vnc", "shared", "lease_"+strings.Repeat("b", 64), 15*time.Second, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hub.Prepare("session-1", "tak-2", "admin-2", "requester-1", "vnc", "exclusive", "lease_"+strings.Repeat("c", 64), 15*time.Second, now.Add(time.Minute), now); !errors.Is(err, ErrTakeoverUnavailable) {
		t.Fatalf("second lease = %v", err)
	}
}

func TestTakeoverInputHub_LeaseExpiryRestoresRequesterAndReportsReason(t *testing.T) {
	hub := NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("session-expiry", "requester-1", screenstream.ProtocolVNC, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ticket, _, err := hub.Prepare("session-expiry", "tak-expiry", "admin-1", "requester-1", "vnc", "shared", "lease_"+strings.Repeat("d", 64), 15*time.Second, now.Add(150*time.Millisecond), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Activate("session-expiry", "tak-expiry", "lease_"+strings.Repeat("d", 64), now); err != nil {
		t.Fatal(err)
	}
	_ = ticket // the admin intentionally never attaches
	reported := make(chan string, 1)
	hub.SetEndReporter(func(_ context.Context, _, _, _, reason string) error { reported <- reason; return nil })
	select {
	case input := <-hub.AdminInputs("session-expiry"):
		if event, err := screenstream.DecodeInput(input.Data, 65535, 65535); err != nil || event.Type != screenstream.InputReleaseAll {
			t.Fatalf("expiry barrier=%+v err=%v", event, err)
		}
		input.Ack <- nil
		close(input.Ack)
	case <-time.After(2 * time.Second):
		t.Fatal("lease expiry did not revoke the admin channel")
	}
	select {
	case reason := <-reported:
		if reason != "admin_attach_timeout" {
			t.Fatalf("reason=%q", reason)
		}
	case <-time.After(time.Second):
		t.Fatal("proxy did not report expiry")
	}
	if active, _, _ := hub.State("session-expiry"); active {
		t.Fatal("expired takeover remains active")
	}
}

func TestTakeoverInputHub_RejectsAdminEqualsRequesterAndDeadlineBeyondSession(t *testing.T) {
	hub := NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("session-1", "requester-1", screenstream.ProtocolRDP, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	lease := "lease_" + strings.Repeat("e", 64)
	if _, _, err := hub.Prepare("session-1", "tak-self", "requester-1", "requester-1", "rdp", "shared", lease, 15*time.Second, now.Add(time.Minute), now); !errors.Is(err, ErrTakeoverUnavailable) {
		t.Fatalf("self takeover=%v", err)
	}
	if _, _, err := hub.Prepare("session-1", "tak-long", "admin-1", "requester-1", "rdp", "shared", lease, 15*time.Second, now.Add(2*time.Hour), now); !errors.Is(err, ErrTakeoverUnavailable) {
		t.Fatalf("deadline beyond session=%v", err)
	}
}

func TestTakeoverInputHub_ConcurrentRevokeSharesOneRestorationBarrier(t *testing.T) {
	hub, _, attachment := prepareActiveTakeover(t, "exclusive")
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() {
		ok, err := hub.Revoke(context.Background(), attachment.SessionID, attachment.RequestID, attachment.LeaseID)
		if err == nil && !ok {
			err = errors.New("first revoke not confirmed")
		}
		first <- err
	}()
	input := <-hub.AdminInputs(attachment.SessionID)
	go func() {
		ok, err := hub.Revoke(context.Background(), attachment.SessionID, attachment.RequestID, attachment.LeaseID)
		if err == nil && !ok {
			err = errors.New("second revoke not confirmed")
		}
		second <- err
	}()
	input.Ack <- nil
	close(input.Ack)
	for name, result := range map[string]<-chan error{"first": first, "second": second} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("%s revoke: %v", name, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s revoke did not observe the shared barrier", name)
		}
	}
}
