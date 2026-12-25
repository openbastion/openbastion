package interfaces_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/interfaces"
)

// newServer is the proxy's control plane as the binary builds it: with the registry of the
// connections it serves (ADR-0018), without which it establishes nothing.
func newServer(pending *infrastructure.PendingSessions) *interfaces.HTTPServer {
	srv := interfaces.NewHTTPServer(pending, "127.0.0.1:2222")
	srv.Live = proxycore.NewLiveSessions()
	return srv
}

func establish(srv *interfaces.HTTPServer) *httptest.ResponseRecorder {
	return establishWith(srv, "")
}

// establishWith adds extra JSON members (each preceded by a comma) to the request.
func establishWith(srv *interfaces.HTTPServer, extra string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	body := `{"session_id":"s1","target_host":"10.0.0.5:22","target_user":"root","protocol":"ssh","vault_scope_token":"scope","ttl_seconds":60` + extra + `}`
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(body)))
	return rec
}

func TestEstablishSession_IssuesATicketWhenRecordingIsAdmitted(t *testing.T) {
	srv := newServer(infrastructure.NewPendingSessions())
	srv.Admit = func(context.Context, string, bool) error { return nil }
	if rec := establish(srv); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ticket_") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

// Refused here, before a ticket exists: the operator learns at `connect`, not
// after opening a connection, and nothing is left registered for the session.
func TestEstablishSession_RefusesWithA503AndNoTicketWhenRecordingIsNotAdmitted(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	srv := newServer(pending)
	srv.Admit = func(context.Context, string, bool) error {
		return fmt.Errorf("%w: dial tcp 10.9.8.7:8087: connection refused", proxycore.ErrRecordingUnavailable)
	}

	rec := establish(srv)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", rec.Code)
	}
	if !strings.HasPrefix(rec.Body.String(), "recording unavailable") {
		t.Fatalf("the Session Broker recognises the refusal by this prefix, got %q", rec.Body.String())
	}
	// The response travels back to the operator: the recorder's address stays in the log.
	if strings.Contains(rec.Body.String(), "10.9.8.7") {
		t.Fatalf("the refusal leaks the recorder's address: %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ticket_") {
		t.Fatalf("a refused session was handed a ticket: %q", rec.Body.String())
	}
	if _, err := pending.Consume("ticket_anything"); !errors.Is(err, infrastructure.ErrInvalidTicket) {
		t.Fatalf("unexpected pending state: %v", err)
	}
}

func TestEstablishSession_WithoutAnAdmitHookKeepsItsOldBehaviour(t *testing.T) {
	srv := newServer(infrastructure.NewPendingSessions())
	if rec := establish(srv); rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
}

// The Broker's break-glass authorisation (ADR-0009) is asked about at the door —
// so a waiver that this proxy would grant does not turn into a refusal — and
// travels with the ticket, so that the SSH side, where the session really
// starts, still knows it.
func TestEstablishSession_CarriesTheBreakGlassRequestToTheAdmissionAndTheTicket(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string
		want  bool
	}{
		{"requested", `,"break_glass":true`, true},
		{"absent means no", ``, false},
		{"explicit no", `,"break_glass":false`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := infrastructure.NewPendingSessions()
			srv := newServer(pending)
			var asked []bool
			srv.Admit = func(_ context.Context, _ string, breakGlass bool) error {
				asked = append(asked, breakGlass)
				return nil
			}
			rec := establishWith(srv, tc.extra)
			if rec.Code != http.StatusOK {
				t.Fatalf("got %d %q", rec.Code, rec.Body.String())
			}
			if len(asked) != 1 || asked[0] != tc.want {
				t.Fatalf("admission was asked with break-glass=%v, want [%v]", asked, tc.want)
			}
			var resp struct {
				ConnectionTicket string `json:"connection_ticket"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			ps, err := pending.Consume(resp.ConnectionTicket)
			if err != nil {
				t.Fatal(err)
			}
			if ps.BreakGlass != tc.want {
				t.Fatalf("the pending session carries break-glass=%v, want %v", ps.BreakGlass, tc.want)
			}
		})
	}
}

func TestEstablishSession_EnforcesAndCarriesBrowserSFTPAccountPolicy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		enabled    bool
		wantStatus int
	}{
		{name: "proxy feature disabled", enabled: false, wantStatus: http.StatusServiceUnavailable},
		{name: "proxy feature enabled", enabled: true, wantStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := infrastructure.NewPendingSessions()
			srv := newServer(pending)
			srv.SSH = &interfaces.SSHServer{WebSFTPEnabled: tc.enabled}
			srv.Admit = func(context.Context, string, bool) error { return nil }
			rec := establishWith(srv, `,"browser_sftp_upload_enabled":true,"browser_sftp_download_enabled":false`)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if !tc.enabled {
				if strings.Contains(rec.Body.String(), "ticket_") {
					t.Fatal("disabled SFTP feature issued a ticket")
				}
				return
			}
			var response struct {
				ConnectionTicket string `json:"connection_ticket"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			ps, err := pending.Consume(response.ConnectionTicket)
			if err != nil {
				t.Fatal(err)
			}
			if !ps.BrowserSFTPUploadEnabled || ps.BrowserSFTPDownloadEnabled {
				t.Fatalf("pending policy=%+v", ps)
			}
		})
	}
}

func TestEstablishSession_BindsSSHActorAndTunnelPolicyToPendingTicket(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	srv := newServer(pending)
	srv.Admit = func(context.Context, string, bool) error { return nil }
	body := `{"session_id":"s-tunnel","target_host":"10.0.0.5:22","target_user":"root","protocol":"ssh","vault_scope_token":"scope","ttl_seconds":60,"actor_id":"operator-17","account_id":"prod-ssh-01","ssh_tunnel_allowed":true,"ssh_tunnel_policy":{"destinations":[{"host":"DB.INTERNAL.","port":5432}]}}`
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("establish: %d %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Ticket string `json:"connection_ticket"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	stored, err := pending.Consume(response.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ActorID != "operator-17" || stored.AccountID != "prod-ssh-01" || !stored.TunnelAllowed || len(stored.TunnelPolicy.Destinations) != 1 || stored.TunnelPolicy.Destinations[0].Host != "db.internal" {
		t.Fatalf("pending ticket metadata = %+v", stored)
	}
}

func TestEstablishSession_RejectsInvalidOrCrossProtocolTunnelMetadata(t *testing.T) {
	cases := []struct {
		name, protocol, extra string
		want                  int
	}{
		{"wildcard", "ssh", `,"actor_id":"operator","account_id":"acc","ssh_tunnel_policy":{"destinations":[{"host":"*","port":22}]}`, http.StatusBadRequest},
		{"port zero", "ssh", `,"actor_id":"operator","account_id":"acc","ssh_tunnel_policy":{"destinations":[{"host":"db.internal","port":0}]}`, http.StatusBadRequest},
		{"RDP with tunnel grant", "rdp", `,"actor_id":"operator","account_id":"acc","ssh_tunnel_allowed":true`, http.StatusConflict},
		{"incomplete identity", "ssh", `,"actor_id":"operator","ssh_tunnel_allowed":true`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(infrastructure.NewPendingSessions())
			body := `{"session_id":"s1","target_host":"10.0.0.5:22","target_user":"root","protocol":"` + tc.protocol + `","vault_scope_token":"scope","ttl_seconds":60` + tc.extra + `}`
			rec := httptest.NewRecorder()
			srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(body)))
			if rec.Code != tc.want {
				t.Fatalf("got %d %s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

type noCommandAudit struct{}

func (noCommandAudit) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return nil
}

// ADR-0228 § 10: the proxy says which policy it enforces, and gives no ticket for one it cannot.
func TestEstablishSession_FreezesTheCommandPolicyAndSaysWhich(t *testing.T) {
	const identity = `,"actor_id":"operator","account_id":"account"`
	const policy = `,"command_policy":{"default":"allow","rules":[{"program":"rm","words":["-"],"outcome":"deny"}]}`
	valid := strings.Replace(policy, `"-"`, `"x"`, 1)
	establish := func(audited bool, extra string) (*httptest.ResponseRecorder, *infrastructure.PendingSession) {
		pending := infrastructure.NewPendingSessions()
		srv := newServer(pending)
		srv.SSH = &interfaces.SSHServer{Pending: pending}
		if audited {
			srv.SSH.CommandAudit = noCommandAudit{}
		}
		rec := establishWith(srv, extra)
		var out struct {
			Ticket string `json:"connection_ticket"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		session, _ := pending.Consume(out.Ticket)
		return rec, session
	}
	rec, session := establish(true, identity+valid)
	if rec.Code != http.StatusOK || session == nil || len(session.CommandPolicy.Rules) != 1 || !session.CommandPolicy.Blocking() {
		t.Fatalf("got %d %q, session %+v", rec.Code, rec.Body, session)
	}
	digest, err := session.CommandPolicy.Digest()
	if err != nil || !strings.Contains(rec.Body.String(), `"command_policy_sha256":"`+digest+`"`) {
		t.Fatalf("the answer does not say the policy: %q", rec.Body)
	}
	if rec, _ := establish(false, identity); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "command_policy_sha256") {
		t.Fatalf("no policy: %d %q", rec.Code, rec.Body)
	}
	for name, tc := range map[string]struct {
		audited bool
		extra   string
		want    int
	}{
		"an invalid rule":         {true, identity + policy, http.StatusBadRequest},
		"an outcome not known":    {true, identity + strings.Replace(valid, "deny", "review", 1), http.StatusBadRequest},
		"nobody to attribute to":  {true, valid, http.StatusBadRequest},
		"no protocol named":       {true, strings.Replace(valid, `,"command`, `,"protocol":"","command`, 1), http.StatusBadRequest},
		"a proxy without auditor": {false, identity + valid, http.StatusServiceUnavailable},
	} {
		if rec, session := establish(tc.audited, tc.extra); rec.Code != tc.want || session != nil {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body)
		}
	}
}
