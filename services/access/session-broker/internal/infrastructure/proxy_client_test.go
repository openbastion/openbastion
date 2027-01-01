package infrastructure_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func establish(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"proxy_endpoint":"127.0.0.1:2222","connection_ticket":"ticket_x"}`))
			return
		}
		http.Error(w, body, status)
	}))
	defer srv.Close()
	_, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSession(context.Background(), "s", "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{})
	return err
}

// The proxy's recording policy refusing a session (ADR-0008) is reported as such;
// every other failure — including a 503 from something else — is not.
func TestProxyClient_RecognisesARecordingRefusal(t *testing.T) {
	if err := establish(t, http.StatusOK, ""); err != nil {
		t.Fatalf("a successful establish returned %v", err)
	}
	if err := establish(t, http.StatusServiceUnavailable, "recording unavailable: the session was not started"); !errors.Is(err, domain.ErrRecordingUnavailable) {
		t.Fatalf("the proxy's recording refusal was not recognised: %v", err)
	}
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"a bare 503 (a load balancer with no backend)": {http.StatusServiceUnavailable, "no healthy upstream"},
		"a 500 that mentions recording":                {http.StatusInternalServerError, "recording unavailable"},
		"a 403":                                        {http.StatusForbidden, "denied"},
	} {
		if err := establish(t, c.status, c.body); err == nil || errors.Is(err, domain.ErrRecordingUnavailable) {
			t.Errorf("%s: got %v, want a plain failure", name, err)
		}
	}
}

// The Broker's authorisation reaches the proxy as `break_glass`, in the request
// body — absent or false means no waiver, so a proxy never has to guess.
func TestProxyClient_SendsTheBreakGlassAuthorisation(t *testing.T) {
	for _, want := range []bool{true, false} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"proxy_endpoint":"127.0.0.1:2222","connection_ticket":"ticket_x"}`))
		}))
		_, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSession(context.Background(), "s", "ssh", "h", "u", "scope", time.Minute, want, domain.ClipboardRights{}, domain.ScreenChoice{})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := got["break_glass"].(bool); !ok || v != want {
			t.Fatalf("break_glass = %v (%v), want %v; body %v", got["break_glass"], ok, want, got)
		}
		if got["protocol"] != "ssh" {
			t.Fatalf("protocol=%v, want ssh", got["protocol"])
		}
	}
}

// Each clipboard direction the Broker granted reaches the proxy on its own
// field (ADR-0096 §4): a proxy that read one for the other would open the
// wrong direction.
func TestProxyClient_SendsEachClipboardDirection(t *testing.T) {
	for _, want := range []domain.ClipboardRights{{}, {ToTarget: true}, {FromTarget: true}, {ToTarget: true, FromTarget: true}} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"proxy_endpoint":"127.0.0.1:3389","connection_ticket":"ticket_x"}`))
		}))
		_, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSession(context.Background(), "s", "rdp", "h", "u", "scope", time.Minute, false, want, domain.ScreenChoice{})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		to, okTo := got["clipboard_to_target"].(bool)
		from, okFrom := got["clipboard_from_target"].(bool)
		if !okTo || !okFrom || to != want.ToTarget || from != want.FromTarget {
			t.Fatalf("rights %+v reached the proxy as to=%v(%v) from=%v(%v)", want, got["clipboard_to_target"], okTo, got["clipboard_from_target"], okFrom)
		}
	}
}

func TestProxyClient_InjectVaultSecretSendsOnlyTheOneUseScope(t *testing.T) {
	var got map[string]any
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control=%q", r.Header.Get("Cache-Control"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
	if err := client.InjectVaultSecret(context.Background(), "session-1", "account-1", "opaque-scope"); err != nil {
		t.Fatal(err)
	}
	if path != "/internal/v1/inject-vault-secret" {
		t.Fatalf("path=%q", path)
	}
	if got["session_id"] != "session-1" || got["account_id"] != "account-1" || got["vault_scope_token"] != "opaque-scope" {
		t.Fatalf("request=%v", got)
	}
	if _, exists := got["secret"]; exists {
		t.Fatal("proxy request contains secret material")
	}
}

// ADR-0133: the Broker's grant of one operator paste carries the token and its lifetime, no text.
func TestProxyClient_AuthorizePasteSendsOnlyTheToken(t *testing.T) {
	var got map[string]any
	var path string
	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control=%q", r.Header.Get("Cache-Control"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
	if err := client.AuthorizePaste(context.Background(), "session-1", "account-1", "ab12", time.Minute); err != nil {
		t.Fatal(err)
	}
	if path != "/internal/v1/authorize-paste" || got["session_id"] != "session-1" || got["account_id"] != "account-1" ||
		got["paste_token"] != "ab12" || got["ttl_seconds"] != float64(60) || len(got) != 4 {
		t.Fatalf("path=%q request=%v", path, got)
	}
	status = http.StatusNotFound
	if err := client.AuthorizePaste(context.Background(), "session-1", "account-1", "ab12", time.Minute); err == nil {
		t.Fatal("a refused grant taken for a success")
	}
}

func TestProxyClient_SendsBrowserSFTPAccountDirections(t *testing.T) {
	want := domain.BrowserSFTPPolicy{UploadEnabled: true, DownloadEnabled: false}
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"proxy_endpoint":"127.0.0.1:2222","connection_ticket":"ticket_x"}`))
	}))
	defer srv.Close()
	_, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSessionWithBrowserSFTPPolicy(context.Background(), "s", "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, want)
	if err != nil {
		t.Fatal(err)
	}
	if got["browser_sftp_upload_enabled"] != true || got["browser_sftp_download_enabled"] != false {
		t.Fatalf("account policy was not propagated: %v", got)
	}
}

func TestProxyClient_SendsSSHTunnelCapabilityAndExactAccountPolicy(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control=%q", r.Header.Get("Cache-Control"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"proxy_endpoint":"ssh-proxy:2222","connection_ticket":"ticket_x"}`))
	}))
	defer srv.Close()
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "DB.INTERNAL.", Port: 5432}}}
	endpoint, ticket, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSessionWithSSHTunnelPolicy(context.Background(), "session-1", "ssh", "target:22", "root", "opaque-scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{UploadEnabled: true}, "operator-1", "account-1", true, policy, cmdpolicy.Policy{}, "")
	if err != nil || endpoint != "ssh-proxy:2222" || ticket != "ticket_x" {
		t.Fatalf("endpoint=%q ticket=%q err=%v", endpoint, ticket, err)
	}
	if got["actor_id"] != "operator-1" || got["account_id"] != "account-1" || got["ssh_tunnel_allowed"] != true || got["browser_sftp_upload_enabled"] != true {
		t.Fatalf("session identity or capability was not propagated: %v", got)
	}
	tunnelPolicy, ok := got["ssh_tunnel_policy"].(map[string]any)
	destinations, _ := tunnelPolicy["destinations"].([]any)
	if !ok || len(destinations) != 1 || destinations[0].(map[string]any)["host"] != "db.internal" {
		t.Fatalf("tunnel policy = %v", got["ssh_tunnel_policy"])
	}
	if _, exists := got["password"]; exists {
		t.Fatal("proxy request contains credential material")
	}
}

// ADR-0228: a proxy that does not say it applies the command policy opens nothing.
func TestProxyClient_TheCommandPolicyIsAcknowledgedOrTheSessionDoesNotOpen(t *testing.T) {
	policy := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "systemctl  stop", Outcome: cmdpolicy.Deny}}}
	digest, _ := policy.Digest()
	other, _ := cmdpolicy.Policy{Otherwise: cmdpolicy.Deny}.Digest()
	inert := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "ls", Outcome: cmdpolicy.Allow}}}
	for _, tc := range []struct {
		name     string
		policy   cmdpolicy.Policy
		answer   string
		sent, ok bool
	}{
		{"applied", policy, digest, true, true},
		{"an earlier proxy", policy, "", true, false},
		{"another policy", policy, other, true, false},
		{"no policy, any proxy", cmdpolicy.Policy{}, "", false, true},
		{"a policy that changes nothing, any proxy", inert, "", false, true},
	} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = nil
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = fmt.Fprintf(w, `{"proxy_endpoint":"p:2222","connection_ticket":"t","command_policy_sha256":%q}`, tc.answer)
		}))
		_, ticket, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishSessionWithSSHTunnelPolicy(context.Background(), "s", "ssh", "h:22", "root", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, "operator", "account", false, sshtunnel.Policy{}, tc.policy, "")
		srv.Close()
		if (err == nil) != tc.ok || (ticket != "") != tc.ok {
			t.Errorf("%s: ticket %q, %v", tc.name, ticket, err)
		}
		raw, _ := json.Marshal(got["command_policy"])
		if want := `{"otherwise":"allow","rules":[{"command":"systemctl stop","outcome":"deny"}]}`; tc.sent && string(raw) != want || !tc.sent && string(raw) != "null" {
			t.Errorf("%s: the proxy got %s", tc.name, raw)
		}
	}
	if _, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: "http://127.0.0.1:1"}).EstablishSessionWithSSHTunnelPolicy(context.Background(), "s", "ssh", "h:22", "root", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, "operator", "account", false, sshtunnel.Policy{}, cmdpolicy.Policy{Otherwise: "later"}, ""); !errors.Is(err, cmdpolicy.ErrInvalidPolicy) {
		t.Errorf("an invalid policy: %v", err)
	}
}

func TestProxyClient_RejectsMalformedSSHTunnelMetadataBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		actorID, accountID, protocol string
		policy                       sshtunnel.Policy
	}{
		{actorID: "operator", accountID: "account", protocol: "rdp"},
		{actorID: "operator", accountID: "account", protocol: "ssh", policy: sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "*", Port: 22}}}},
		{actorID: "operator", accountID: "", protocol: "ssh"},
	} {
		_, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: "http://127.0.0.1:1"}).EstablishSessionWithSSHTunnelPolicy(context.Background(), "s", tc.protocol, "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, tc.actorID, tc.accountID, true, tc.policy, cmdpolicy.Policy{}, "")
		if err == nil {
			t.Fatalf("invalid metadata accepted: %+v", tc)
		}
	}
}

func TestProxyClient_EstablishAndRevokeShadowAttachmentUseDedicatedRoutes(t *testing.T) {
	expires := time.Date(2026, 12, 15, 12, 0, 30, 0, time.UTC)
	leaseID := "lease_" + strings.Repeat("a", 64)
	observationDeadline := time.Now().Add(20 * time.Minute).UTC()
	var established, revoked, renewed map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/internal/v1/establish-shadow":
			established = body
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"proxy_ticket": "shadow_proxy_only", "expires_at": expires})
		case "/internal/v1/revoke-shadow":
			revoked = body
			w.WriteHeader(http.StatusOK)
		case "/internal/v1/renew-shadow":
			renewed = body
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"lease_expires_at": time.Now().Add(15 * time.Second).UTC()})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
	if client.ScreenEndpoint() == "" {
		t.Fatal("screen endpoint was not derived from configured proxy URL")
	}
	ticket, gotExpiry, err := client.EstablishShadowAttachment(context.Background(), "session-1", "shd_0123456789abcdef0123456789abcdef", leaseID, 30*time.Second, 15*time.Second, observationDeadline)
	if err != nil || ticket != "shadow_proxy_only" || !gotExpiry.Equal(expires) {
		t.Fatalf("ticket=%q expiry=%v err=%v", ticket, gotExpiry, err)
	}
	if established["session_id"] != "session-1" || established["request_id"] != "shd_0123456789abcdef0123456789abcdef" || established["ttl_seconds"] != float64(30) || established["lease_id"] != leaseID || established["lease_ttl_seconds"] != float64(15) {
		t.Fatalf("establish body: %#v", established)
	}
	if err := client.RevokeShadowAttachment(context.Background(), "session-1", "shd_0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if revoked["session_id"] != "session-1" || revoked["request_id"] != "shd_0123456789abcdef0123456789abcdef" {
		t.Fatalf("revoke body: %#v", revoked)
	}
	if err := client.RenewShadowAttachment(context.Background(), "session-1", "shd_0123456789abcdef0123456789abcdef", leaseID, 15*time.Second, observationDeadline); err != nil {
		t.Fatal(err)
	}
	if renewed["lease_id"] != leaseID || renewed["observation_expires_at"] == nil {
		t.Fatalf("renew body: %#v", renewed)
	}
}

func TestProxyClient_EstablishShadowRejectsInvalidTTLAndMalformedCapability(t *testing.T) {
	if _, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: "http://127.0.0.1:1"}).EstablishShadowAttachment(context.Background(), "s", "r", "lease_"+strings.Repeat("a", 64), 0, 15*time.Second, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("zero TTL accepted")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"proxy_ticket":"","expires_at":"0001-01-01T00:00:00Z"}`))
	}))
	defer srv.Close()
	if _, _, err := (&infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}).EstablishShadowAttachment(context.Background(), "s", "r", "lease_"+strings.Repeat("a", 64), time.Second, 15*time.Second, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("malformed capability accepted")
	}
}

func TestProxyClient_TakeoverUsesPreparedOneShotTicketAndConfirmedRevoke(t *testing.T) {
	deadline := time.Now().Add(10 * time.Minute).UTC()
	expires := time.Now().Add(15 * time.Second).UTC()
	leaseID := "lease_" + strings.Repeat("a", 64)
	var prepared, activated, revoked map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/internal/v1/prepare-takeover":
			prepared = body
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"proxy_ticket": "opaque-admin-ticket", "ticket_expires_at": expires})
		case "/internal/v1/activate-takeover":
			activated = body
			w.WriteHeader(http.StatusNoContent)
		case "/internal/v1/revoke-takeover":
			revoked = body
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]bool{"admin_channel_closed": true, "requester_input_restored": true})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
	ticket, endpoint, gotExpiry, err := client.PrepareTakeover(context.Background(), "rdp", "session-1", "tak-1", "admin-1", "requester-1", "exclusive", leaseID, 15*time.Second, deadline)
	if err != nil || ticket != "opaque-admin-ticket" || endpoint != strings.TrimPrefix(srv.URL, "http://") || !gotExpiry.Equal(expires) {
		t.Fatalf("ticket=%q endpoint=%q expiry=%v err=%v", ticket, endpoint, gotExpiry, err)
	}
	if prepared["session_id"] != "session-1" || prepared["admin_user_id"] != "admin-1" || prepared["requester_user_id"] != "requester-1" || prepared["mode"] != "exclusive" || prepared["lease_id"] != leaseID {
		t.Fatalf("prepare body=%#v", prepared)
	}
	if err := client.ActivateTakeover(context.Background(), "session-1", "tak-1", leaseID); err != nil {
		t.Fatal(err)
	}
	if activated["session_id"] != "session-1" || activated["request_id"] != "tak-1" || activated["lease_id"] != leaseID {
		t.Fatalf("activate body=%#v", activated)
	}
	confirmed, err := client.RevokeTakeover(context.Background(), "rdp", "session-1", "tak-1", leaseID)
	if err != nil || !confirmed {
		t.Fatalf("confirmed=%v err=%v", confirmed, err)
	}
	if revoked["session_id"] != "session-1" || revoked["request_id"] != "tak-1" || revoked["lease_id"] != leaseID {
		t.Fatalf("revoke body=%#v", revoked)
	}
}

// ADR-0226: the proxy's refusal for an account without a stored secret is not an outage.
func TestProxyClient_InjectVaultSecretNamesAnAccountWithoutAStoredSecret(t *testing.T) {
	body := `{"status":"no_stored_secret"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
	if err := client.InjectVaultSecret(context.Background(), "s", "a", "scope"); !errors.Is(err, domain.ErrNoStoredSecret) {
		t.Fatalf("%v", err)
	}
	body = `{"status":"other"}`
	if err := client.InjectVaultSecret(context.Background(), "s", "a", "scope"); err == nil || errors.Is(err, domain.ErrNoStoredSecret) {
		t.Fatalf("%v", err)
	}
}
