package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

func TestAuditTakeoverInputRefused_SaysWhoAndWhyNeverWhat(t *testing.T) {
	var got auditEventRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := &AuditHTTPClient{BaseURL: server.URL, Client: server.Client()}
	good := TakeoverInputRefusal{SessionID: "s1", RequestID: "tak-1", Mode: "exclusive", Protocol: screenstream.ProtocolVNC, ActorKind: "requester", ActorUserID: "requester-1", InputKind: "key", Reason: TakeoverRefusedExclusive}
	if err := client.AuditTakeoverInputRefused(context.Background(), good); err != nil {
		t.Fatal(err)
	}
	want := auditEventRequest{ActorID: "requester-1", Action: "session.takeover_input_refused", ResourceType: "session", ResourceID: "s1", Success: false,
		Details: map[string]string{"protocol": "vnc", "actor_kind": "requester", "takeover_request_id": "tak-1", "takeover_mode": "exclusive", "input_kind": "key", "reason": "exclusive_mode"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("event = %+v\nwant    %+v", got, want)
	}
	got = auditEventRequest{}
	for name, change := range map[string]func(*TakeoverInputRefusal){
		"no actor":     func(r *TakeoverInputRefusal) { r.ActorUserID = "" },
		"no takeover":  func(r *TakeoverInputRefusal) { r.RequestID = "" },
		"free reason":  func(r *TakeoverInputRefusal) { r.Reason = "S3cret" },
		"free kind":    func(r *TakeoverInputRefusal) { r.InputKind = "S3cret" },
		"unknown mode": func(r *TakeoverInputRefusal) { r.Mode = "silent" },
		"system actor": func(r *TakeoverInputRefusal) { r.ActorKind = "system" },
	} {
		bad := good
		change(&bad)
		if err := client.AuditTakeoverInputRefused(context.Background(), bad); err == nil || got.Action != "" {
			t.Errorf("%s: err=%v, sent %+v", name, err, got)
		}
	}
}

func TestPublishAdminInput_SaysWhyItRefuses(t *testing.T) {
	hub, _, attachment := prepareActiveTakeover(t, "shared")
	encode := func(e screenstream.InputEvent) []byte {
		data, err := screenstream.EncodeInput(e)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	key := encode(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	clipboard := append([]byte(nil), key...)
	clipboard[1] = byte(screenstream.InputClipboard)
	brokenKey := append([]byte(nil), key...)
	clear(brokenKey[4:10]) // neither a keysym nor a scancode
	for name, test := range map[string]struct {
		request, want string
		data          []byte
	}{
		"short":           {attachment.RequestID, TakeoverRefusedMalformed, key[:4]},
		"key without key": {attachment.RequestID, TakeoverRefusedMalformed, brokenKey},
		"resize":          {attachment.RequestID, TakeoverRefusedForbiddenType, encode(screenstream.InputEvent{Type: screenstream.InputResize, X: 800, Y: 600})},
		"clipboard":       {attachment.RequestID, TakeoverRefusedForbiddenType, clipboard},
		"other takeover":  {"tak_other", TakeoverRefusedInactive, key},
	} {
		err := hub.PublishAdminInput(context.Background(), attachment.SessionID, test.request, test.data)
		if !errors.Is(err, ErrTakeoverInput) || TakeoverRefusalReason(err) != test.want {
			t.Errorf("%s: %v, want the reason %s", name, err, test.want)
		}
	}
	for range takeoverInputQueueSize {
		if err := hub.PublishAdminInput(context.Background(), attachment.SessionID, attachment.RequestID, key); err != nil {
			t.Fatal(err)
		}
	}
	late, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := hub.PublishAdminInput(late, attachment.SessionID, attachment.RequestID, key); TakeoverRefusalReason(err) != TakeoverRefusedQueueFull {
		t.Errorf("full queue: %v", err)
	}
	gone, cancelGone := context.WithCancel(context.Background())
	cancelGone()
	if err := hub.PublishAdminInput(gone, attachment.SessionID, attachment.RequestID, key); err == nil || TakeoverRefusalReason(err) != "" {
		t.Errorf("a channel that closed is not a refusal: %v", err)
	}
}

func TestTakeoverInputHub_LosingTheAuditEndsTheTakeoverAndSaysWhy(t *testing.T) {
	hub, _, attachment := prepareActiveTakeover(t, "exclusive")
	reported := make(chan string, 1)
	hub.SetEndReporter(func(_ context.Context, _, request, lease, reason string) error {
		reported <- strings.Join([]string{request, lease, reason}, " ")
		return nil
	})
	hub.SetUnrecoverableHandler(func(string) { t.Error("the session was cut") })
	go func() {
		release := <-hub.AdminInputs(attachment.SessionID)
		release.Ack <- nil
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	hub.AuditLost(ctx, attachment.SessionID, "tak_other") // an older takeover's: this one goes on
	if active, _, _ := hub.State(attachment.SessionID); !active {
		t.Fatal("the audit of another takeover ended this one")
	}
	hub.AuditLost(ctx, attachment.SessionID, attachment.RequestID)
	if active, _, _ := hub.State(attachment.SessionID); active {
		t.Fatal("the takeover outlived its audit")
	}
	if got, want := <-reported, attachment.RequestID+" "+attachment.LeaseID+" audit_unavailable"; got != want {
		t.Fatalf("reported %q, want %q", got, want)
	}
}
