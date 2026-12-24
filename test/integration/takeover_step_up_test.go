package integration_test

// The second factor of a takeover (ADR-0206 §2), on real processes over mutual TLS and PostgreSQL,
// through the public API. No screen is opened: the request stops where the holder has to consent.

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestTakeover_IsAskedBehindItsOwnSecondFactor_OverMutualTLS(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root, p := repoRoot(t), newTestPKI(t)
	const (
		auditURL  = "https://127.0.0.1:20371"
		authzURL  = "https://127.0.0.1:20372"
		authnURL  = "https://127.0.0.1:20373"
		vaultURL  = "https://127.0.0.1:20374"
		brokerURL = "https://127.0.0.1:20375"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	policies, vaultRole, holderRole, adminRole := "pol"+run, "vlt"+run, "use"+run, "adm"+run
	holder, admin, accountID := "holder"+run, "admin"+run, "acc_206"+run

	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-206") }
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	startMTLSService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20371", p, mtls.AuditService,
		"DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20372", p, mtls.Authorization, "DATABASE_URL="+dsn, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20373", p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1",
		"MFA_REQUIRED_ROLES="+adminRole, "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))
	startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20374", p, mtls.PasswordVault,
		"DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20375", p, mtls.SessionBroker,
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL, "AUTHENTICATION_URL="+authnURL, "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL,
		"OPENBASTION_ENV=test", "SESSION_TAKEOVER_ENABLED=true")
	if _, err := db.Exec(emptySessions); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(emptySessions) })
	gateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20376", p.env(mtls.APIGateway,
		"AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerURL, "VAULT_URL="+vaultURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL,
		"CLIENT_LOGIN_BURST=100", "SESSION_ACTION_BURST=100")...)

	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, policies); err != nil {
		t.Fatal(err)
	}
	asGateway, cli := p.clientAs(t, mtls.APIGateway), p.clientAs(t, mtls.AdminCLI)
	for _, rule := range [][3]string{
		{vaultRole, "vault:account-admin:*", "*"},
		{holderRole, "vault:account:" + accountID, "*"},
		{adminRole, "session-takeover:account:" + accountID, "session:takeover"},
		{adminRole, "session-observe:account:" + accountID, "session:observe"},
	} {
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies", map[string]any{"name": "it", "role": rule[0],
			"resourcePattern": rule[1], "actionPattern": rule[2], "effect": "allow", "createdBy": "it", "actorRoles": []string{policies}}); status != http.StatusCreated {
			t.Fatalf("policy %v: %d %s", rule, status, raw)
		}
	}
	if status, raw := mustCall(t, asGateway, http.MethodPost, vaultURL+"/vault/v1/onboard-account", map[string]any{"id": accountID, "name": accountID, "username": "root",
		"targetHost": "10.0.0.9:5900", "protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte("s"), "actorRoles": []string{vaultRole}}); status != http.StatusCreated {
		t.Fatalf("onboard: %d %s", status, raw)
	}
	mtlsCreateUser(t, cli, authnURL, holder, "holder-pass-long", []string{holderRole, vaultRole})
	mtlsCreateUser(t, cli, authnURL, admin, "admin-pass-long", []string{adminRole})
	holderToken, status := gatewayLogin(t, gateway.baseURL, holder, "holder-pass-long")
	if status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	adminToken, secret, step := mfaStepUpToken(t, gateway.baseURL, authnURL, cli, admin, "admin-pass-long")

	api := screenAPI{t: t, url: gateway.baseURL}
	if status, raw := api.call(holderToken, http.MethodPut, "/vault/accounts/"+accountID+"/shadow-policy",
		map[string]any{"enabled": true, "consentRequired": true, "defaultDurationMinutes": 5, "takeoverMaxMinutes": 5}); status != http.StatusOK {
		t.Fatalf("policy of the account: %d %s", status, raw)
	}
	pin := sha256.Sum256([]byte("a target nobody connects to"))
	if status, raw := api.call(holderToken, http.MethodPut, "/vault/accounts/"+accountID+"/tls-pin",
		map[string]any{"tlsCertificateSha256": hex.EncodeToString(pin[:]), "targetDomain": "target.test"}); status != http.StatusOK {
		t.Fatalf("pin: %d %s", status, raw)
	}
	open := func() string {
		t.Helper()
		status, raw := api.call(holderToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": accountID, "protocol": "vnc", "justification": "takeover", "durationMinutes": 10})
		if status != http.StatusCreated {
			t.Fatalf("session: %d %s", status, raw)
		}
		return jsonField(t, raw, "id")
	}
	first, second := open(), open()
	challenge := func(session, route string) string {
		t.Helper()
		status, raw := api.call(adminToken, http.MethodPost, "/sessions/"+session+"/"+route, nil)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", route, status, raw)
		}
		return jsonField(t, raw, "challenge")
	}
	ask := func(session, challenge, code string) (int, string) {
		t.Helper()
		return api.call(adminToken, http.MethodPost, "/sessions/"+session+"/takeover-requests", map[string]any{"mode": "shared", "justification": "helping the holder",
			"ticketReference": "INC-206", "durationMinutes": 5, "mfaProof": map[string]any{"challenge": challenge, "factor": "totp", "totp_code": code}})
	}
	nextCode := func() string {
		t.Helper()
		step++
		waitForTOTPStep(t, step-1) // a code is accepted one step early
		return totpCode(t, secret, time.Unix(step*30+1, 0))
	}
	requests := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM session_takeover_requests`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	code := nextCode()
	// A proof given to observe, or for another session, takes no control: the code is not spent.
	for what, c := range map[string]string{"to observe": challenge(first, "shadow-step-up"), "for another session": challenge(second, "takeover-step-up")} {
		if status, raw := ask(first, c, code); status != http.StatusForbidden || requests() != 0 {
			t.Fatalf("a proof %s, want 403 and no request: %d %s", what, status, raw)
		}
	}
	// A wrong code is the administrator's to type again, not a service that is down.
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	if status, raw := ask(first, challenge(first, "takeover-step-up"), wrong); status != http.StatusForbidden || !strings.Contains(raw, "the second factor was refused") || requests() != 0 {
		t.Fatalf("a wrong code: %d %s", status, raw)
	}
	if status, raw := api.call(adminToken, http.MethodPost, "/sessions/"+first+"/shadow-requests", map[string]any{"justification": "helping the holder", "ticketReference": "INC-206",
		"mfaProof": map[string]any{"challenge": challenge(first, "shadow-step-up"), "factor": "totp", "totp_code": wrong}}); status != http.StatusForbidden || !strings.Contains(raw, "the second factor was refused") {
		t.Fatalf("a wrong code to observe: %d %s", status, raw)
	}
	// ADR-0206: the account allows 5 minutes. A longer request is refused before the proof is spent.
	if status, raw := api.call(adminToken, http.MethodPost, "/sessions/"+first+"/takeover-step-up", nil); status != http.StatusOK || !strings.Contains(string(raw), `"max_duration_minutes":5`) {
		t.Fatalf("the step-up does not say the account's maximum: %d %s", status, raw)
	}
	proof := challenge(first, "takeover-step-up")
	if status, raw := api.call(adminToken, http.MethodPost, "/sessions/"+first+"/takeover-requests", map[string]any{"mode": "shared", "justification": "helping the holder",
		"ticketReference": "INC-206", "durationMinutes": 6, "mfaProof": map[string]any{"challenge": proof, "factor": "totp", "totp_code": code}}); status != http.StatusBadRequest || requests() != 0 {
		t.Fatalf("a takeover longer than the account allows: %d %s", status, raw)
	}
	status, raw := ask(first, proof, code)
	if status != http.StatusCreated {
		t.Fatalf("takeover request: %d %s", status, raw)
	}
	var made map[string]any
	if err := json.Unmarshal([]byte(raw), &made); err != nil || made["status"] != "pending_consent" || made["sessionId"] != first {
		t.Fatalf("the request: %s", raw)
	}
	// The proof serves once, even with a new code.
	if status, raw := ask(first, proof, nextCode()); status == http.StatusCreated || requests() != 1 {
		t.Fatalf("a proof served twice: %d %s", status, strings.TrimSpace(raw))
	}
}
