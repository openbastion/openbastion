package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

func shadowTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 20, G: 40, B: 60, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func armShadowTest(t *testing.T, s *HTTPServer, sessionID, requestID string) string {
	t.Helper()
	now := time.Now().UTC()
	s.shadowHub.Publish(sessionID, screenstream.Message{Type: screenstream.TypeHello, SessionID: sessionID, Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour), PasteKey: []byte("not-for-observer"), ClipboardToTarget: true, ClipboardFromTarget: true, Resizable: true})
	ticket, err := s.shadowPending.Register(sessionID, requestID, time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.shadowHub.Arm(sessionID, requestID); err != nil {
		t.Fatal(err)
	}
	return ticket
}

type shadowPrimarySinkStub struct {
	messages []screenstream.Message
	err      error
}

func (s *shadowPrimarySinkStub) Send(_ context.Context, message screenstream.Message) error {
	if s.err != nil {
		return s.err
	}
	s.messages = append(s.messages, message)
	return nil
}
func (*shadowPrimarySinkStub) ReceiveInput(context.Context) ([]byte, error) {
	return nil, context.Canceled
}

func TestShadowFanoutNeverPublishesUnacknowledgedFrameAndPropagatesRecordingLoss(t *testing.T) {
	hub := infrastructure.NewShadowObserverHub()
	now := time.Now().UTC()
	hello := screenstream.Message{Type: screenstream.TypeHello, SessionID: "recorded-session", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)}
	hub.Publish("recorded-session", hello)
	if err := hub.Arm("recorded-session", "request-1"); err != nil {
		t.Fatal(err)
	}
	subscription, err := hub.Subscribe("recorded-session", "request-1")
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Close()
	if got := <-subscription.Frames(); got.Type != screenstream.TypeHello {
		t.Fatalf("initial frame = %v, want HELLO", got.Type)
	}

	primary := &shadowPrimarySinkStub{err: context.DeadlineExceeded}
	fanout := &shadowFanoutScreenSink{primary: primary, hub: hub, sessionID: "recorded-session"}
	frame := screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: shadowTestPNG(t)}
	if err := fanout.Send(context.Background(), frame); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("primary Send error = %v, want primary screen-sink delivery failure", err)
	}
	select {
	case got := <-subscription.Frames():
		t.Fatalf("observer received frame without primary acceptance: %+v", got)
	default:
	}

	// The relay still publishes its terminal marker when the primary browser is gone. It carries
	// the recording failure, not the unacknowledged screen content.
	end := screenstream.Message{Type: screenstream.TypeEnd, Sequence: 1, Timestamp: now, EndCode: screenstream.EndCodeRecordingLost, Text: "recording_lost"}
	if err := fanout.Send(context.Background(), end); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("terminal primary Send error = %v, want the closed primary transport", err)
	}
	select {
	case got := <-subscription.Frames():
		if got.Type != screenstream.TypeEnd || got.EndCode != screenstream.EndCodeRecordingLost {
			t.Fatalf("observer received unexpected terminal marker: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("observer did not receive the recording-loss terminal marker")
	}
	select {
	case got, open := <-subscription.Frames():
		if open {
			t.Fatalf("observer received unexpected content after recording loss: %+v", got)
		}
	default:
	}
}

func shadowEstablishBody(sessionID, requestID string, deadline time.Time) string {
	leaseID := "lease_" + strings.Repeat("a", 64)
	encodedDeadline, _ := json.Marshal(deadline.UTC())
	return `{"session_id":"` + sessionID + `","request_id":"` + requestID + `","ttl_seconds":60,"lease_id":"` + leaseID + `","lease_ttl_seconds":15,"observation_expires_at":` + string(encodedDeadline) + `}`
}

func TestEstablishAndRevokeShadowAttachmentUseOneUseProxyOnlyTicket(t *testing.T) {
	s := testHTTPServer(readyGate{})
	now := time.Now().UTC()
	s.shadowHub.Publish("s1", screenstream.Message{Type: screenstream.TypeHello, SessionID: "s1", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	w := httptest.NewRecorder()
	s.establishShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-shadow", strings.NewReader(shadowEstablishBody("s1", "shd-1", now.Add(time.Minute)))))
	if w.Code != http.StatusOK {
		t.Fatalf("establish: %d %s", w.Code, w.Body.String())
	}
	var response establishShadowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.ProxyTicket == "" || !response.ExpiresAt.After(now) || strings.Contains(w.Body.String(), "vault") {
		t.Fatalf("unsafe proxy capability response: %+v %s", response, w.Body.String())
	}
	if _, err := s.shadowPending.Consume(response.ProxyTicket, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.shadowPending.Consume(response.ProxyTicket, now.Add(time.Second)); err == nil {
		t.Fatal("proxy capability reused")
	}

	ticket := armShadowTest(t, s, "s2", "shd-2")
	sub, err := s.shadowHub.Subscribe("s2", "shd-2")
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.revokeShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-shadow", strings.NewReader(`{"session_id":"s2","request_id":"shd-2"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}
	var revoked revokeShadowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &revoked); err != nil {
		t.Fatal(err)
	}
	if revoked.RevokedCount != 2 {
		t.Fatalf("revoked count=%d, want pending ticket + active observer", revoked.RevokedCount)
	}
	// A callback and an explicit requester revoke can race. Repeating the Proxy
	// operation after the first revoke must remain a successful no-op.
	w = httptest.NewRecorder()
	s.revokeShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-shadow", strings.NewReader(`{"session_id":"s2","request_id":"shd-2"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("idempotent revoke: %d %s", w.Code, w.Body.String())
	}
	var repeated revokeShadowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &repeated); err != nil {
		t.Fatal(err)
	}
	if repeated.RevokedCount != 0 {
		t.Fatalf("repeated revoke count=%d, want 0", repeated.RevokedCount)
	}
	if _, err := s.shadowPending.Consume(ticket, now.Add(time.Second)); err == nil {
		t.Fatal("revoked ticket still valid")
	}
	<-sub.Frames() // HELLO
	if end, ok := <-sub.Frames(); !ok || end.Type != screenstream.TypeEnd || end.EndCode != screenstream.EndCodeSessionRevoked {
		t.Fatalf("observer was not closed: %+v open=%v", end, ok)
	}
}

type shadowEndReporterStub struct{ called chan [3]string }

func (r shadowEndReporterStub) ReportShadowEnded(_ context.Context, session, request, reason string) error {
	r.called <- [3]string{session, request, reason}
	return nil
}

func TestShadowScreenStreamsOnlyExistingFramesAndRejectsClientInput(t *testing.T) {
	s := testHTTPServer(readyGate{})
	s.allowedOrigins = []string{"example.test"}
	ticket := armShadowTest(t, s, "existing-session", "request-1")
	reporter := shadowEndReporterStub{called: make(chan [3]string, 1)}
	s.WithShadowEndReporter(reporter)
	now := time.Now().UTC()
	s.shadowHub.Publish("existing-session", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: shadowTestPNG(t)})
	// No Listener, codec, recorder, or credential fetcher is configured: the shadow route can still
	// subscribe to the existing screen stream, proving it does not open a second target connection.
	server := httptest.NewServer(s.Routes())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/internal/v1/shadow-screen", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + ticket}, "Origin": []string{"https://example.test"}}, Subprotocols: []string{shadowSubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	read := func() screenstream.Message {
		typ, data, err := client.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("message type=%v", typ)
		}
		message, err := screenstream.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	hello := read()
	if hello.Type != screenstream.TypeHello || len(hello.PasteKey) != 0 || hello.ClipboardToTarget || hello.ClipboardFromTarget || hello.Resizable {
		t.Fatalf("unsafe Shadow HELLO: %+v", hello)
	}
	frame := read()
	if frame.Type != screenstream.TypeFrame || len(frame.PNG) == 0 {
		t.Fatalf("frame: %+v", frame)
	}
	if err := client.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	_, _, err = client.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("observer input was not explicitly rejected: %v (status %d)", err, websocket.CloseStatus(err))
	}
	_ = client.Close(websocket.StatusNormalClosure, "test complete")
	select {
	case reported := <-reporter.called:
		if reported != [3]string{"existing-session", "request-1", "observer_closed"} {
			t.Fatalf("unexpected callback: %v", reported)
		}
	case <-ctx.Done():
		t.Fatal("Proxy did not report Shadow closure to Broker")
	}
}

func TestRenewShadowRequiresMatchingLiveLeaseAndCannotRenewAfterRevoke(t *testing.T) {
	s := testHTTPServer(readyGate{})
	now := time.Now().UTC()
	deadline := now.Add(time.Minute)
	s.shadowHub.Publish("renew-http", screenstream.Message{Type: screenstream.TypeHello, SessionID: "renew-http", Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Hour)})
	leaseID := "lease_" + strings.Repeat("a", 64)
	if err := s.shadowHub.ArmLease("renew-http", "request-http", leaseID, 15*time.Second, deadline, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.shadowHub.RenewLease("renew-http", "request-http", leaseID, 15*time.Second, deadline); err == nil {
		t.Fatal("Broker renewed a lease before any observer WebSocket attached")
	}
	observer, err := s.shadowHub.Subscribe("renew-http", "request-http")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	<-observer.Frames() // HELLO
	body := func() string {
		encoded, _ := json.Marshal(deadline)
		return `{"session_id":"renew-http","request_id":"request-http","lease_id":"` + leaseID + `","lease_ttl_seconds":15,"observation_expires_at":` + string(encoded) + `}`
	}
	w := httptest.NewRecorder()
	s.renewShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/renew-shadow", strings.NewReader(body())))
	if w.Code != http.StatusOK {
		t.Fatalf("valid renewal: %d %s", w.Code, w.Body.String())
	}
	if n := s.shadowHub.Revoke("renew-http", "request-http"); n != 1 {
		t.Fatalf("revoked observers: %d", n)
	}
	w = httptest.NewRecorder()
	s.renewShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/renew-shadow", strings.NewReader(body())))
	if w.Code != http.StatusConflict {
		t.Fatalf("renewal after revoke = %d, want 409", w.Code)
	}
}

func TestEstablishShadowRequiresAnAlreadyActiveScreenAndStrictBody(t *testing.T) {
	s := testHTTPServer(readyGate{})
	w := httptest.NewRecorder()
	s.establishShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-shadow", strings.NewReader(strings.TrimSuffix(shadowEstablishBody("missing", "r", time.Now().Add(time.Minute)), "}")+`,"extra":true}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field accepted: %d", w.Code)
	}
	w = httptest.NewRecorder()
	s.establishShadow(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-shadow", strings.NewReader(shadowEstablishBody("missing", "r", time.Now().Add(time.Minute)))))
	if w.Code != http.StatusConflict {
		t.Fatalf("inactive session accepted: %d %s", w.Code, w.Body.String())
	}
	if _, err := s.shadowPending.Register("s", "r", time.Hour+time.Second, time.Now()); err == nil {
		t.Fatal("proxy accepted a ticket longer than the hard 60-minute cap")
	}
}
