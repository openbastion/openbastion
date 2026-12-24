package interfaces

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type muxTestSink struct {
	mu       sync.Mutex
	messages []screenstream.Message
	inputs   chan []byte
}

func (s *muxTestSink) Send(_ context.Context, message screenstream.Message) error {
	s.mu.Lock()
	s.messages = append(s.messages, message)
	s.mu.Unlock()
	return nil
}
func (s *muxTestSink) ReceiveInput(ctx context.Context) ([]byte, error) {
	select {
	case input := <-s.inputs:
		return input, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func activeMux(t *testing.T, mode string) (*takeoverScreenMux, *infrastructure.TakeoverInputHub, *muxTestSink) {
	t.Helper()
	hub := infrastructure.NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("s1", "requester-1", screenstream.ProtocolRDP, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ticket, _, err := hub.Prepare("s1", "tak-1", "admin-1", "requester-1", "rdp", mode, "lease_"+strings.Repeat("b", 64), 15*time.Second, now.Add(10*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Activate("s1", "tak-1", "lease_"+strings.Repeat("b", 64), now); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.ConsumeTicket(ticket, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	primary := &muxTestSink{inputs: make(chan []byte, 8)}
	mux := &takeoverScreenMux{primary: primary, requester: primary, hub: hub, sessionID: "s1", requesterID: "requester-1"}
	if err := hub.SetAdminTransport("s1", "tak-1", func() {}, func(context.Context, screenstream.Message) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return mux, hub, primary
}

func TestTakeoverScreenMux_ExclusiveBlocksRequesterAndAttributesAdmin(t *testing.T) {
	mux, hub, primary := activeMux(t, "exclusive")
	requesterEvent, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61})
	primary.inputs <- requesterEvent
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := make(chan proxycore.ScreenInput, 1)
	go func() {
		input, err := mux.ReceiveAttributedInput(ctx)
		if err == nil {
			result <- input
		}
	}()
	// The requester's event must be consumed and discarded while the lease is exclusive.
	adminEvent, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputPointer, X: 10, Y: 10})
	if err := hub.PublishAdminInput(ctx, "s1", "tak-1", adminEvent); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-result:
		if input.ActorKind != "administrator" || input.ActorUserID != "admin-1" || input.TakeoverRequestID != "tak-1" || input.TakeoverMode != "exclusive" {
			t.Fatalf("admin input provenance = %+v", input)
		}
	case <-ctx.Done():
		t.Fatal("administrator input was not selected after requester input was blocked")
	}
}

func TestTakeoverScreenMux_SharedAllowsRequesterAndFansOutFrames(t *testing.T) {
	mux, hub, primary := activeMux(t, "shared")
	requesterEvent, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x62})
	primary.inputs <- requesterEvent
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	input, err := mux.ReceiveAttributedInput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if input.ActorKind != "requester" || input.ActorUserID != "requester-1" || input.TakeoverRequestID != "tak-1" || input.TakeoverMode != "shared" {
		t.Fatalf("requester input provenance = %+v", input)
	}
	var mu sync.Mutex
	var adminFrames []screenstream.Message
	if err := hub.SetAdminTransport("s1", "tak-1", func() {}, func(_ context.Context, m screenstream.Message) error {
		mu.Lock()
		adminFrames = append(adminFrames, m)
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	frame := screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, SessionID: "s1"}
	if err := mux.Send(ctx, frame); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(adminFrames) != 1 || adminFrames[0].Sequence != 1 {
		t.Fatalf("admin frame fanout = %+v", adminFrames)
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	if len(primary.messages) != 1 {
		t.Fatalf("requester frames = %d, want 1", len(primary.messages))
	}
}

// One reader for the whole session: a reader started by each call would outlive it and take the
// requester's next inputs with it, which then reach neither the target nor the audit.
func TestTakeoverScreenMux_EveryRequesterInputArrivesInOrder(t *testing.T) {
	mux, _, primary := activeMux(t, "shared")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	const inputs = 40
	go func() {
		for i := range inputs {
			event, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: uint32(0x100 + i)})
			select {
			case primary.inputs <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	for i := range inputs {
		input, err := mux.ReceiveAttributedInput(ctx)
		if err != nil {
			t.Fatalf("input %d never arrived: %v", i, err)
		}
		event, err := screenstream.DecodeInput(input.Data, 100, 100)
		if err != nil || event.Keysym != uint32(0x100+i) {
			t.Fatalf("input %d is %#x (err %v): one was lost or overtaken", i, event.Keysym, err)
		}
	}
}
