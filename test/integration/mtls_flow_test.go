// This file proves ADR-0010 on real processes: the whole product, with every
// call between services mutually authenticated, and what each kind of attacker
// gets on that network.
//
// Nine services run under INTERNAL_TLS=required, each with a certificate
// minted for the test (helpers: mtls_helpers_test.go). The journey is the one
// the other flows prove over plain HTTP — a user logs in, asks for a session,
// connects over SSH, runs commands, an auditor reads the recording — and here
// the only door the test uses is the Gateway's public one, after the users have
// been created by an operator holding the admin-cli certificate.
//
// Then the same network is attacked, with identities of every kind: no
// certificate, a certificate from another authority, an expired one, one from
// another trust domain, and — the interesting case — a perfectly valid
// certificate of the *wrong service*. That last attacker is a compromised
// service, and the point of ADR-0010 is that what it can do is its caller
// rules, not "anything the network allows".
package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestMTLS_TheWholeProductOverMutualTLS_AndItsAttackers_AcrossNineRealProcesses(t *testing.T) {
	root := repoRoot(t)
	p := newTestPKI(t)

	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-mtls")
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-mtls")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-mtls")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-mtls")
	workflowBin := buildBinary(t, root, "./services/access/workflow-service/cmd/workflow-service", "workflow-service-mtls")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-mtls")
	sshProxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-mtls")
	recorderBin := buildBinary(t, root, "./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder-mtls")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-mtls")

	const (
		vaultURL    = "https://127.0.0.1:18801"
		auditURL    = "https://127.0.0.1:18802"
		authzURL    = "https://127.0.0.1:18803"
		brokerURL   = "https://127.0.0.1:18804"
		proxyURL    = "https://127.0.0.1:18805"
		authnURL    = "https://127.0.0.1:18807"
		workflowURL = "https://127.0.0.1:18811"
		recorderURL = "https://127.0.0.1:18809"
		gatewayURL  = "http://127.0.0.1:18808" // the public listener: users, bearer tokens, TLS ends at the edge
	)

	startMTLSService(t, root, vaultBin, "18801", p, mtls.PasswordVault, "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, auditBin, "18802", p, mtls.AuditService)
	startMTLSService(t, root, authzBin, "18803", p, mtls.Authorization, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	// Logins are written to the real Audit Service, under the authentication certificate (ADR-0064).
	startMTLSService(t, root, authnBin, "18807", p, mtls.Authentication, "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditURL)
	startMTLSService(t, root, workflowBin, "18811", p, mtls.WorkflowService,
		"AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, recorderBin, "18809", p, mtls.CommandRecorder, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	sshProxyProc := startMTLSService(t, root, sshProxyBin, "18805", p, mtls.SSHProxy,
		"SSH_PORT=18806",
		"VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "RECORDER_URL="+recorderURL,
		"RECORDING_POLICY=required",
		// No PROXY_SERVICE_ID: under mutual TLS the proxy's identity is its certificate's.
	)
	brokerProc := startMTLSService(t, root, brokerBin, "18804", p, mtls.SessionBroker,
		"AUTHORIZATION_URL="+authzURL, "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL,
		"SSH_PROXY_URL="+proxyURL, "WORKFLOW_SERVICE_URL="+workflowURL, "AUTHENTICATION_URL="+authnURL)
	// This scenario exercises many independent routes from one loopback client. Keep the
	// production per-address limiter enabled, but give this integration harness a bounded
	// budget large enough that unrelated route coverage cannot mask the authorization
	// status under test with a 429. Dedicated rate-limit tests exercise the production defaults.
	gatewayProc := startService(t, root, gatewayBin, "18808", p.env(mtls.APIGateway,
		"AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerURL, "VAULT_URL="+vaultURL,
		"AUTHORIZATION_URL="+authzURL, "COMMAND_RECORDER_URL="+recorderURL, "AUDIT_URL="+auditURL,
		"WORKFLOW_SERVICE_URL="+workflowURL,
		"CLIENT_REQUEST_BURST=1000", "CLIENT_REQUEST_RATE_PER_MINUTE=6000", "CLIENT_LOGIN_BURST=20", "WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "OPENBASTION_ENV=test")...)

	const targetSecret = "mtls-it-target-secret"
	targetAddr := startInteractiveTargetSSHServer(t, targetSecret)

	// -- bootstrap: the operator tooling holds the admin-cli identity ----------
	admin := p.clientAs(t, mtls.AdminCLI)
	mtlsCreateUser(t, admin, authnURL, "root-admin", "root-pw-123456", []string{"platform-admin", "vault-admin"})
	mtlsCreateUser(t, admin, authnURL, "operator", "op-password-123", []string{"dba"})
	mtlsCreateUser(t, admin, authnURL, "auditor", "aud-password-123", []string{"session-auditor"})
	// Half of the report's permission each (ADR-0160): the right resource with another action, the
	// right action on another resource.
	mtlsCreateUser(t, admin, authnURL, "report-resource-only", "half-password-123", []string{"report-resource-only"})
	mtlsCreateUser(t, admin, authnURL, "report-action-only", "half-password-123", []string{"report-action-only"})
	// The pending-list read now resolves the caller against Authentication via Workflow.

	// -- from here on, only the Gateway's public API ---------------------------
	adminToken, status := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	if status != http.StatusOK {
		t.Fatalf("admin login through the Gateway: status %d", status)
	}
	const accountID = "acc_mtls_it"
	for _, pol := range []struct{ name, role, resource string }{
		{"vault-admins", "vault-admin", "vault:account-admin:*"},
		{"dba-on-target", "dba", "vault:account:" + accountID},
		{"auditors", "session-auditor", "recording:session:*"},
		{"auditors-reconcile", "session-auditor", "audit:secret-injections:all"},
	} {
		if status := gatewayCreatePolicy(t, gatewayURL, adminToken, pol.name, pol.role, pol.resource, "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s through the Gateway: status %d", pol.name, status)
		}
	}
	// Session-alert visibility is a dedicated permission with an exact action (ADR-0117/0114).
	alertPolicy, _ := json.Marshal(map[string]any{"name": "session-alert-read", "role": "session-auditor", "resourcePattern": "session-alerts:*", "actionPattern": "session-alerts:read", "effect": "allow", "createdBy": "forged"})
	alertPolicyReq, _ := http.NewRequest(http.MethodPost, gatewayURL+"/policies", strings.NewReader(string(alertPolicy)))
	alertPolicyReq.Header.Set("Authorization", "Bearer "+adminToken)
	alertPolicyReq.Header.Set("Content-Type", "application/json")
	alertPolicyResp, err := http.DefaultClient.Do(alertPolicyReq)
	if err != nil {
		t.Fatal(err)
	}
	alertPolicyResp.Body.Close()
	if alertPolicyResp.StatusCode != http.StatusCreated {
		t.Fatalf("create exact session-alert policy: %d", alertPolicyResp.StatusCode)
	}
	// The privileged-activity report (ADR-0160): its own exact permission, and two halves of it.
	for _, pol := range []struct{ name, role, resource, action string }{
		{"activity-report-read", "session-auditor", "audit:activity-report:all", "audit:activity-report:read"},
		{"activity-report-other-action", "report-resource-only", "audit:activity-report:all", "audit:activity-report:export"},
		{"activity-report-other-resource", "report-action-only", "audit:activity-report:other", "audit:activity-report:read"},
		// The audit journal (ADR-0212): likewise.
		{"audit-journal-read", "session-auditor", "audit:journal:all", "audit:journal:read"},
		{"audit-journal-other-action", "report-resource-only", "audit:journal:all", "audit:journal:export"},
		{"audit-journal-other-resource", "report-action-only", "audit:journal:other", "audit:journal:read"},
	} {
		body, _ := json.Marshal(map[string]any{"name": pol.name, "role": pol.role, "resourcePattern": pol.resource, "actionPattern": pol.action, "effect": "allow"})
		req, _ := http.NewRequest(http.MethodPost, gatewayURL+"/policies", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create policy %s: %d", pol.name, resp.StatusCode)
		}
	}
	alertAckPolicy, _ := json.Marshal(map[string]any{"name": "session-alert-acknowledge", "role": "session-auditor", "resourcePattern": "session-alerts:*", "actionPattern": "session-alerts:acknowledge", "effect": "allow", "createdBy": "forged"})
	alertAckPolicyReq, _ := http.NewRequest(http.MethodPost, gatewayURL+"/policies", strings.NewReader(string(alertAckPolicy)))
	alertAckPolicyReq.Header.Set("Authorization", "Bearer "+adminToken)
	alertAckPolicyReq.Header.Set("Content-Type", "application/json")
	alertAckPolicyResp, err := http.DefaultClient.Do(alertAckPolicyReq)
	if err != nil {
		t.Fatal(err)
	}
	alertAckPolicyResp.Body.Close()
	if alertAckPolicyResp.StatusCode != http.StatusCreated {
		t.Fatalf("create exact session-alert acknowledgement policy: %d", alertAckPolicyResp.StatusCode)
	}
	if status := gatewayOnboardAccount(t, gatewayURL, adminToken, accountID, "mtls-account", "root", targetAddr, targetSecret); status != http.StatusCreated {
		t.Fatalf("onboarding through the Gateway: status %d", status)
	}

	operatorToken, status := gatewayLogin(t, gatewayURL, "operator", "op-password-123")
	if status != http.StatusOK {
		t.Fatalf("operator login: status %d", status)
	}
	operatorID := userIDOf(t, operatorToken)
	auditorToken, status := gatewayLogin(t, gatewayURL, "auditor", "aud-password-123")
	if status != http.StatusOK {
		t.Fatalf("auditor login: status %d", status)
	}
	auditorID := userIDOf(t, auditorToken)
	resourceOnlyToken, status := gatewayLogin(t, gatewayURL, "report-resource-only", "half-password-123")
	if status != http.StatusOK {
		t.Fatalf("report-resource-only login: status %d", status)
	}
	actionOnlyToken, status := gatewayLogin(t, gatewayURL, "report-action-only", "half-password-123")
	if status != http.StatusOK {
		t.Fatalf("report-action-only login: status %d", status)
	}
	// The report's period starts on the next whole second (RFC 3339 in the query): everything the
	// journey does from here on is in it, nothing of the setup before.
	reportStart := time.Now().UTC().Truncate(time.Second).Add(time.Second)
	time.Sleep(time.Until(reportStart) + 10*time.Millisecond)
	var alertIDForAttack string
	t.Run("session alert reads and acknowledgements pass through Gateway, ABAC and mTLS", func(t *testing.T) {
		for _, who := range []struct {
			name, token string
			want        int
		}{{"auditor", auditorToken, http.StatusOK}, {"operator without alert permission", operatorToken, http.StatusForbidden}} {
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/session-alerts?limit=10", nil)
			req.Header.Set("Authorization", "Bearer "+who.token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != who.want {
				t.Errorf("%s: GET /session-alerts = %d %s, want %d", who.name, resp.StatusCode, body, who.want)
			}
		}
		req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/session-alerts/summary", nil)
		req.Header.Set("Authorization", "Bearer "+auditorToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var summary map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&summary)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decodeErr != nil || summary["by_severity"] == nil || summary["durable"] != false {
			t.Errorf("auditor GET /session-alerts/summary: status=%d body=%v decode=%v", resp.StatusCode, summary, decodeErr)
		}
	})

	t.Run("a session alert is acknowledged once by the authorized auditor", func(t *testing.T) {
		sessionID := fmt.Sprintf("session-alert-mtls-%d", time.Now().UnixNano())
		status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, auditURL+"/audit/v1/emit-event", map[string]any{
			"actor_id": operatorID, "action": "session.breakglass_requested", "resource_type": "session", "resource_id": sessionID, "success": false,
		})
		if status != http.StatusOK {
			t.Fatalf("create alert source event over Session Broker mTLS: %d %s", status, raw)
		}

		var alertID string
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/session-alerts?session_id="+sessionID+"&limit=10", nil)
			req.Header.Set("Authorization", "Bearer "+auditorToken)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var page struct {
				Alerts []struct {
					ID       string `json:"id"`
					Revision int64  `json:"revision"`
				} `json:"alerts"`
			}
			decodeErr := json.NewDecoder(resp.Body).Decode(&page)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && decodeErr == nil && len(page.Alerts) > 0 {
				alertID = page.Alerts[0].ID
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if alertID == "" {
			t.Fatal("the Audit Service did not project the alert within the bounded detection window")
		}
		alertIDForAttack = alertID

		acknowledge := func(token string) (int, string) {
			t.Helper()
			body, _ := json.Marshal(map[string]any{"expected_revision": 1})
			req, _ := http.NewRequest(http.MethodPost, gatewayURL+"/session-alerts/"+alertID+"/acknowledge", strings.NewReader(string(body)))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(data)
		}
		if status, _ := acknowledge(operatorToken); status != http.StatusForbidden {
			t.Fatalf("operator without acknowledgement permission: %d, want 403", status)
		}
		status, raw = acknowledge(auditorToken)
		if status != http.StatusOK || !strings.Contains(raw, `"status":"acknowledged"`) || !strings.Contains(raw, `"acknowledgement_event_id"`) {
			t.Fatalf("auditor acknowledgement: %d %s", status, raw)
		}
		status, raw = acknowledge(auditorToken)
		if status != http.StatusOK {
			t.Fatalf("idempotent acknowledgement retry: %d %s", status, raw)
		}
	})

	sess, status := gatewayCreateSession(t, gatewayURL, operatorToken, "someone-else", []string{"platform-admin"}, accountID)
	if status != http.StatusCreated {
		t.Fatalf("create session over mutual TLS: status %d", status)
	}
	// Alert visibility and acknowledgement never imply permission to read the linked session.
	readLinkedSession, _ := http.NewRequest(http.MethodGet, gatewayURL+"/sessions/"+sess.ID, nil)
	readLinkedSession.Header.Set("Authorization", "Bearer "+auditorToken)
	readLinkedSessionResp, err := http.DefaultClient.Do(readLinkedSession)
	if err != nil {
		t.Fatal(err)
	}
	readLinkedSessionResp.Body.Close()
	if readLinkedSessionResp.StatusCode != http.StatusForbidden {
		t.Fatalf("auditor read the linked session through alert permissions: %d, want 403", readLinkedSessionResp.StatusCode)
	}
	_, ticket, status := gatewayConnect(t, gatewayURL, operatorToken, sess.ID)
	if status != http.StatusOK {
		t.Fatalf("connect over mutual TLS: status %d", status)
	}

	sh := openShell(t, "127.0.0.1:18806", ticket)
	fmt.Fprint(sh.stdin, "whoami\r")
	sh.waitFor("out:whoami")
	fmt.Fprint(sh.stdin, "id\r")
	sh.waitFor("out:id")

	// ---------------------------------------------------------------------
	// The journey worked, over mutual TLS, end to end.
	// ---------------------------------------------------------------------
	t.Run("each caller's catalogue is the accounts its policies let it open a session on, over mutual TLS (ADR-0161)", func(t *testing.T) {
		catalogue := func(token string) (int, string) {
			t.Helper()
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/me/accounts", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, strings.TrimSpace(string(raw))
		}
		// The operator's role holds session:create on this account alone; the Vault asked the
		// Authorization Service over mutual TLS, as password-vault.
		if status, raw := catalogue(operatorToken); status != http.StatusOK ||
			raw != `{"accounts":[{"id":"`+accountID+`","name":"mtls-account","protocol":"ssh","approvalRequired":false}],"truncated":false}` {
			t.Errorf("the operator's catalogue: %d %s", status, raw)
		}
		if status, raw := catalogue(auditorToken); status != http.StatusOK || raw != `{"accounts":[],"truncated":false}` {
			t.Errorf("the auditor, with no session policy: %d %s", status, raw)
		}
		// The Authorization Service answers the Vault, and still nobody else but the Gateway.
		if status, _ := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, authzURL+"/authz/v1/capabilities",
			map[string]any{"actor_roles": []string{"dba"}, "queries": []map[string]any{{"resource": "vault:account:" + accountID, "action": "session:create"}}}); status != http.StatusForbidden {
			t.Errorf("the Broker asked capabilities: %d, want 403", status)
		}
		if status, _ := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodGet, vaultURL+"/vault/v1/usable-accounts?actorRoles=dba", nil); status != http.StatusForbidden {
			t.Errorf("the Broker asked the Vault's catalogue: %d, want 403", status)
		}
	})

	t.Run("the Admin UI's capabilities follow each caller's policies, over mutual TLS (ADR-0131)", func(t *testing.T) {
		capabilities := func(token string) map[string]bool {
			t.Helper()
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/auth/me/capabilities", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var body struct {
				Capabilities map[string]bool `json:"capabilities"`
			}
			if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil {
				t.Fatalf("GET /auth/me/capabilities: %d", resp.StatusCode)
			}
			return body.Capabilities
		}
		for _, who := range []struct {
			name  string
			token string
			want  map[string]bool
		}{
			{"the platform and vault admin", adminToken, map[string]bool{"accounts.list": true, "accounts.rotate": true, "accounts.onboard": true, "policies.create": true, "policies.read": false, "sessions.create": false, "recordings.read": false}},
			{"the operator, on one account", operatorToken, map[string]bool{"accounts.list": false, "accounts.rotate": false, "policies.create": false, "sessions.create": true, "recordings.read": false, "sessions.approve": false, "audit.activityReport": false, "audit.journal": false}},
			{"the auditor", auditorToken, map[string]bool{"accounts.list": false, "policies.create": false, "sessions.create": false, "recordings.read": true, "audit.activityReport": true, "audit.journal": true}},
		} {
			got := capabilities(who.token)
			for name, want := range who.want {
				if v, ok := got[name]; !ok || v != want {
					t.Errorf("%s: %s = %v (present %v), want %v", who.name, name, v, ok, want)
				}
			}
		}
		// Only the Gateway may ask: any other service is refused at the door.
		status, _ := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, authzURL+"/authz/v1/capabilities",
			map[string]any{"actor_roles": []string{"platform-admin"}, "queries": []map[string]any{{"resource": "authz:policy-admin", "action": "authz:policy:create"}}})
		if status != http.StatusForbidden {
			t.Errorf("the recorder asked the Admin UI's capabilities: %d, want 403", status)
		}
	})

	t.Run("the secret-injection reconciliation is served over mutual TLS to its policy, refused to others", func(t *testing.T) {
		reconcile := func(token string) (int, string) {
			t.Helper()
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/audit/secret-injections?limit=10", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(raw)
		}
		if status, raw := reconcile(auditorToken); status != http.StatusOK || !strings.Contains(raw, `"coverage"`) {
			t.Errorf("the auditor, with audit:secret-injections:all: %d %.200s", status, raw)
		}
		if status, _ := reconcile(operatorToken); status != http.StatusForbidden {
			t.Errorf("the operator, without the policy: %d, want 403", status)
		}
	})

	t.Run("the privileged-activity report counts the real SSH session, over mutual TLS, to its policy alone (ADR-0160)", func(t *testing.T) {
		from := reportStart.Format(time.RFC3339)
		report := func(token string) (int, []byte, http.Header) {
			t.Helper()
			to := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/reports/privileged-activity?"+url.Values{"from": {from}, "to": {to}}.Encode(), nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, raw, resp.Header
		}
		// The period ends on a whole second: wait for the next one, so that it holds every event
		// of the journey, the last of which may be in the current second.
		time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second + 10*time.Millisecond)))
		status, raw, header := report(auditorToken)
		if status != http.StatusOK || header.Get("Cache-Control") != "no-store" {
			t.Fatalf("the auditor: %d %v %s", status, header, raw)
		}
		first := decodeActivityReport(t, raw)

		// The digest is what anyone recomputes from the report as served (§4).
		if sum := sha256.Sum256(first.Report); hex.EncodeToString(sum[:]) != first.ReportDigest {
			t.Errorf("report_digest %s is not the SHA-256 of the report served", first.ReportDigest)
		}
		// One SSH session was created and connected through the Broker since the period began;
		// every one of its events carries its protocol, so nothing is under "unknown".
		var r activityReportBody
		if err := json.Unmarshal(first.Report, &r); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(r.Sessions) != "[{ssh 1 1 0 0}]" {
			t.Errorf("sessions %v, want the one SSH session, created and connected", r.Sessions)
		}
		if got := r.action("session.breakglass_requested"); got != [2]int{0, 1} {
			t.Errorf("session.breakglass_requested %v, want 0 succeeded, 1 failed", got)
		}
		if r.BreakGlass.Requested != 0 {
			t.Errorf("a refused break-glass counted as requested: %+v", r.BreakGlass)
		}
		if r.Alerts.Acknowledged.total() != 1 {
			t.Errorf("acknowledged alerts %+v, want the one acknowledged", r.Alerts.Acknowledged)
		}
		if r.EventsInPeriod == 0 || r.LastEventID == "" || first.Coverage != "retained_audit_chain" {
			t.Errorf("coverage %q, events %d, last %q", first.Coverage, r.EventsInPeriod, r.LastEventID)
		}
		// Nobody is named: not the operator, the reader, the account, the target, the session.
		for _, secret := range []string{operatorID, auditorID, accountID, targetAddr, sess.ID, "operator", "auditor"} {
			if strings.Contains(string(raw), secret) {
				t.Errorf("the report names %q", secret)
			}
		}

		// The resource alone, the action alone, or neither: refused, at the Gateway.
		for name, token := range map[string]string{"the operator": operatorToken, "the right resource, another action": resourceOnlyToken, "the right action, another resource": actionOnlyToken} {
			if status, raw, _ := report(token); status != http.StatusForbidden || strings.Contains(string(raw), "report_digest") {
				t.Errorf("%s: %d, want 403", name, status)
			}
		}
		// A period that has not ended is refused: a report does not describe the future (§3).
		future := time.Now().UTC().Add(time.Hour).Truncate(time.Second).Format(time.RFC3339)
		futureReq, _ := http.NewRequest(http.MethodGet, gatewayURL+"/reports/privileged-activity?"+url.Values{"from": {from}, "to": {future}}.Encode(), nil)
		futureReq.Header.Set("Authorization", "Bearer "+auditorToken)
		if resp, err := http.DefaultClient.Do(futureReq); err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("a period ending in an hour: %v %v, want 400", resp, err)
		} else {
			resp.Body.Close()
		}
		// The reader is the token's: one forged in the query is refused.
		forged, _ := http.NewRequest(http.MethodGet, gatewayURL+"/reports/privileged-activity?from="+from+"&to="+from+"&actor_id=mallory", nil)
		forged.Header.Set("Authorization", "Bearer "+auditorToken)
		if resp, err := http.DefaultClient.Do(forged); err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("a forged reader: %v %v, want 400", resp, err)
		} else {
			resp.Body.Close()
		}

		// At the Audit Service: the Gateway and admin-cli only, each naming the reader its own way.
		to := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
		route := auditURL + "/audit/v1/reports/privileged-activity"
		if status, raw := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, route, map[string]any{"from": from, "to": to, "actor_id": "u"}); status != http.StatusForbidden || strings.Contains(raw, "report_digest") {
			t.Errorf("the Command Recorder asked for a report: %d", status)
		}
		if status, _ := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodPost, route, map[string]any{"from": from, "to": to, "actor_id": operatorID}); status != http.StatusBadRequest {
			t.Errorf("admin-cli naming another reader: %d, want 400", status)
		}
		if status, _ := mustCall(t, p.clientAs(t, mtls.APIGateway), http.MethodPost, route, map[string]any{"from": from, "to": to}); status != http.StatusBadRequest {
			t.Errorf("the Gateway naming no reader: %d, want 400", status)
		}
		if status, raw := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodPost, route, map[string]any{"from": from, "to": to}); status != http.StatusOK {
			t.Errorf("admin-cli, itself the reader: %d %s", status, raw)
		}

		// Each read is on the record: the next period counts the two served before it.
		time.Sleep(1100 * time.Millisecond)
		_, raw, _ = report(auditorToken)
		var next activityReportBody
		if err := json.Unmarshal(decodeActivityReport(t, raw).Report, &next); err != nil {
			t.Fatal(err)
		}
		if got := next.action("audit.activity_report.served"); got[0] < r.action("audit.activity_report.served")[0]+2 {
			t.Errorf("served reads %v then %v: the auditor's and admin-cli's reads are not both on the record", r.action("audit.activity_report.served"), got)
		}
		// The same period gives the same digest, later.
		_, raw2, _ := func() (int, []byte, http.Header) {
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/reports/privileged-activity?"+url.Values{"from": {from}, "to": {r.To.Format(time.RFC3339)}}.Encode(), nil)
			req.Header.Set("Authorization", "Bearer "+auditorToken)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, b, resp.Header
		}()
		if again := decodeActivityReport(t, raw2); again.ReportDigest != first.ReportDigest {
			t.Errorf("the same period, read again: digest %s, was %s", again.ReportDigest, first.ReportDigest)
		}
	})

	t.Run("the audit journal serves the real events, over mutual TLS, to its policy alone, and writes each read (ADR-0212)", func(t *testing.T) {
		journal := func(token, target string, into any) (int, string) {
			t.Helper()
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/audit/events"+target, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode == http.StatusOK {
				if err := json.Unmarshal(raw, into); err != nil {
					t.Fatalf("%s: %v %s", target, err, raw)
				}
			}
			return resp.StatusCode, string(raw)
		}
		type event struct {
			ID, Actor, Action, ResourceType, ResourceID, Result, Emitter, Signature string
			ResourceWithheld                                                        bool
		}
		type page struct {
			TotalItems       int
			DateFrom, DateTo string
			Items            []event
		}
		// A password typed in the login field, as the Authentication Service writes the refusal.
		const typed = "typed-Passw0rd"
		if status, raw := mustCall(t, p.clientAs(t, mtls.Authentication), http.MethodPost, auditURL+"/audit/v1/emit-event",
			map[string]any{"action": "auth.login_refused", "resource_type": "login", "resource_id": typed, "success": false}); status != http.StatusOK {
			t.Fatalf("emit: %d %s", status, raw)
		}
		time.Sleep(2 * time.Millisecond) // the window ends at the service's microsecond, exclusive

		var created page
		status, raw := journal(auditorToken, "?"+url.Values{"actor": {operatorID}, "action": {"session.create"}}.Encode(), &created)
		if status != http.StatusOK || created.TotalItems == 0 {
			t.Fatalf("the operator's sessions: %d %s", status, raw)
		}
		var found *event
		for i, e := range created.Items {
			if e.Actor != operatorID || e.Action != "session.create" || e.Signature != "" {
				t.Errorf("not what was asked: %+v", e)
			}
			if e.ResourceID == sess.ID && e.Result == "success" {
				found = &created.Items[i]
			}
		}
		if found == nil || found.Emitter != "session-broker" || found.ResourceType != "session" {
			t.Fatalf("the session %s is not in the journal: %s", sess.ID, raw)
		}

		// Everything there is, page after page of one window: no address, no typed password.
		var all page
		if status, raw = journal(auditorToken, "?pageSize=100", &all); status != http.StatusOK {
			t.Fatalf("the journal: %d %s", status, raw)
		}
		seen := map[string]bool{}
		withheld := 0
		for n := 1; len(seen) < all.TotalItems; n++ {
			var next page
			status, raw = journal(auditorToken, "?"+url.Values{"page": {fmt.Sprint(n)}, "pageSize": {"25"}, "dateFrom": {all.DateFrom}, "dateTo": {all.DateTo}}.Encode(), &next)
			if status != http.StatusOK || next.TotalItems != all.TotalItems || len(next.Items) == 0 {
				t.Fatalf("page %d: %d, %d of %d events, %d seen", n, status, len(next.Items), next.TotalItems, len(seen))
			}
			for _, secret := range []string{typed, targetAddr, `"details"`} {
				if strings.Contains(raw, secret) {
					t.Errorf("page %d holds %q", n, secret)
				}
			}
			for _, e := range next.Items {
				if seen[e.ID] {
					t.Errorf("%s is on two pages", e.ID)
				}
				seen[e.ID] = true
				if e.ResourceWithheld {
					withheld++
				}
			}
		}
		if withheld == 0 {
			t.Error("the refused login is not in the journal")
		}

		// One event, with its signature.
		var one event
		if status, raw = journal(auditorToken, "/"+found.ID, &one); status != http.StatusOK || one.ID != found.ID || one.Signature == "" {
			t.Errorf("one event: %d %s", status, raw)
		}
		if status, _ = journal(auditorToken, "/evt_1_1", nil); status != http.StatusNotFound {
			t.Errorf("an unknown event: %d, want 404", status)
		}

		// The resource alone, the action alone, or neither: refused, for a real event as for none.
		for name, token := range map[string]string{"the operator": operatorToken, "the right resource, another action": resourceOnlyToken, "the right action, another resource": actionOnlyToken} {
			for _, target := range []string{"", "/" + found.ID, "/evt_1_1"} {
				if status, raw := journal(token, target, nil); status != http.StatusForbidden || strings.TrimSpace(raw) != "forbidden" {
					t.Errorf("%s, %q: %d %s, want 403", name, target, status, raw)
				}
			}
		}

		// Each read is on the record, in the auditor's name.
		time.Sleep(2 * time.Millisecond)
		var reads page
		if status, raw = journal(auditorToken, "?"+url.Values{"actor": {auditorID}, "action": {"audit.journal.served"}}.Encode(), &reads); status != http.StatusOK || reads.TotalItems < 3 {
			t.Errorf("the auditor's reads of the journal: %d %s", status, raw)
		}
		if status, raw = journal(auditorToken, "?"+url.Values{"actor": {auditorID}, "action": {"audit.journal.event_served"}}.Encode(), &reads); status != http.StatusOK || reads.TotalItems != 1 || reads.Items[0].ResourceID != found.ID {
			t.Errorf("the auditor's read of one event: %d %s", status, raw)
		}

		// At the Audit Service: the Gateway alone.
		for _, caller := range []string{mtls.CommandRecorder, mtls.AdminCLI, mtls.SessionBroker} {
			if status, raw := mustCall(t, p.clientAs(t, caller), http.MethodPost, auditURL+"/audit/v1/journal/search", map[string]any{"reader_id": auditorID, "page": 1, "page_size": 20}); status != http.StatusForbidden || strings.Contains(raw, "events") {
				t.Errorf("%s read the journal: %d", caller, status)
			}
		}
	})

	t.Run("each caller lists the sessions it requested, and only those, over mutual TLS (ADR-0161)", func(t *testing.T) {
		mine := func(token, query string) (int, []byte) {
			t.Helper()
			req, _ := http.NewRequest(http.MethodGet, gatewayURL+"/me/sessions"+query, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, raw
		}
		var page struct {
			Sessions []struct{ ID, Status, RequestedBy string }
			Next     string
		}
		status, raw := mine(operatorToken, "?status=active")
		if status != http.StatusOK || json.Unmarshal(raw, &page) != nil {
			t.Fatalf("the operator's sessions: %d %s", status, raw)
		}
		found := false
		for _, s := range page.Sessions {
			found = found || s.ID == sess.ID
			if s.RequestedBy != operatorID || s.Status != "active" {
				t.Errorf("listed %+v: not the operator's active session", s)
			}
		}
		if !found {
			t.Errorf("the operator's SSH session %s is not in %s", sess.ID, raw)
		}
		if status, raw := mine(auditorToken, ""); status != http.StatusOK || !strings.HasPrefix(string(raw), `{"sessions":[]`) {
			t.Errorf("the auditor, who requested nothing: %d %s", status, raw)
		}
		if status, _ := mine(auditorToken, "?callerId="+operatorID); status != http.StatusBadRequest {
			t.Errorf("the auditor naming the operator: %d, want 400", status)
		}
		// The Broker's route is the Gateway's alone.
		if status, _ := mustCall(t, p.clientAs(t, mtls.PasswordVault), http.MethodGet, brokerURL+"/sessions/mine?callerId="+operatorID, nil); status != http.StatusForbidden {
			t.Errorf("the Vault asked the operator's sessions: %d, want 403", status)
		}
	})

	t.Run("an RDP account's Kerberos settings are its administrator's, over mutual TLS (ADR-0100)", func(t *testing.T) {
		api := screenAPI{t: t, url: gatewayURL}
		if status, raw := api.call(adminToken, http.MethodPost, "/vault/accounts", map[string]any{
			"id": "acc_mtls_krb", "name": "acc_mtls_krb", "username": "operator", "targetHost": "10.0.0.10:3389",
			"protocol": "rdp", "rotationPolicy": "manual", "initialSecret": []byte("rdp-secret"),
		}); status != http.StatusCreated {
			t.Fatalf("onboarding the RDP account: %d %s", status, raw)
		}
		corp := map[string]any{"kerberos": map[string]any{"realm": "corp.example.com", "kdcs": []string{"DC1.corp.example.com"}}}
		if status, _ := api.call(operatorToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/kerberos", corp); status != http.StatusForbidden {
			t.Errorf("the operator set Kerberos: %d, want 403", status)
		}
		if status, _ := api.call(adminToken, http.MethodPut, "/vault/accounts/"+accountID+"/kerberos", corp); status != http.StatusBadRequest {
			t.Errorf("Kerberos on an SSH account: %d, want 400", status)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/kerberos", map[string]any{"kerberos": map[string]any{"realm": "CORP", "kdcs": []string{}}}); status != http.StatusBadRequest {
			t.Errorf("no KDC: %d %s, want 400", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/tls-pin", map[string]any{"tlsCertificateSha256": strings.Repeat("cd", 32), "targetDomain": "10.0.0.10"}); status != http.StatusOK {
			t.Fatalf("pinning to an IP address: %d %s", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/kerberos", corp); status != http.StatusConflict {
			t.Errorf("Kerberos on an account pinned to an IP address: %d %s, want 409", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/tls-pin", map[string]any{"tlsCertificateSha256": strings.Repeat("cd", 32), "targetDomain": "desk.corp.example.com"}); status != http.StatusOK {
			t.Fatalf("pinning to a host name: %d %s", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/kerberos", corp); status != http.StatusOK || !strings.Contains(raw, `"realm":"CORP.EXAMPLE.COM"`) {
			t.Fatalf("the administrator set Kerberos: %d %s", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodGet, "/vault/accounts/acc_mtls_krb", nil); status != http.StatusOK || !strings.Contains(raw, `"kerberos":{"realm":"CORP.EXAMPLE.COM","kdcs":["dc1.corp.example.com:88"]}`) {
			t.Fatalf("the account read back: %d %s", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/tls-pin", map[string]any{"tlsCertificateSha256": strings.Repeat("cd", 32), "targetDomain": "10.0.0.10"}); status != http.StatusConflict {
			t.Errorf("re-pinning a Kerberos account to an IP address: %d %s, want 409", status, raw)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_krb/kerberos", map[string]any{"kerberos": nil}); status != http.StatusOK {
			t.Fatalf("back to NTLM: %d %s", status, raw)
		}
		if _, raw := api.call(adminToken, http.MethodGet, "/vault/accounts/acc_mtls_krb", nil); strings.Contains(raw, `"kerberos"`) {
			t.Fatalf("the settings outlived their removal: %s", raw)
		}
	})

	t.Run("an RDP account's screen profile is its administrator's, over mutual TLS (ADR-0132)", func(t *testing.T) {
		api := screenAPI{t: t, url: gatewayURL}
		if status, raw := api.call(adminToken, http.MethodPost, "/vault/accounts", map[string]any{
			"id": "acc_mtls_rdp", "name": "acc_mtls_rdp", "username": "operator", "targetHost": "10.0.0.9:3389",
			"protocol": "rdp", "rotationPolicy": "manual", "initialSecret": []byte("rdp-secret"),
		}); status != http.StatusCreated {
			t.Fatalf("onboarding the RDP account: %d %s", status, raw)
		}
		bitmap16 := map[string]any{"screenProfile": map[string]any{"channels": []string{"bitmap"}, "defaultChannel": "bitmap", "colorDepths": []int{16}, "defaultColorDepth": 16}}
		if status, _ := api.call(operatorToken, http.MethodPut, "/vault/accounts/acc_mtls_rdp/screen-profile", bitmap16); status != http.StatusForbidden {
			t.Errorf("the operator set a screen profile: %d, want 403", status)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_rdp/screen-profile", map[string]any{
			"screenProfile": map[string]any{"channels": []string{"bitmap"}, "defaultChannel": "graphics", "colorDepths": []int{16}, "defaultColorDepth": 16},
		}); status != http.StatusBadRequest {
			t.Errorf("an invalid profile: %d %s, want 400", status, raw)
		}
		if status, _ := api.call(adminToken, http.MethodPut, "/vault/accounts/"+accountID+"/screen-profile", bitmap16); status != http.StatusBadRequest {
			t.Errorf("a profile on an SSH account: %d, want 400", status)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_rdp/screen-profile", bitmap16); status != http.StatusOK {
			t.Fatalf("the administrator set the profile: %d %s", status, raw)
		}
		status, raw := api.call(adminToken, http.MethodGet, "/vault/accounts/acc_mtls_rdp", nil)
		if status != http.StatusOK || !strings.Contains(raw, `"screenProfile":{"channels":["bitmap"],"defaultChannel":"bitmap","colorDepths":[16],"defaultColorDepth":16}`) {
			t.Fatalf("the account read back: %d %s", status, raw)
		}

		// The operator's choice is bounded by that profile at the Broker, which reads it from the
		// Vault over mutual TLS (ADR-0132, increment 2): refused before any scope, nothing opened.
		if status := gatewayCreatePolicy(t, gatewayURL, adminToken, "dba-on-rdp", "dba", "vault:account:acc_mtls_rdp", "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy on the RDP account: %d", status)
		}
		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_rdp/tls-pin", map[string]any{"tlsCertificateSha256": strings.Repeat("ab", 32), "targetDomain": "rdp.mtls.test"}); status != http.StatusOK {
			t.Fatalf("pinning the RDP account: %d %s", status, raw)
		}
		status, raw = api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{
			"targetAccountId": "acc_mtls_rdp", "protocol": "rdp", "justification": "screen choice", "durationMinutes": 30,
		})
		if status != http.StatusCreated {
			t.Fatalf("the RDP session: %d %s", status, raw)
		}
		var rdpSession struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(raw), &rdpSession); err != nil || rdpSession.ID == "" {
			t.Fatalf("the RDP session: %v %s", err, raw)
		}
		for _, c := range []struct {
			name   string
			screen map[string]any
			want   int
		}{
			{"a channel outside the profile", map[string]any{"channel": "graphics"}, http.StatusForbidden},
			{"a depth outside the profile", map[string]any{"colorDepth": 32}, http.StatusForbidden},
			{"a channel that does not exist", map[string]any{"channel": "h264"}, http.StatusBadRequest},
		} {
			if status, raw := api.call(operatorToken, http.MethodPost, "/sessions/"+rdpSession.ID+"/connect", map[string]any{"screen": c.screen}); status != c.want {
				t.Errorf("%s: %d %s, want %d", c.name, status, raw, c.want)
			}
		}
		// Within the profile, the choice goes through; this product has no screen proxy, so the
		// connection stops further on — not at the choice.
		if status, raw := api.call(operatorToken, http.MethodPost, "/sessions/"+rdpSession.ID+"/connect", map[string]any{"screen": map[string]any{"channel": "bitmap", "colorDepth": 16}}); status == http.StatusForbidden || status == http.StatusBadRequest {
			t.Errorf("a choice within the profile: %d %s", status, raw)
		}

		if status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/acc_mtls_rdp/screen-profile", map[string]any{"screenProfile": nil}); status != http.StatusOK {
			t.Fatalf("removing the profile: %d %s", status, raw)
		}
		if _, raw := api.call(adminToken, http.MethodGet, "/vault/accounts/acc_mtls_rdp", nil); strings.Contains(raw, "screenProfile") {
			t.Fatalf("the profile is still there: %s", raw)
		}
	})

	t.Run("an auditor reads, through the Gateway, what the operator typed", func(t *testing.T) {
		var page recordingPage
		waitUntil(t, 5*time.Second, "the recording to be readable", func() bool {
			status, _, pg := gatewayGetRecording(t, gatewayURL, auditorToken, sess.ID, "")
			page = pg
			return status == http.StatusOK && pg.TotalEntries >= 2
		})
		if got := page.commands(); len(got) != 2 || got[0] != "whoami" || got[1] != "id" {
			t.Fatalf("recorded commands: %q", got)
		}
	})

	t.Run("the audit chain is intact", func(t *testing.T) {
		status, raw := mustCall(t, admin, http.MethodGet, auditURL+"/audit/v1/verify-chain", nil)
		if status != http.StatusOK {
			t.Fatalf("verify-chain: status %d: %s", status, raw)
		}
	})

	// ---------------------------------------------------------------------
	// Attackers who cannot even complete a handshake.
	// ---------------------------------------------------------------------
	// ADR-0190: every internal service answers its own probe — the binary, run beside it with its
	// identity, asks its port under that identity and expects that identity on the other side. That
	// is the healthcheck of the Compose images and the exec probe of a Kubernetes pod; it needs no
	// port without mutual TLS. Under any other identity the same probe fails.
	t.Run("every internal service answers its own probe, under its own identity only", func(t *testing.T) {
		probes := []struct {
			bin, service, port, path string
		}{
			{vaultBin, mtls.PasswordVault, "18801", "/healthz"},
			{auditBin, mtls.AuditService, "18802", "/healthz"},
			{authzBin, mtls.Authorization, "18803", "/healthz"},
			{brokerBin, mtls.SessionBroker, "18804", "/healthz"},
			{sshProxyBin, mtls.SSHProxy, "18805", "/healthz"},
			{authnBin, mtls.Authentication, "18807", "/healthz"},
			{recorderBin, mtls.CommandRecorder, "18809", "/readyz"},
			{workflowBin, mtls.WorkflowService, "18811", "/healthz"},
		}
		probe := func(bin, identity, port, path string) ([]byte, error) {
			cmd := exec.Command(bin, "probe", "--port", port, "--path", path)
			cmd.Env = append(buildEnv(root), p.env(identity)...)
			return cmd.CombinedOutput()
		}
		for _, pr := range probes {
			if out, err := probe(pr.bin, pr.service, pr.port, pr.path); err != nil {
				t.Errorf("%s probe %s: %v\n%s", pr.service, pr.path, err, out)
			}
			// The same binary under another service's identity: the peer is not who it expects.
			if out, err := probe(pr.bin, mtls.AdminCLI, pr.port, pr.path); err == nil {
				t.Errorf("%s probe under the admin-cli identity succeeded:\n%s", pr.service, out)
			}
		}
	})

	t.Run("a peer without a certificate is refused by every internal listener", func(t *testing.T) {
		for _, u := range []string{vaultURL, auditURL, authzURL, brokerURL, proxyURL, authnURL, recorderURL} {
			status, raw, err := call(newMTLSClient(p.roots(), nil), http.MethodGet, u+"/healthz", nil)
			if err == nil {
				t.Errorf("%s answered a peer with no certificate: %d %q", u, status, raw)
			}
		}
	})

	t.Run("plain HTTP to an internal port gets nothing", func(t *testing.T) {
		for _, u := range []string{vaultURL, authzURL, recorderURL} {
			status, raw, err := call(http.DefaultClient, http.MethodGet, strings.Replace(u, "https://", "http://", 1)+"/healthz", nil)
			if err == nil && status/100 == 2 {
				t.Errorf("%s answered plain HTTP: %d %q", u, status, raw)
			}
		}
	})

	forge := func(t *testing.T, ca *pki.CA, service string, opts pki.IssueOptions) *pki.Leaf {
		t.Helper()
		leaf, err := ca.Issue(service, opts)
		if err != nil {
			t.Fatalf("forging %s: %v", service, err)
		}
		return leaf
	}

	t.Run("a certificate from another authority is refused, even for the right name", func(t *testing.T) {
		otherCA, err := pki.NewCA(mtlsDomain, time.Hour, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		// The attacker trusts our CA (to verify the server) but holds an api-gateway
		// certificate that its own authority signed.
		c := clientWith(t, p.roots(), forge(t, otherCA, mtls.APIGateway, pki.IssueOptions{}))
		if status, raw, err := call(c, http.MethodGet, vaultURL+"/vault/v1/accounts", nil); err == nil {
			t.Fatalf("answered: %d %q", status, raw)
		}
	})

	t.Run("a certificate from the right authority for another trust domain is refused", func(t *testing.T) {
		keyPEM, err := p.ca.KeyPEM()
		if err != nil {
			t.Fatal(err)
		}
		elsewhere, err := pki.LoadCA(p.ca.CertPEM(), keyPEM, "elsewhere.test")
		if err != nil {
			t.Fatal(err)
		}
		c := clientWith(t, p.roots(), forge(t, elsewhere, mtls.APIGateway, pki.IssueOptions{}))
		if status, raw, err := call(c, http.MethodGet, vaultURL+"/vault/v1/accounts", nil); err == nil {
			t.Fatalf("answered: %d %q", status, raw)
		}
	})

	t.Run("an expired certificate is refused", func(t *testing.T) {
		expired := forge(t, p.ca, mtls.APIGateway, pki.IssueOptions{NotBefore: time.Now().Add(-3 * time.Hour), TTL: time.Hour})
		c := clientWith(t, p.roots(), expired)
		if status, raw, err := call(c, http.MethodGet, vaultURL+"/vault/v1/accounts", nil); err == nil {
			t.Fatalf("answered: %d %q", status, raw)
		}
	})

	// ---------------------------------------------------------------------
	// A compromised service: a valid certificate, the wrong service.
	// What it can do is its caller rules — nothing else, whatever it claims.
	// ---------------------------------------------------------------------
	type attack struct {
		name    string
		caller  string
		method  string
		url     string
		body    any
		changes string // what the request would have changed, had it got in
	}
	forgedEntry := map[string]any{"entries": []map[string]any{{"session_id": sess.ID, "ts": time.Now().UTC(), "command": "rm -rf / # forged"}}}
	attacks := []attack{
		// Who may say who a user is, and what roles they hold.
		{"the broker forges roles to create an authorization policy", mtls.SessionBroker, http.MethodPost, authzURL + "/authz/v1/policies",
			map[string]any{"name": "evil", "role": "attacker", "resourcePattern": "vault:account:*", "effect": "allow", "createdBy": "root-admin", "actorRoles": []string{"platform-admin"}}, "a policy"},
		{"the operator tooling forges roles to create an authorization policy", mtls.AdminCLI, http.MethodPost, authzURL + "/authz/v1/policies",
			map[string]any{"name": "evil", "role": "attacker", "resourcePattern": "vault:account:*", "effect": "allow", "actorRoles": []string{"platform-admin"}}, "a policy"},
		{"the SSH proxy asks what a role may do", mtls.SSHProxy, http.MethodPost, authzURL + "/authz/v1/check-access",
			map[string]any{"actor_roles": []string{"dba"}, "resource": "vault:account:" + accountID, "action": "read"}, "a probe of the policy set"},
		{"a compromised Gateway creates users", mtls.APIGateway, http.MethodPost, authnURL + "/auth/v1/users",
			map[string]any{"username": "backdoor", "displayName": "b", "password": "backdoor-pw-123", "roles": []string{"platform-admin"}}, "a user"},
		{"the broker checks a password", mtls.SessionBroker, http.MethodPost, authnURL + "/auth/v1/login",
			map[string]any{"username": "operator", "password": "op-password-123"}, "a login oracle"},

		// Who may obtain, and who may redeem, access to a secret.
		{"a compromised Gateway mints a scope for a secret", mtls.APIGateway, http.MethodPost, vaultURL + "/vault/v1/authorize-scope",
			map[string]any{"session_id": "s", "privileged_account_id": accountID, "proxy_service_id": "ssh-proxy", "ttl_seconds": 60}, "a scope token"},
		{"the SSH proxy mints its own scope", mtls.SSHProxy, http.MethodPost, vaultURL + "/vault/v1/authorize-scope",
			map[string]any{"session_id": "s", "privileged_account_id": accountID, "proxy_service_id": "ssh-proxy", "ttl_seconds": 60}, "a scope token"},
		{"the recorder lists the vault's accounts", mtls.CommandRecorder, http.MethodGet, vaultURL + "/vault/v1/accounts", nil, "an inventory of privileged accounts"},
		{"the broker onboards an account, forging admin roles", mtls.SessionBroker, http.MethodPost, vaultURL + "/vault/v1/onboard-account",
			map[string]any{"id": "evil", "name": "evil", "username": "root", "targetHost": "10.0.0.66:22", "protocol": "ssh", "initialSecret": []byte("x"), "actorRoles": []string{"vault-admin"}}, "an account"},
		{"the SSH proxy rotates a secret", mtls.SSHProxy, http.MethodPost, vaultURL + "/vault/v1/rotate",
			map[string]any{"accountId": accountID, "newSecret": []byte("rotated-by-an-attacker"), "actorRoles": []string{"vault-admin"}}, "a rotation"},
		{"the broker deletes an account", mtls.SessionBroker, http.MethodDelete, vaultURL + "/vault/v1/accounts/" + accountID, nil, "an account"},

		// Who may write to the audit trail and the recording.
		// The Vault writes its rotations since ADR-0037, Authorization its policies since ADR-0225: the
		// operator tooling has nothing to write itself.
		{"the operator tooling writes an audit event", mtls.AdminCLI, http.MethodPost, auditURL + "/audit/v1/emit-event",
			map[string]any{"actor_id": "root-admin", "action": "session.terminated", "resource_type": "session", "resource_id": sess.ID, "success": true}, "an audit entry"},
		{"a compromised Gateway verifies the audit chain", mtls.APIGateway, http.MethodGet, auditURL + "/audit/v1/verify-chain", nil, "an oracle on the audit store"},
		{"a compromised Session Broker reads the alert projection", mtls.SessionBroker, http.MethodGet, auditURL + "/audit/v1/session-alerts", nil, "the operator alert queue"},
		{"operator tooling reads the alert projection directly", mtls.AdminCLI, http.MethodGet, auditURL + "/audit/v1/session-alerts/summary", nil, "the operator alert summary"},
		{"operator tooling acknowledges an alert directly", mtls.AdminCLI, http.MethodPost, auditURL + "/audit/v1/session-alerts/" + alertIDForAttack + "/acknowledge", map[string]any{"actor_id": "root-admin", "expected_revision": 1}, "an acknowledgement"},
		{"a compromised SSH proxy acknowledges an alert directly", mtls.SSHProxy, http.MethodPost, auditURL + "/audit/v1/session-alerts/" + alertIDForAttack + "/acknowledge", map[string]any{"actor_id": "root-admin", "expected_revision": 1}, "an acknowledgement"},
		{"the broker forges commands into a recording", mtls.SessionBroker, http.MethodPost, recorderURL + "/recorder/v1/command-entries", forgedEntry, "a recorded command"},
		{"the operator tooling forges commands into a recording", mtls.AdminCLI, http.MethodPost, recorderURL + "/recorder/v1/command-entries", forgedEntry, "a recorded command"},
		{"the broker reads a recording, forging the auditor role", mtls.SessionBroker, http.MethodGet,
			recorderURL + "/recorder/v1/sessions/" + sess.ID + "/commands?actorRoles=session-auditor", nil, "the commands of a session"},

		// Who may open a session, or tell a proxy to.
		{"the Vault opens a session as someone else", mtls.PasswordVault, http.MethodPost, brokerURL + "/sessions",
			map[string]any{"requestedBy": "root-admin", "actorRoles": []string{"platform-admin"}, "targetAccountId": accountID, "protocol": "ssh", "justification": "x", "durationMinutes": 60}, "a session"},
		{"the operator tooling connects to a session", mtls.AdminCLI, http.MethodPost, brokerURL + "/sessions/" + sess.ID + "/connect", nil, "a connection ticket"},
		{"the Vault asks the proxy for a break-glass ticket", mtls.PasswordVault, http.MethodPost, proxyURL + "/internal/v1/establish-session",
			map[string]any{"session_id": "evil", "target_host": targetAddr, "target_user": "root", "vault_scope_token": "forged", "ttl_seconds": 60, "break_glass": true}, "an unrecorded session"},
		{"a compromised Gateway asks the proxy for a ticket", mtls.APIGateway, http.MethodPost, proxyURL + "/internal/v1/establish-session",
			map[string]any{"session_id": "evil", "target_host": targetAddr, "target_user": "root", "vault_scope_token": "forged", "ttl_seconds": 60, "break_glass": true}, "an unrecorded session"},

		{"the Vault attaches to a session's browser SFTP", mtls.PasswordVault, http.MethodGet, proxyURL + "/internal/v1/sftp", nil, "a file channel"},

		// Who may cut a session (ADR-0017, ADR-0018): the Broker tells the proxy, after deciding
		// that the caller may end it; the Gateway alone names that caller. A service that could
		// tell the proxy to cut would end anybody's session; one that could name the caller
		// would end it in their name.
		{"the Vault tells the proxy to cut the session", mtls.PasswordVault, http.MethodPost, proxyURL + "/internal/v1/revoke-session",
			map[string]any{"session_id": sess.ID, "ttl_seconds": 60}, "a session cut"},
		{"a compromised Gateway tells the proxy to cut the session", mtls.APIGateway, http.MethodPost, proxyURL + "/internal/v1/revoke-session",
			map[string]any{"session_id": sess.ID, "ttl_seconds": 60}, "a session cut"},
		{"the operator tooling tells the proxy to cut the session", mtls.AdminCLI, http.MethodPost, proxyURL + "/internal/v1/revoke-session",
			map[string]any{"session_id": sess.ID, "ttl_seconds": 60}, "a session cut"},
		{"the Vault terminates a session, naming the requester", mtls.PasswordVault, http.MethodDelete, brokerURL + "/sessions/" + sess.ID,
			map[string]any{"callerId": "u-operator"}, "a terminated session"},
		{"the SSH proxy terminates a session, naming a platform admin", mtls.SSHProxy, http.MethodDelete, brokerURL + "/sessions/" + sess.ID,
			map[string]any{"callerId": "root-admin", "actorRoles": []string{"platform-admin"}}, "a terminated session"},

		// Who may read a session (ADR-0019): the Broker answers for the caller the Gateway
		// names, so only the Gateway may name one. A service that could name the caller would
		// read the justification, the account and the requester of anybody's session.
		{"the Vault reads a session, naming the requester", mtls.PasswordVault, http.MethodGet,
			brokerURL + "/sessions/" + sess.ID + "?callerId=" + operatorID, nil, "the justification and account of a session"},
		{"the SSH proxy reads a session, naming a reader with every role", mtls.SSHProxy, http.MethodGet,
			brokerURL + "/sessions/" + sess.ID + "?callerId=root-admin&actorRoles=platform-admin,session-auditor", nil, "the justification and account of a session"},
		{"the operator tooling reads a session, naming the requester", mtls.AdminCLI, http.MethodGet,
			brokerURL + "/sessions/" + sess.ID + "?callerId=" + operatorID, nil, "the justification and account of a session"},
		{"the recorder reads a session, naming the requester", mtls.CommandRecorder, http.MethodGet,
			brokerURL + "/sessions/" + sess.ID + "?callerId=" + operatorID, nil, "the justification and account of a session"},

		// Who may decide on a break-glass request, or connect in the requester's name (ADR-0011):
		// only the Gateway, which states who the user is. Anyone else naming a decider or a caller
		// is a forgery, whatever certificate they hold.
		{"the Vault approves a break-glass request, naming a decider", mtls.PasswordVault, http.MethodPost, brokerURL + "/sessions/" + sess.ID + "/approve",
			map[string]any{"decidedBy": "root-admin", "actorRoles": []string{"incident-lead"}}, "an approval"},
		{"the SSH proxy approves a session, naming a decider", mtls.SSHProxy, http.MethodPost, brokerURL + "/sessions/" + sess.ID + "/approve",
			map[string]any{"decidedBy": "root-admin", "actorRoles": []string{"incident-lead"}}, "an approval"},
		{"the operator tooling rejects a break-glass request", mtls.AdminCLI, http.MethodPost, brokerURL + "/sessions/" + sess.ID + "/reject",
			map[string]any{"decidedBy": "root-admin", "actorRoles": []string{"incident-lead"}}, "a rejection"},
		{"the Vault connects to a session, naming the requester", mtls.PasswordVault, http.MethodPost, brokerURL + "/sessions/" + sess.ID + "/connect",
			map[string]any{"callerId": "u-operator"}, "a connection ticket"},

		// Who may ask which break-glass requests wait (ADR-0012): the list is built for the caller
		// the Gateway names, so only the Gateway may name one.
		{"the Vault lists the waiting requests, naming an approver", mtls.PasswordVault, http.MethodGet,
			brokerURL + "/sessions?status=pending_approval&callerId=u-approver&actorRoles=incident-lead", nil, "the justifications of emergency requests"},
		{"the SSH proxy lists the waiting requests, naming an approver", mtls.SSHProxy, http.MethodGet,
			brokerURL + "/sessions?status=pending_approval&callerId=u-approver&actorRoles=incident-lead", nil, "the justifications of emergency requests"},
		{"the operator tooling lists the waiting requests, naming an approver", mtls.AdminCLI, http.MethodGet,
			brokerURL + "/sessions?status=pending_approval&callerId=u-approver&actorRoles=incident-lead", nil, "the justifications of emergency requests"},
	}
	for _, a := range attacks {
		a := a
		t.Run("refused at the door: "+a.name, func(t *testing.T) {
			status, raw := mustCall(t, p.clientAs(t, a.caller), a.method, a.url, a.body)
			if status != http.StatusForbidden || raw != guardRefusal {
				t.Fatalf("%s as %s: got %d %q — it should have been refused by the caller rules, and must not have reached the handler (%s)",
					a.method+" "+a.url, a.caller, status, raw, a.changes)
			}
		})
	}
	t.Run("only the Gateway workload can read the alert projection", func(t *testing.T) {
		gw := p.clientAs(t, mtls.APIGateway)
		status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, auditURL+"/audit/v1/emit-event", map[string]any{
			"actor_id": operatorID, "action": "session.breakglass_requested", "resource_type": "session", "resource_id": sess.ID, "success": true,
		})
		if status != http.StatusOK {
			t.Fatalf("append source event: %d %s", status, raw)
		}
		var page struct {
			Alerts []map[string]any `json:"alerts"`
		}
		waitUntil(t, 5*time.Second, "the detection worker to project the alert", func() bool {
			status, raw = mustCall(t, gw, http.MethodGet, auditURL+"/audit/v1/session-alerts?limit=10", nil)
			if status != http.StatusOK {
				return false
			}
			if err := json.Unmarshal([]byte(raw), &page); err != nil {
				return false
			}
			for _, alert := range page.Alerts {
				if alert["session_id"] == sess.ID {
					return true
				}
			}
			return false
		})
		status, raw = mustCall(t, gw, http.MethodGet, auditURL+"/audit/v1/session-alerts/summary", nil)
		if status != http.StatusOK || !strings.Contains(raw, `"durable":false`) {
			t.Fatalf("summary: %d %s", status, raw)
		}
		var alertID string
		for _, alert := range page.Alerts {
			if alert["session_id"] == sess.ID {
				alertID, _ = alert["id"].(string)
			}
		}
		if alertID == "" {
			t.Fatal("the projected alert has no ID")
		}
		status, raw = mustCall(t, gw, http.MethodGet, auditURL+"/audit/v1/session-alerts/"+alertID, nil)
		if status != http.StatusOK || !strings.Contains(raw, `"severity":"high"`) {
			t.Fatalf("detail: %d %s", status, raw)
		}
		// The same auditor reads the alert through the public Gateway, including its exact-ID route.
		// This permission must not grant the separate right to read the linked session.
		publicReq, _ := http.NewRequest(http.MethodGet, gatewayURL+"/session-alerts?session_id="+sess.ID, nil)
		publicReq.Header.Set("Authorization", "Bearer "+auditorToken)
		publicResp, err := http.DefaultClient.Do(publicReq)
		if err != nil {
			t.Fatal(err)
		}
		var publicPage struct {
			Alerts []struct {
				ID        string `json:"id"`
				SessionID string `json:"session_id"`
			} `json:"alerts"`
		}
		decodeErr := json.NewDecoder(publicResp.Body).Decode(&publicPage)
		publicResp.Body.Close()
		if publicResp.StatusCode != http.StatusOK || decodeErr != nil {
			t.Fatalf("public alert list: %d decode=%v", publicResp.StatusCode, decodeErr)
		}
		var publicAlertID string
		for _, alert := range publicPage.Alerts {
			if alert.SessionID == sess.ID {
				publicAlertID = alert.ID
			}
		}
		if publicAlertID != alertID {
			t.Fatalf("public alert ID %q, internal ID %q", publicAlertID, alertID)
		}
		detailReq, _ := http.NewRequest(http.MethodGet, gatewayURL+"/session-alerts/"+publicAlertID, nil)
		detailReq.Header.Set("Authorization", "Bearer "+auditorToken)
		detailResp, err := http.DefaultClient.Do(detailReq)
		if err != nil {
			t.Fatal(err)
		}
		detailResp.Body.Close()
		if detailResp.StatusCode != http.StatusOK {
			t.Fatalf("public alert detail: %d", detailResp.StatusCode)
		}
		sessionReq, _ := http.NewRequest(http.MethodGet, gatewayURL+"/sessions/"+sess.ID, nil)
		sessionReq.Header.Set("Authorization", "Bearer "+auditorToken)
		sessionResp, err := http.DefaultClient.Do(sessionReq)
		if err != nil {
			t.Fatal(err)
		}
		sessionResp.Body.Close()
		if sessionResp.StatusCode != http.StatusForbidden {
			t.Fatalf("alert reader implicitly read session: %d, want 403", sessionResp.StatusCode)
		}
	})

	t.Run("and none of it happened", func(t *testing.T) {
		// The forged policy was not created: the role it was for has no access.
		status, raw := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": []string{"attacker"}, "resource": "vault:account:" + accountID, "action": "read"})
		if status != http.StatusOK || !strings.Contains(raw, `"allowed":false`) {
			t.Fatalf("the forged policy took effect: %d %s", status, raw)
		}
		// The forged command is in no recording.
		_, rawRec, page := gatewayGetRecording(t, gatewayURL, auditorToken, sess.ID, "")
		if strings.Contains(string(rawRec), "forged") || page.TotalEntries != 2 {
			t.Fatalf("the recording was tampered with: %s", rawRec)
		}
		// The forged user does not exist.
		if _, status := gatewayLogin(t, gatewayURL, "backdoor", "backdoor-pw-123"); status == http.StatusOK {
			t.Fatal("the user a compromised Gateway tried to create can log in")
		}
		// The operator's shell is still open: none of the forged cuts reached the proxy's
		// handler, so nothing was revoked and nothing was terminated.
		fmt.Fprint(sh.stdin, "pwd\r")
		sh.waitFor("out:pwd")
		if got, _ := gatewayGetSession(t, gatewayURL, operatorToken, sess.ID)["status"].(string); got != "active" {
			t.Fatalf("the session after the forged cuts is %q, want active", got)
		}
	})

	t.Run("the same callers are let through where their rules allow it", func(t *testing.T) {
		// The refusals above would be worthless if everything were refused.
		for _, ok := range []struct {
			name, caller, url string
		}{
			{"operator tooling verifies the audit chain", mtls.AdminCLI, auditURL + "/audit/v1/verify-chain"},
			{"the Gateway lists accounts, on behalf of a vault admin", mtls.APIGateway, vaultURL + "/vault/v1/accounts?actorRoles=vault-admin"},
			{"any service answers health checks", mtls.SSHProxy, vaultURL + "/healthz"},
			{"the Gateway lists the waiting requests, on behalf of a user", mtls.APIGateway, brokerURL + "/sessions?status=pending_approval&callerId=" + operatorID + "&actorRoles=dba"},
			{"the Gateway reads a session, on behalf of its requester", mtls.APIGateway, brokerURL + "/sessions/" + sess.ID + "?callerId=" + operatorID},
		} {
			if status, raw := mustCall(t, p.clientAs(t, ok.caller), http.MethodGet, ok.url, nil); status != http.StatusOK {
				t.Errorf("%s: got %d %q", ok.name, status, raw)
			}
		}
		// Browser SFTP is off here: the proxy's own 503 says the Gateway passed the caller rules (ADR-0202).
		if status, raw := mustCall(t, p.clientAs(t, mtls.APIGateway), http.MethodGet, proxyURL+"/internal/v1/sftp", nil); status != http.StatusServiceUnavailable {
			t.Errorf("the Gateway attaches to browser SFTP: got %d %q, want the proxy's 503", status, raw)
		}
		status, raw := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": []string{"dba"}, "resource": "vault:account:" + accountID, "action": "read"})
		if status != http.StatusOK {
			t.Errorf("the recorder asks what a role may do: %d %q", status, raw)
		}
		// The Gateway is now an explicitly permitted Authorization workload for its public ABAC checks.
		status, raw = mustCall(t, p.clientAs(t, mtls.APIGateway), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": []string{"session-auditor"}, "resource": "session-alerts:all", "action": "session-alerts:read"})
		if status != http.StatusOK || !strings.Contains(raw, `"allowed":true`) {
			t.Errorf("Gateway alert permission check: %d %s", status, raw)
		}
		status, _ = mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": []string{"platform-admin"}, "resource": "session-alerts:all", "action": "session-alerts:read"})
		if status != http.StatusForbidden {
			t.Errorf("admin-cli must not ask Authorization check-access directly: %d", status)
		}
	})

	// ---------------------------------------------------------------------
	// A stolen scope token is worthless to anyone but the proxy it was minted for.
	// ---------------------------------------------------------------------
	t.Run("a scope token can be redeemed only by the SSH proxy's own identity", func(t *testing.T) {
		// The test plays the broker — it holds the real broker certificate — to obtain a token.
		broker := p.clientAs(t, mtls.SessionBroker)
		status, raw := mustCall(t, broker, http.MethodPost, vaultURL+"/vault/v1/authorize-scope",
			map[string]any{"session_id": "stolen-token-it", "privileged_account_id": accountID, "proxy_service_id": "ssh-proxy", "ttl_seconds": 60})
		if status != http.StatusOK || !strings.Contains(raw, "scope_token") {
			t.Fatalf("authorize-scope as the broker: %d %s", status, raw)
		}
		token := jsonField(t, raw, "scope_token")

		for _, thief := range []string{mtls.SessionBroker, mtls.CommandRecorder, mtls.APIGateway, mtls.AdminCLI} {
			// Each thief claims to be the proxy, in the body — the one thing a thief controls.
			status, raw := mustCall(t, p.clientAs(t, thief), http.MethodPost, vaultURL+"/vault/v1/fetch-credential",
				map[string]any{"scope_token": token, "calling_proxy_id": "ssh-proxy"})
			if status != http.StatusForbidden || raw != guardRefusal {
				t.Fatalf("%s redeeming a stolen token: %d %q", thief, status, raw)
			}
		}

		proxy := p.clientAs(t, mtls.SSHProxy)
		// The proxy's own certificate, but a body that names someone else: refused, and
		// the token is not burned by the attempt.
		status, raw = mustCall(t, proxy, http.MethodPost, vaultURL+"/vault/v1/fetch-credential",
			map[string]any{"scope_token": token, "calling_proxy_id": "some-other-proxy"})
		if status != http.StatusForbidden || raw == guardRefusal {
			t.Fatalf("a body claim that contradicts the certificate: %d %q (want the Vault's own 403)", status, raw)
		}
		// The proxy itself — the claim in the body is optional, the certificate is the proof.
		status, raw = mustCall(t, proxy, http.MethodPost, vaultURL+"/vault/v1/fetch-credential",
			map[string]any{"scope_token": token})
		if status != http.StatusOK || !strings.Contains(raw, "credential_material") {
			t.Fatalf("the proxy redeeming its token after all those attempts: %d %q — the token must have survived them", status, raw)
		}
		// And a token is single-use.
		if status, _ = mustCall(t, proxy, http.MethodPost, vaultURL+"/vault/v1/fetch-credential", map[string]any{"scope_token": token}); status == http.StatusOK {
			t.Fatal("a scope token was redeemed twice")
		}
	})

	// ---------------------------------------------------------------------
	// The client side: a service that is pointed at an impostor sends it nothing.
	// ---------------------------------------------------------------------
	t.Run("a broker whose vault address leads to an impostor sends it nothing", func(t *testing.T) {
		// The impostor holds a perfectly valid certificate — the recorder's — and
		// answers at the vault's place. Chain and address check out; the identity
		// does not, and the broker's client is pinned to "password-vault".
		leaf, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.CommandRecorder), pki.KeyFile(p.dir, mtls.CommandRecorder))
		if err != nil {
			t.Fatal(err)
		}
		var hits atomic.Int64
		impostor := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		impostor.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}, ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS13}
		impostor.StartTLS()
		t.Cleanup(impostor.Close)

		victim := startMTLSService(t, root, brokerBin, "18810", p, mtls.SessionBroker,
			"AUTHORIZATION_URL="+authzURL, "VAULT_URL="+impostor.URL, "AUDIT_URL="+auditURL, "SSH_PROXY_URL="+proxyURL)

		// The test plays the Gateway, which is the broker's only caller. Since ADR-0043 it is
		// creating the session that first asks the Vault (the account, before any scope): the
		// call that must never go astray.
		gw := p.clientAs(t, mtls.APIGateway)
		status, raw := mustCall(t, gw, http.MethodPost, victim.baseURL+"/sessions",
			map[string]any{"requestedBy": "u-operator", "actorRoles": []string{"dba"}, "targetAccountId": accountID,
				"protocol": "ssh", "justification": "it", "durationMinutes": 60})
		if status == http.StatusCreated || strings.Contains(raw, "ticket") {
			t.Fatalf("a session was created although the vault could not be reached as itself: %d %s", status, raw)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("the impostor received %d request(s): the broker sent a vault request to a service that is not the vault", n)
		}
		// The refusal is explained by the client's own identity check, not by a timeout
		// or a connection error that merely looks like one. Since ADR-0042 the cause is in
		// the broker's log — never in what its client reads.
		const pin = `answered as "command-recorder", expected "password-vault"`
		if status != http.StatusServiceUnavailable || strings.Contains(raw, pin) || strings.Contains(raw, impostor.URL) {
			t.Fatalf("the broker's client was told %d %q", status, raw)
		}
		waitUntil(t, 5*time.Second, "the identity pin to be in the broker's log", func() bool { return strings.Contains(victim.out.String(), pin) })
	})

	// Browser terminal through the same nine real services, this time with
	// INTERNAL_TLS=required on every service-to-service hop, including the
	// Gateway-to-SSH-Proxy WebSocket control channel.
	webSession, webStatus := gatewayCreateSession(t, gatewayURL, operatorToken, "forged-requester", []string{"platform-admin"}, accountID)
	if webStatus != http.StatusCreated {
		t.Fatalf("create mTLS web-terminal session: %d", webStatus)
	}
	connectReq, _ := http.NewRequest(http.MethodPost, gatewayURL+"/sessions/"+webSession.ID+"/connect", strings.NewReader(`{"transport":"web_terminal"}`))
	connectReq.Header.Set("Authorization", "Bearer "+operatorToken)
	connectReq.Header.Set("Content-Type", "application/json")
	connectResp, err := http.DefaultClient.Do(connectReq)
	if err != nil {
		t.Fatalf("mTLS web-terminal connect: %v", err)
	}
	if connectResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(connectResp.Body)
		connectResp.Body.Close()
		t.Fatalf("mTLS web-terminal connect: %d %s", connectResp.StatusCode, body)
	}
	var browserAttach struct {
		Attach   string `json:"attach"`
		AttachID string `json:"attachId"`
		Protocol string `json:"protocol"`
	}
	if err := json.NewDecoder(connectResp.Body).Decode(&browserAttach); err != nil {
		connectResp.Body.Close()
		t.Fatal(err)
	}
	cookies := connectResp.Cookies()
	connectResp.Body.Close()
	if browserAttach.Protocol != "ssh" || browserAttach.AttachID == "" || len(cookies) != 1 || cookies[0].Name != "ob_session_attach" || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatalf("mTLS browser attach response/cookie invalid: attach=%+v cookies=%+v", browserAttach, cookies)
	}
	ticketReq, _ := http.NewRequest(http.MethodPost, gatewayURL+"/sessions/"+webSession.ID+"/attach-ticket", strings.NewReader(`{"attachId":"`+browserAttach.AttachID+`"}`))
	ticketReq.Header.Set("Authorization", "Bearer "+operatorToken)
	ticketReq.AddCookie(cookies[0])
	ticketReq.Header.Set("Content-Type", "application/json")
	ticketResp, err := http.DefaultClient.Do(ticketReq)
	if err != nil {
		t.Fatalf("mTLS browser attach-ticket: %v", err)
	}
	if ticketResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(ticketResp.Body)
		ticketResp.Body.Close()
		t.Fatalf("mTLS browser attach-ticket: %d %s", ticketResp.StatusCode, body)
	}
	var browserTicket struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(ticketResp.Body).Decode(&browserTicket); err != nil {
		ticketResp.Body.Close()
		t.Fatal(err)
	}
	ticketResp.Body.Close()
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wsCancel()
	wsHeaders := make(http.Header)
	wsHeaders.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	wsHeaders.Set("Origin", gatewayURL)
	wsURL := "ws://127.0.0.1:18808" + browserAttach.Attach
	terminal, wsResponse, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: wsHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if err != nil {
		t.Fatalf("mTLS public browser WebSocket (response=%v): %v", wsResponse, err)
	}
	attachMessage, _ := json.Marshal(map[string]string{"type": "attach", "ticket": browserTicket.Ticket})
	if err := terminal.Write(wsCtx, websocket.MessageText, attachMessage); err != nil {
		t.Fatal(err)
	}
	msgType, ack, err := terminal.Read(wsCtx)
	if err != nil || msgType != websocket.MessageText || !strings.Contains(string(ack), `"type":"attached"`) {
		t.Fatalf("mTLS browser attach ack: type=%v ack=%q err=%v\n--- SSH PROXY ---\n%s\n--- BROKER ---\n%s\n--- GATEWAY ---\n%s", msgType, ack, err, sshProxyProc.out.String(), brokerProc.out.String(), gatewayProc.out.String())
	}
	if err := terminal.Write(wsCtx, websocket.MessageBinary, []byte("whoami\r")); err != nil {
		t.Fatal(err)
	}
	gotWebOutput := false
	for !gotWebOutput {
		msgType, data, err := terminal.Read(wsCtx)
		if err != nil {
			t.Fatalf("mTLS browser PTY output: %v", err)
		}
		if msgType == websocket.MessageBinary && strings.Contains(string(data), "out:whoami") {
			gotWebOutput = true
		}
	}
	terminateReq, _ := http.NewRequest(http.MethodDelete, gatewayURL+"/sessions/"+webSession.ID, nil)
	terminateReq.Header.Set("Authorization", "Bearer "+operatorToken)
	terminateResp, err := http.DefaultClient.Do(terminateReq)
	if err != nil {
		t.Fatalf("terminate mTLS browser session: %v", err)
	}
	terminateBody, _ := io.ReadAll(terminateResp.Body)
	terminateResp.Body.Close()
	if terminateResp.StatusCode != http.StatusOK {
		t.Fatalf("terminate mTLS browser session: %d %s", terminateResp.StatusCode, terminateBody)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closeCancel()
	for {
		if _, _, err := terminal.Read(closeCtx); err != nil {
			if closeCtx.Err() != nil {
				t.Fatal("mTLS browser WebSocket stayed open after session termination")
			}
			break
		}
	}
	_ = terminal.Close(websocket.StatusNormalClosure, "mTLS session terminated")

}
