package interfaces

import (
	"strings"
	"testing"
	"time"

	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ADR-0133: the Gateway relays an operator's password marker with its size and salted fingerprint,
// and refuses what the Video Recorder never writes.
func TestVideoEvents_AnOperatorPasteMarker(t *testing.T) {
	at := timestamppb.New(time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC))
	vault := &recordingv1.VideoRecordingEvent{EventId: "e1", SessionId: "s1", EventType: "secret_injection_started", Protocol: "rdp", Source: "vault", AccountId: "a1", OccurredAt: at}
	paste := &recordingv1.VideoRecordingEvent{EventId: "e2", SessionId: "s1", EventType: "secret_paste_started", Protocol: "vnc", Source: "operator", AccountId: "a1", OccurredAt: at,
		PasteBytes: 9, PasteSalt: strings.Repeat("0", 32), PasteSha256: strings.Repeat("f", 64)}
	got, err := toVideoEventsResponse(&recordingv1.GetVideoEventsResponse{Events: []*recordingv1.VideoRecordingEvent{vault, paste}}, "s1")
	if err != nil || len(got.Events) != 2 || got.Events[1].PasteBytes != 9 || got.Events[1].PasteSHA256 != strings.Repeat("f", 64) || got.Events[0].PasteSalt != "" {
		t.Fatalf("%+v, %v", got, err)
	}
	for name, event := range map[string]*recordingv1.VideoRecordingEvent{
		"a Vault marker with a fingerprint": {EventId: "e3", SessionId: "s1", EventType: "secret_injection_started", Protocol: "rdp", Source: "vault", AccountId: "a1", OccurredAt: at, PasteSha256: strings.Repeat("f", 64)},
		"an operator marker without one":    {EventId: "e3", SessionId: "s1", EventType: "secret_paste_started", Protocol: "rdp", Source: "operator", AccountId: "a1", OccurredAt: at},
		"the text as fingerprint":           {EventId: "e3", SessionId: "s1", EventType: "secret_paste_started", Protocol: "rdp", Source: "operator", AccountId: "a1", OccurredAt: at, PasteBytes: 8, PasteSalt: strings.Repeat("0", 32), PasteSha256: "hunter22"},
	} {
		if _, err := toVideoEventsResponse(&recordingv1.GetVideoEventsResponse{Events: []*recordingv1.VideoRecordingEvent{event}}, "s1"); err == nil {
			t.Errorf("%s relayed", name)
		}
	}
}

func TestVideoEvents_ScreenInputAttributionIsValidatedAndReturned(t *testing.T) {
	at := timestamppb.New(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	input := &recordingv1.VideoRecordingEvent{EventId: "input-1", SessionId: "s1", EventType: "screen_input", Protocol: "rdp", Source: "administrator", AccountId: "a1", OccurredAt: at, ActorUserId: "admin-1", ActorKind: "administrator", TakeoverRequestId: "tak_123", InputSequence: 7, InputKind: "key", InputSha256: strings.Repeat("a", 64), TakeoverMode: "exclusive"}
	got, err := toVideoEventsResponse(&recordingv1.GetVideoEventsResponse{Events: []*recordingv1.VideoRecordingEvent{input}}, "s1")
	if err != nil || len(got.Events) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	event := got.Events[0]
	if event.ActorUserID != "admin-1" || event.ActorKind != "administrator" || event.TakeoverRequestID != "tak_123" || event.InputSequence != 7 || event.InputKind != "key" || event.InputSHA256 != strings.Repeat("a", 64) || event.TakeoverMode != "exclusive" {
		t.Fatalf("screen input attribution was not preserved: %+v", event)
	}
	for name, mutate := range map[string]func(*recordingv1.VideoRecordingEvent){
		"missing actor":                  func(e *recordingv1.VideoRecordingEvent) { e.ActorUserId = "" },
		"actor/source mismatch":          func(e *recordingv1.VideoRecordingEvent) { e.ActorKind = "requester" },
		"missing sequence":               func(e *recordingv1.VideoRecordingEvent) { e.InputSequence = 0 },
		"invalid input kind":             func(e *recordingv1.VideoRecordingEvent) { e.InputKind = "clipboard" },
		"invalid digest":                 func(e *recordingv1.VideoRecordingEvent) { e.InputSha256 = "not-a-digest" },
		"administrator without takeover": func(e *recordingv1.VideoRecordingEvent) { e.TakeoverRequestId, e.TakeoverMode = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := proto.Clone(input).(*recordingv1.VideoRecordingEvent)
			mutate(invalid)
			if _, err := toVideoEventsResponse(&recordingv1.GetVideoEventsResponse{Events: []*recordingv1.VideoRecordingEvent{invalid}}, "s1"); err == nil {
				t.Fatal("invalid screen input event was relayed")
			}
		})
	}
}
