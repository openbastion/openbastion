package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

func TestTakeoverHTTP_PrepareActivateAndRevokeRequireReleaseBarrier(t *testing.T) {
	hub := infrastructure.NewTakeoverInputHub()
	now := time.Now().UTC()
	if _, err := hub.RegisterScreen("session-http", "requester-1", screenstream.ProtocolRDP, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	server := &HTTPServer{takeoverHub: hub}
	leaseID := "lease_" + strings.Repeat("a", 64)
	prepare := map[string]any{"session_id": "session-http", "request_id": "tak-http", "admin_user_id": "admin-1", "requester_user_id": "requester-1", "protocol": "rdp", "mode": "exclusive", "lease_id": leaseID, "ticket_ttl_seconds": 15, "deadline": now.Add(10 * time.Minute)}
	body, _ := json.Marshal(prepare)
	recorder := httptest.NewRecorder()
	server.prepareTakeover(recorder, httptest.NewRequest(http.MethodPost, "/internal/v1/prepare-takeover", bytes.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("prepare status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var prepared struct {
		ProxyTicket     string    `json:"proxy_ticket"`
		TicketExpiresAt time.Time `json:"ticket_expires_at"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &prepared); err != nil || prepared.ProxyTicket == "" {
		t.Fatalf("prepared=%+v err=%v", prepared, err)
	}
	control, _ := json.Marshal(map[string]string{"session_id": "session-http", "request_id": "tak-http", "lease_id": leaseID})
	activate := httptest.NewRecorder()
	server.activateTakeover(activate, httptest.NewRequest(http.MethodPost, "/internal/v1/activate-takeover", bytes.NewReader(control)))
	if activate.Code != http.StatusNoContent {
		t.Fatalf("activate status=%d body=%s", activate.Code, activate.Body.String())
	}
	if _, err := hub.ConsumeTicket(prepared.ProxyTicket, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := hub.SetAdminTransport("session-http", "tak-http", func() {}, func(context.Context, screenstream.Message) error { return nil }); err != nil {
		t.Fatal(err)
	}
	acknowledged := make(chan struct{})
	go func() {
		input := <-hub.AdminInputs("session-http")
		if input.Ack != nil {
			input.Ack <- nil
			close(input.Ack)
		}
		close(acknowledged)
	}()
	revoke := httptest.NewRecorder()
	server.revokeTakeover(revoke, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-takeover", bytes.NewReader(control)))
	if revoke.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", revoke.Code, revoke.Body.String())
	}
	select {
	case <-acknowledged:
	case <-time.After(time.Second):
		t.Fatal("revoke did not wait for release-all acknowledgement")
	}
	var restored map[string]bool
	if err := json.Unmarshal(revoke.Body.Bytes(), &restored); err != nil || !restored["admin_channel_closed"] || !restored["requester_input_restored"] {
		t.Fatalf("restore response=%v err=%v", restored, err)
	}
}

func TestTakeoverHTTP_PrepareRejectsUnknownAndInvalidFields(t *testing.T) {
	server := &HTTPServer{takeoverHub: infrastructure.NewTakeoverInputHub()}
	body := []byte(`{"session_id":"s","request_id":"r","admin_user_id":"a","requester_user_id":"u","protocol":"rdp","mode":"exclusive","lease_id":"lease_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ticket_ttl_seconds":15,"deadline":"2026-12-22T12:00:00Z","actor_id":"forged"}`)
	recorder := httptest.NewRecorder()
	server.prepareTakeover(recorder, httptest.NewRequest(http.MethodPost, "/internal/v1/prepare-takeover", bytes.NewReader(body)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("forged field status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
