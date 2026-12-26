package integration_test

// A change of access is told to the Session Broker, which asks at once (ADR-0223 §4), on real
// processes and over mutual TLS: Audit, Authorization, Authentication (with a provider), the Vault and
// two Session Brokers, each on PostgreSQL. The interval of the sweep is a minute, the default: what is
// cut in seconds is cut by the event.

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestSessionReevaluation_AChangeOfAccessIsToldToTheBroker_OverMutualTLS(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := repoRoot(t)
	p := newTestPKI(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-223c")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-223c")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-223c")
	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-223c")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-223c")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-223c")

	const (
		auditURL   = "https://127.0.0.1:20331"
		authzURL   = "https://127.0.0.1:20332"
		authnURL   = "https://127.0.0.1:20333"
		vaultURL   = "https://127.0.0.1:20334"
		brokerAURL = "https://127.0.0.1:20335"
		brokerBURL = "https://127.0.0.1:20336"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adminRole, vaultRole, dba, ops := "adm"+run, "vlt"+run, "dba"+run, "ops"+run

	// The proxy confirms every revocation; what a real one does with it has its own test.
	cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.SSHProxy), pki.KeyFile(p.dir, mtls.SSHProxy))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tickets_revoked":0,"connections_cut":1}`))
	}))
	proxy.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	proxy.StartTLS()
	t.Cleanup(proxy.Close)

	idp := startTestIdP(t, "openbastion-it", "client-secret-it-0123456789")
	roleMap := filepath.Join(t.TempDir(), "roles.json")
	if err := os.WriteFile(roleMap, []byte(`{"dbas": ["`+dba+`"], "ops": ["`+ops+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	forgetIssuerBindings(t, db, "")
	t.Cleanup(func() { forgetIssuerBindings(t, db, "") })
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })

	startMTLSService(t, root, auditBin, "20331", p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t),
		"AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, authzBin, "20332", p, mtls.Authorization, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerAURL, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, authnBin, "20333", p, mtls.Authentication, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerBURL, "AUDIT_URL="+auditURL,
		"TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "OIDC_ISSUER="+idp.srv.URL, "OIDC_CLIENT_ID=openbastion-it",
		"OIDC_CLIENT_SECRET=client-secret-it-0123456789", "OIDC_REDIRECT_URL=http://127.0.0.1:5173/oidc/callback", "OIDC_ROLE_MAP_FILE="+roleMap)
	startMTLSService(t, root, vaultBin, "20334", p, mtls.PasswordVault, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerBURL,
		"KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	brokerEnv := []string{"DATABASE_URL=" + dsn, "AUTHORIZATION_URL=" + authzURL, "AUTHENTICATION_URL=" + authnURL, "VAULT_URL=" + vaultURL,
		"AUDIT_URL=" + auditURL, "SSH_PROXY_URL=" + proxy.URL}
	brokerA := startMTLSService(t, root, brokerBin, "20335", p, mtls.SessionBroker, brokerEnv...)
	if _, err := db.Exec(emptySessions); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(emptySessions) })
	brokerB := startMTLSService(t, root, brokerBin, "20336", p, mtls.SessionBroker, brokerEnv...)
	gateway := startService(t, root, gatewayBin, "20337", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerAURL, "CLIENT_LOGIN_BURST=100")...)

	asGateway := p.clientAs(t, mtls.APIGateway)
	policy := func(role, resource, effect string) {
		t.Helper()
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies", map[string]any{"name": "it", "role": role,
			"resourcePattern": resource, "actionPattern": "*", "effect": effect, "createdBy": "it", "actorRoles": []string{adminRole}}); status != http.StatusCreated {
			t.Fatalf("policy: %d %s", status, raw)
		}
	}
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, adminRole); err != nil {
		t.Fatal(err)
	}
	policy(vaultRole, "vault:account-admin:*", "allow")
	account := func(name string) string {
		t.Helper()
		id := "acc_" + name + run
		if status, raw := mustCall(t, asGateway, http.MethodPost, vaultURL+"/vault/v1/onboard-account", map[string]any{"id": id, "name": id, "username": "root",
			"targetHost": "10.0.0.9:22", "protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("s"), "actorRoles": []string{vaultRole},
			"hostKey": targetHostKey}); status != http.StatusCreated {
			t.Fatalf("onboard: %d %s", status, raw)
		}
		policy(dba, "vault:account:"+id, "allow")
		return id
	}
	login := func(subject, group string) (userID string) {
		t.Helper()
		idp.as(subject, group)
		if status, body, _, _ := federatedLogin(t, gateway.baseURL); status != http.StatusOK {
			t.Fatalf("login: %d %s", status, body)
		}
		if err := db.QueryRow(`SELECT id FROM users WHERE external_subject = $1`, subject).Scan(&userID); err != nil {
			t.Fatal(err)
		}
		return userID
	}
	open := func(userID, accountID string) string {
		t.Helper()
		status, raw := mustCall(t, asGateway, http.MethodPost, brokerAURL+"/sessions", map[string]any{"requestedBy": userID, "actorRoles": []string{dba},
			"targetAccountId": accountID, "protocol": "ssh", "justification": "j", "durationMinutes": 30})
		if status != http.StatusCreated {
			t.Fatalf("session: %d %s", status, raw)
		}
		return jsonField(t, raw, "id")
	}
	status := func(id string) (s string) {
		t.Helper()
		if err := db.QueryRow(`SELECT status FROM sessions WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	alice, bob := "alice"+run, "bob"+run
	aliceID, bobID := login(alice, "dbas"), login(bob, "dbas")
	denied, disabled, kept, missed, taken := account("denied"), account("disabled"), account("kept"), account("missed"), account("taken")
	onDenied, ofAlice, onDisabled, onKept, onMissed, onTaken := open(bobID, denied), open(aliceID, kept), open(bobID, disabled), open(bobID, kept), open(bobID, missed), open(bobID, taken)
	everyone := []string{onDenied, ofAlice, onDisabled, onKept, onMissed, onTaken}
	rested := func(n int) {
		t.Helper()
		waitUntil(t, 20*time.Second, "the open sessions asked about, and none due", func() bool {
			return count(`SELECT count(*) FROM session_reevaluations r JOIN sessions s ON s.id = r.session_id
				WHERE s.status = 'active' AND r.due_at > now() + interval '20 seconds' AND r.change_ref = ''`) == n
		})
	}
	rested(6)

	report := func(caller, kind, subject, id string) int {
		t.Helper()
		status, _ := mustCall(t, p.clientAs(t, caller), http.MethodPost, brokerBURL+"/internal/v1/reevaluate-sessions",
			map[string]string{"kind": kind, "subject": subject, "causeEventId": id})
		return status
	}
	t.Run("a service reports its own kind of change only", func(t *testing.T) {
		own := map[string]string{mtls.Authorization: "policy", mtls.Authentication: "user", mtls.PasswordVault: "account"}
		for _, caller := range []string{mtls.Authorization, mtls.Authentication, mtls.PasswordVault, mtls.APIGateway, mtls.SSHProxy, mtls.AdminCLI} {
			for _, kind := range []string{"policy", "user", "account"} {
				if own[caller] == kind {
					continue
				}
				if got := report(caller, kind, bobID, "forged"); got != http.StatusForbidden {
					t.Errorf("%s reporting a %s: %d, want 403", caller, kind, got)
				}
			}
		}
		if n := count(`SELECT count(*) FROM session_reevaluation_requests WHERE cause_event_id = 'forged'`); n != 0 {
			t.Errorf("%d refused changes recorded", n)
		}
	})

	t.Run("a false change is asked about and cuts nothing, and the same again is not asked about", func(t *testing.T) {
		dates := func() (s string) {
			t.Helper()
			if err := db.QueryRow(`SELECT string_agg(due_at::text, ' ' ORDER BY session_id) FROM session_reevaluations`).Scan(&s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		before := dates()
		for _, c := range [][3]string{{mtls.Authorization, "policy", "p"}, {mtls.Authentication, "user", bobID}, {mtls.PasswordVault, "account", kept}} {
			if got := report(c[0], c[1], c[2], "lie"); got != http.StatusAccepted {
				t.Fatalf("%v: %d, want 202", c, got)
			}
		}
		waitUntil(t, 10*time.Second, "the questions asked again", func() bool { return dates() != before })
		rested(6)
		for _, id := range everyone {
			if s := status(id); s != "active" {
				t.Fatalf("a session still permitted is %s", s)
			}
		}
		before = dates()
		if got := report(mtls.Authorization, "policy", "p", "lie"); got != http.StatusAccepted {
			t.Fatalf("again: %d", got)
		}
		time.Sleep(2 * time.Second)
		if dates() != before {
			t.Fatal("a change repeated was asked about again")
		}
	})

	// cut waits for the end of a session, and checks what the audit says of it.
	cut := func(id, kind, subject, cause string, since time.Time) {
		t.Helper()
		waitUntil(t, 10*time.Second, "the cut of a session after a change of "+kind, func() bool { return status(id) == "terminated" })
		t.Logf("%s: cut %s after the change", kind, time.Since(since).Round(100*time.Millisecond))
		const events = `FROM audit_events WHERE action = 'session.terminate' AND resource_id = $1`
		waitUntil(t, 10*time.Second, "the event of the cut", func() bool { return count(`SELECT count(*) `+events, id) > 0 })
		var actor sql.NullString
		var raw []byte
		if err := db.QueryRow(`SELECT actor_id, details `+events, id).Scan(&actor, &raw); err != nil {
			t.Fatal(err)
		}
		var d map[string]string
		_ = json.Unmarshal(raw, &d)
		if actor.String != "" || d["reason"] != "access_revoked" || d["cause"] != cause || !strings.HasPrefix(d["cause_event_id"], "chg_") {
			t.Fatalf("the event of the cut: %q %v", actor.String, d)
		}
		if n := count(`SELECT count(*) FROM session_reevaluation_requests WHERE kind = $1 AND cause_event_id = $2 AND ($3 = '' OR subject = $3)`, kind, d["cause_event_id"], subject); n != 1 {
			t.Fatalf("the event names %q, which the Broker has not from this change", d["cause_event_id"])
		}
	}

	t.Run("a policy", func(t *testing.T) {
		policy(dba, "vault:account:"+denied, "deny")
		cut(onDenied, "policy", "", "policy", time.Now())
	})
	t.Run("an allow withdrawn", func(t *testing.T) { // ADR-0231
		var id string
		if err := db.QueryRow(`SELECT id FROM policies WHERE role = $1 AND resource_pattern = $2`, dba, "vault:account:"+taken).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies/"+id+"/withdraw", map[string]any{
			"actorId": "it", "actorRoles": []string{adminRole}, "reason": "no longer their job"}); status != http.StatusOK {
			t.Fatalf("withdraw: %d %s", status, raw)
		}
		cut(onTaken, "policy", id, "policy", time.Now())
	})
	t.Run("a role lost at the provider", func(t *testing.T) {
		login(alice, "ops")
		cut(ofAlice, "user", aliceID, "policy", time.Now())
	})
	t.Run("an account disabled", func(t *testing.T) {
		if status, raw := mustCall(t, asGateway, http.MethodDelete, vaultURL+"/vault/v1/accounts/"+disabled+"?actorRoles="+vaultRole, nil); status/100 != 2 {
			t.Fatalf("disable: %d %s", status, raw)
		}
		cut(onDisabled, "account", disabled, "account_disabled", time.Now())
	})
	t.Run("a change made while no Broker is there is told when one is back", func(t *testing.T) {
		rested(2)
		for _, b := range []*mtlsProc{brokerA, brokerB} {
			_ = b.cmd.Process.Kill()
			_ = b.cmd.Wait()
		}
		policy(dba, "vault:account:"+missed, "deny")
		time.Sleep(2 * time.Second)
		if n := count(`SELECT count(*) FROM authorization_access_changes`); n != 1 {
			t.Fatalf("%d events waiting, want one", n)
		}
		startMTLSService(t, root, brokerBin, "20335", p, mtls.SessionBroker, brokerEnv...)
		cut(onMissed, "policy", "", "policy", time.Now())
	})
	if s := status(onKept); s != "active" {
		t.Fatalf("the session nobody touched is %s", s)
	}
	for _, id := range everyone {
		want := 1
		if id == onKept {
			want = 0
		}
		if n := count(`SELECT count(*) FROM audit_events WHERE action = 'session.terminate' AND resource_id = $1`, id); n != want {
			t.Errorf("%d ends of %s in the audit of two Brokers, want %d", n, id, want)
		}
	}
	for _, table := range []string{"authorization_access_changes", "authentication_access_changes", "password_vault_access_changes"} {
		waitUntil(t, 10*time.Second, table+" empty", func() bool { return count(`SELECT count(*) FROM `+table) == 0 })
	}
}
