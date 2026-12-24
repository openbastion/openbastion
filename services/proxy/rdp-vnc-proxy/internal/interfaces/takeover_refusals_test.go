package interfaces

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type refusalAudit struct {
	events chan infrastructure.TakeoverInputRefusal
	err    error
}

func newRefusalAudit(err error) *refusalAudit {
	return &refusalAudit{events: make(chan infrastructure.TakeoverInputRefusal, 100), err: err}
}

func (a *refusalAudit) AuditTakeoverInputRefused(ctx context.Context, r infrastructure.TakeoverInputRefusal) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	a.events <- r
	return a.err
}

func (a *refusalAudit) next(t *testing.T) infrastructure.TakeoverInputRefusal {
	t.Helper()
	select {
	case r := <-a.events:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("the refusal was not audited")
		return infrastructure.TakeoverInputRefusal{}
	}
}

func (a *refusalAudit) none(t *testing.T) {
	t.Helper()
	select {
	case r := <-a.events:
		t.Fatalf("unexpected event %+v", r)
	case <-time.After(50 * time.Millisecond):
	}
}

func inputBytes(t *testing.T, e screenstream.InputEvent) []byte {
	t.Helper()
	data, err := screenstream.EncodeInput(e)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The requester keeps typing and moving the mouse while suspended: nothing passes, and the trail
// says so once per kind of input, not once per mouse move.
func TestTakeoverScreenMux_ExclusiveModeAuditsWhatItRefusesWithinABudget(t *testing.T) {
	mux, hub, primary := activeMux(t, "exclusive")
	audit := newRefusalAudit(nil)
	mux.refusals, mux.protocol = newTakeoverRefusals(audit, hub), screenstream.ProtocolRDP
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	passed := make(chan proxycore.ScreenInput, 1)
	go func() {
		if input, err := mux.ReceiveAttributedInput(ctx); err == nil {
			passed <- input
		}
	}()
	key := inputBytes(t, screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	for i := range 50 {
		primary.inputs <- inputBytes(t, screenstream.InputEvent{Type: screenstream.InputPointer, X: uint16(i)})
		primary.inputs <- key
	}
	kinds := map[string]bool{}
	for range 2 {
		event := audit.next(t)
		kinds[event.InputKind] = true
		event.InputKind = ""
		if want := (infrastructure.TakeoverInputRefusal{SessionID: "s1", RequestID: "tak-1", Mode: "exclusive", Protocol: screenstream.ProtocolRDP,
			ActorKind: "requester", ActorUserID: "requester-1", Reason: "exclusive_mode"}); event != want {
			t.Fatalf("event %+v, want %+v", event, want)
		}
	}
	if !kinds["key"] || !kinds["pointer"] {
		t.Fatalf("kinds audited: %v", kinds)
	}
	for len(primary.inputs) > 0 {
		time.Sleep(time.Millisecond)
	}
	audit.none(t)
	if len(passed) != 0 {
		t.Fatal("an input of the suspended requester passed")
	}
}

// No takeover without its audit (ADR-0206): the refusal still holds, and the takeover ends.
func TestTakeoverScreenMux_ARefusalThatCannotBeAuditedEndsTheTakeover(t *testing.T) {
	mux, hub, primary := activeMux(t, "exclusive")
	mux.refusals, mux.protocol = newTakeoverRefusals(newRefusalAudit(errors.New("audit down")), hub), screenstream.ProtocolRDP
	ended := make(chan string, 1)
	hub.SetEndReporter(func(_ context.Context, _, _, _, reason string) error { ended <- reason; return nil })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	primary.inputs <- inputBytes(t, screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	input, err := mux.ReceiveAttributedInput(ctx)
	if err != nil || input.ActorKind != "system" || input.Ack == nil {
		t.Fatalf("got %+v (%v), want the release-all of the restitution, not the refused key", input, err)
	}
	input.Ack <- nil
	select {
	case reason := <-ended:
		if reason != "audit_unavailable" {
			t.Fatalf("ended with %q", reason)
		}
	case <-ctx.Done():
		t.Fatal("the takeover went on without its audit")
	}
}

func TestTakeoverScreenMux_AuditsWhatTheRelayRefusesDuringATakeoverOnly(t *testing.T) {
	mux, hub, _ := activeMux(t, "shared")
	audit := newRefusalAudit(nil)
	mux.refusals, mux.protocol = newTakeoverRefusals(audit, hub), screenstream.ProtocolVNC
	data := inputBytes(t, screenstream.InputEvent{Type: screenstream.InputPointer, X: 9000})
	mux.ScreenInputRefused(context.Background(), proxycore.ScreenInput{Data: data, ActorKind: "requester", ActorUserID: "requester-1"}, false)
	audit.none(t) // an ordinary session: not a takeover's event
	ended, cancel := context.WithCancel(context.Background())
	cancel() // the relay ends as it refuses
	for overBudget, reason := range map[bool]string{false: "invalid_for_session", true: "input_budget_exceeded"} {
		mux.ScreenInputRefused(ended, proxycore.ScreenInput{Data: data, ActorKind: "administrator", ActorUserID: "admin-1", TakeoverRequestID: "tak-1", TakeoverMode: "shared"}, overBudget)
		if event := audit.next(t); event.ActorUserID != "admin-1" || event.Reason != reason || event.InputKind != "pointer" || event.Mode != "shared" {
			t.Fatalf("event %+v", event)
		}
	}
}

// An administrator's client that sends what the channel does not take, against the real handler.
func TestTakeoverScreen_AuditsEachForbiddenInputOfTheAdministrator(t *testing.T) {
	key := inputBytes(t, screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	for name, test := range map[string]struct {
		typ               websocket.MessageType
		data              []byte
		wantKind, wantWhy string
	}{
		"text":      {websocket.MessageText, key, "unknown", "not_binary"},
		"password":  {websocket.MessageBinary, []byte(strings.Repeat("S3cret", 40)), "unknown", "message_too_large"},
		"resize":    {websocket.MessageBinary, inputBytes(t, screenstream.InputEvent{Type: screenstream.InputResize, X: 800, Y: 600}), "resize", "forbidden_type"},
		"truncated": {websocket.MessageBinary, key[:5], "key", "malformed"},
	} {
		t.Run(name, func(t *testing.T) {
			hub := infrastructure.NewTakeoverInputHub()
			now := time.Now().UTC()
			if _, err := hub.RegisterScreen("s1", "requester-1", screenstream.ProtocolRDP, now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			lease := "lease_" + strings.Repeat("c", 64)
			ticket, _, err := hub.Prepare("s1", "tak-1", "admin-1", "requester-1", "rdp", "shared", lease, 15*time.Second, now.Add(time.Minute), now)
			if err != nil {
				t.Fatal(err)
			}
			if err := hub.Activate("s1", "tak-1", lease, now); err != nil {
				t.Fatal(err)
			}
			inputs := hub.AdminInputs("s1")
			reached := make(chan string, 8)
			go func() { // the relay: acknowledges the restitution's release-all
				for input := range inputs {
					reached <- input.ActorKind
					if input.Ack != nil {
						input.Ack <- nil
					}
				}
			}()
			audit := newRefusalAudit(nil)
			s := (&HTTPServer{}).WithTakeoverHub(hub).WithTakeoverRefusalAudit(audit)
			server := httptest.NewServer(http.HandlerFunc(s.takeoverScreen))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, _, err := websocket.Dial(ctx, server.URL, &websocket.DialOptions{Subprotocols: []string{screenSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err := conn.Write(ctx, test.typ, test.data); err != nil {
				t.Fatal(err)
			}
			want := infrastructure.TakeoverInputRefusal{SessionID: "s1", RequestID: "tak-1", Mode: "shared", Protocol: screenstream.ProtocolRDP, ActorKind: "administrator", ActorUserID: "admin-1", InputKind: test.wantKind, Reason: test.wantWhy}
			if event := audit.next(t); event != want {
				t.Fatalf("event %+v, want %+v", event, want)
			}
			// The client has not answered the close: the requester gets the control back all the same.
			select {
			case who := <-reached:
				if who != "system" {
					t.Fatalf("an input of the %s reached the relay", who)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the restitution waits for an administrator who does not answer")
			}
			if _, _, err := conn.Read(ctx); err == nil {
				t.Fatal("the channel stayed open after a refusal")
			}
		})
	}
}
