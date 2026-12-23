package infrastructure

import (
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// Whatever happens between Subscribe and the first write, the observer gets its HELLO, exactly one,
// and it is never found among the frames.
func TestShadowSubscriptionKeepsItsHelloWhateverEmptiesTheQueue(t *testing.T) {
	now := time.Now().UTC()
	hello := screenstream.Message{Type: screenstream.TypeHello, SessionID: "s", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)}
	frame := screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: []byte("key")}
	delta := screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: 2, Timestamp: now, Width: 1, Height: 1, Rects: []screenstream.Rect{{Width: 1, Height: 1, PNG: []byte("d")}}}
	later := hello
	later.ExpiresAt = now.Add(2 * time.Hour)
	later.PasteKey, later.ClipboardToTarget = []byte("paste-key"), true

	for name, tc := range map[string]struct {
		between func(*testing.T, *ShadowObserverHub)
		expires time.Time
		want    []screenstream.MessageType
	}{
		"nothing":        {func(*testing.T, *ShadowObserverHub) {}, hello.ExpiresAt, nil},
		"key frame":      {func(_ *testing.T, h *ShadowObserverHub) { h.Publish("s", frame) }, hello.ExpiresAt, []screenstream.MessageType{screenstream.TypeFrame}},
		"two key frames": {func(_ *testing.T, h *ShadowObserverHub) { h.Publish("s", frame); h.Publish("s", frame) }, hello.ExpiresAt, []screenstream.MessageType{screenstream.TypeFrame}},
		"too many deltas": {func(_ *testing.T, h *ShadowObserverHub) {
			h.Publish("s", frame)
			for range maxShadowObserverDeltas + 1 {
				h.Publish("s", delta)
			}
		}, hello.ExpiresAt, nil},
		"armed again": {func(t *testing.T, h *ShadowObserverHub) {
			if err := h.Arm("s", "r"); err != nil {
				t.Fatal(err)
			}
		}, hello.ExpiresAt, nil},
		"revoked after a frame": {func(_ *testing.T, h *ShadowObserverHub) { h.Publish("s", frame); h.Revoke("s", "r") }, hello.ExpiresAt, []screenstream.MessageType{screenstream.TypeEnd}},
		"session ended": {func(_ *testing.T, h *ShadowObserverHub) {
			h.Publish("s", screenstream.Message{Type: screenstream.TypeEnd, Sequence: 3, Timestamp: now, EndCode: screenstream.EndCodeSessionEnded, Text: "session_ended"})
		}, hello.ExpiresAt, []screenstream.MessageType{screenstream.TypeEnd}},
		"a newer HELLO": {func(_ *testing.T, h *ShadowObserverHub) { h.Publish("s", later) }, later.ExpiresAt, nil},
	} {
		t.Run(name, func(t *testing.T) {
			hub := NewShadowObserverHub()
			hub.Publish("s", hello)
			if err := hub.Arm("s", "r"); err != nil {
				t.Fatal(err)
			}
			subscription, err := hub.Subscribe("s", "r")
			if err != nil {
				t.Fatal(err)
			}
			defer subscription.Close()
			tc.between(t, hub)
			got := subscription.Hello()
			if got.Type != screenstream.TypeHello || got.SessionID != "s" || !got.ExpiresAt.Equal(tc.expires) || len(got.PasteKey) != 0 || got.ClipboardToTarget {
				t.Fatalf("HELLO = %+v", got)
			}
			var types []screenstream.MessageType
			for open := true; open; {
				select {
				case message, ok := <-subscription.Frames():
					if open = ok; ok {
						types = append(types, message.Type)
					}
				default:
					open = false
				}
			}
			if len(types) != len(tc.want) || (len(types) == 1 && types[0] != tc.want[0]) {
				t.Fatalf("after the HELLO: types %v, want %v", types, tc.want)
			}
		})
	}
}

// Once taken, a HELLO published again goes through the queue: the hub does not hide it.
func TestShadowSubscriptionQueuesAHelloPublishedAfterTheFirstWasTaken(t *testing.T) {
	now := time.Now().UTC()
	hub := NewShadowObserverHub()
	hello := screenstream.Message{Type: screenstream.TypeHello, SessionID: "s", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)}
	hub.Publish("s", hello)
	if err := hub.Arm("s", "r"); err != nil {
		t.Fatal(err)
	}
	subscription, err := hub.Subscribe("s", "r")
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Close()
	subscription.Hello()
	hub.Publish("s", hello)
	select {
	case message := <-subscription.Frames():
		if message.Type != screenstream.TypeHello {
			t.Fatalf("queued type %d, want HELLO", message.Type)
		}
	default:
		t.Fatal("the repeated HELLO was dropped")
	}
}
