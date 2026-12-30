package interfaces

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

// Each clipboard direction the Broker granted rides the one-use ticket on its own field and
// reaches the Listener's metadata (ADR-0096 §1); absent means refused.
func TestEstablishSessionCarriesEachClipboardDirectionToTheSession(t *testing.T) {
	for _, c := range []struct{ to, from bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		s := testHTTPServer(readyGate{}).WithRDP(&engine.RDPCodec{Dial: plainDial, TLSRoots: x509.NewCertPool()})
		w := httptest.NewRecorder()
		body := fmt.Sprintf(`{"actor_id":"requester","account_id":"account-1","session_id":"r1","vault_scope_token":"scope","protocol":"rdp","ttl_seconds":60,"clipboard_to_target":%v,"clipboard_from_target":%v}`, c.to, c.from)
		s.establish(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%+v: status=%d body=%s", c, w.Code, w.Body.String())
		}
		var out establishResponse
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		pending, err := s.pending.Consume(out.ConnectionTicket, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		meta := screenMetadata(pending)
		if meta.ClipboardToTarget != c.to || meta.ClipboardFromTarget != c.from || meta.SessionID != "r1" {
			t.Fatalf("granted %+v, the session has to=%v from=%v", c, meta.ClipboardToTarget, meta.ClipboardFromTarget)
		}
	}
	// Absent fields are refused rights.
	s := testHTTPServer(readyGate{}).WithRDP(&engine.RDPCodec{Dial: plainDial, TLSRoots: x509.NewCertPool()})
	w := httptest.NewRecorder()
	s.establish(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(`{"actor_id":"requester","account_id":"account-1","session_id":"r2","vault_scope_token":"scope","protocol":"rdp","ttl_seconds":60}`)))
	var out establishResponse
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	pending, err := s.pending.Consume(out.ConnectionTicket, time.Now().UTC())
	if err != nil || pending.ClipboardToTarget || pending.ClipboardFromTarget {
		t.Fatalf("absent rights: %+v err=%v", pending, err)
	}
}

// Only RDP has a clipboard channel: a VNC request carrying either right is refused before any
// ticket, as a Broker that got something wrong (ADR-0096).
func TestEstablishSessionRefusesAClipboardRightOutsideRDP(t *testing.T) {
	for _, field := range []string{"clipboard_to_target", "clipboard_from_target"} {
		s := testHTTPServer(readyGate{})
		w := httptest.NewRecorder()
		body := `{"actor_id":"requester","account_id":"account-1","session_id":"v1","vault_scope_token":"scope","protocol":"vnc","ttl_seconds":60,"` + field + `":true}`
		s.establish(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "connection_ticket") {
			t.Fatalf("VNC with %s: status=%d body=%s", field, w.Code, w.Body.String())
		}
	}
}

// Only a session that may paste reads a message as long as a clipboard text; one whose proxy takes an
// operator's password reads the longest encrypted paste (ADR-0133: at 64 bytes, the first paste
// closed the screen); every other keeps the 64 bytes of before (ADR-0096 §6).
func TestScreenReadLimitFollowsTheRightToPaste(t *testing.T) {
	longestPaste := int64(screenstream.PasteInputHeader + screenstream.MaxPasteCiphertext)
	for _, c := range []struct {
		to, from, paste bool
		want            int64
	}{
		{false, false, false, screenstream.MaxInputBytes},
		{false, true, false, screenstream.MaxInputBytes},
		{true, false, false, screenstream.MaxClipboardInputBytes},
		{false, false, true, longestPaste},
		{true, false, true, screenstream.MaxClipboardInputBytes},
	} {
		meta := screenMetadata(infrastructure.PendingScreenSession{ClipboardToTarget: c.to, ClipboardFromTarget: c.from})
		if got := screenReadLimit(meta, c.paste); got != c.want {
			t.Fatalf("to %v from %v paste %v: limit %d, want %d", c.to, c.from, c.paste, got, c.want)
		}
	}
}

// A stopping proxy gives no ticket for a new screen, and one for a session already open (ADR-0241 §17).
func TestEstablishSession_AStoppingProxyRefusesNewSessionsOnly(t *testing.T) {
	s := testHTTPServer(readyGate{})
	if _, err := s.listener.Live.Begin("open", func(error) {}); err != nil {
		t.Fatal(err)
	}
	s.listener.Live.Drain(context.Background(), 0)
	for session, want := range map[string]int{"open": http.StatusOK, "new": http.StatusServiceUnavailable} {
		w := httptest.NewRecorder()
		s.establish(w, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(`{"actor_id":"requester","account_id":"account-1","session_id":"`+session+`","vault_scope_token":"scope","protocol":"vnc","ttl_seconds":60}`)))
		if w.Code != want || want != http.StatusOK && !strings.HasPrefix(w.Body.String(), proxycore.ProxyStoppingBody) {
			t.Errorf("%s: %d %s", session, w.Code, w.Body.String())
		}
	}
}
