package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// TestCommandReviewFlow is the review of a command line (ADR-0228 (c1)) between real processes under
// mutual TLS: the test holds the identities of the SSH proxy, which has the line, and of the Gateway,
// which speaks for the people. TestCommandReviewFlow_ARealBashWaitsForAnotherPerson has the real ones.
func TestCommandReviewFlow(t *testing.T) {
	root, pki := repoRoot(t), newTestPKI(t)
	bin := func(pkg, name string) string { return buildBinary(t, root, pkg, "creview-"+name) }
	audit := startMTLSService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20601", pki, mtls.AuditService)
	const authnURL = "https://127.0.0.1:20603"
	authz := startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authz"), "20602", pki, mtls.Authorization,
		"AUDIT_URL="+audit.baseURL, "AUTHENTICATION_URL="+authnURL)
	authn := startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authn"), "20603", pki, mtls.Authentication,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	vault := startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "vault"), "20604", pki, mtls.PasswordVault,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	workflowEnv := []string{"AUTHENTICATION_URL=" + authn.baseURL, "AUTHORIZATION_URL=" + authz.baseURL, "AUDIT_URL=" + audit.baseURL}
	if dsn := os.Getenv("TEST_DATABASE_URL"); dsn != "" {
		workflowEnv = append(workflowEnv, "DATABASE_URL="+dsn)
	}
	workflow := startMTLSService(t, root, bin("./services/access/workflow-service/cmd/workflow-service", "workflow"), "20605", pki, mtls.WorkflowService, workflowEnv...)
	recorder := startMTLSService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "recorder"), "20606", pki, mtls.CommandRecorder,
		"AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	broker := startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "broker"), "20607", pki, mtls.SessionBroker,
		"AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL, "WORKFLOW_SERVICE_URL="+workflow.baseURL)
	gateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "gateway"), "20608", pki.env(mtls.APIGateway,
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"WORKFLOW_SERVICE_URL="+workflow.baseURL, "AUDIT_URL="+audit.baseURL, "CLIENT_LOGIN_BURST=50", "CLIENT_REQUEST_BURST=500")...)

	const accountID = "acc_reviewed"
	admin := pki.clientAs(t, mtls.AdminCLI)
	login := func(name, role string) (token, id string) {
		t.Helper()
		mtlsCreateUser(t, admin, authn.baseURL, name, name+"-long-password", strings.Split(role, ","))
		token, status := gatewayLogin(t, gateway.baseURL, name, name+"-long-password")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", name, status)
		}
		return token, userIDOf(t, token)
	}
	adminToken, _ := login("creview-admin", "platform-admin,vault-admin")
	for _, p := range [][3]string{
		{"creview-vault", "vault-admin", "vault:account-admin:*"},
		{"creview-open", "dba", "vault:account:" + accountID},
		// The holder has the right too: it is not what keeps them out.
		{"creview-own", "dba", "command-review:account:" + accountID},
		{"creview-oncall", "sre", "command-review:account:" + accountID},
		// To approve the sessions of this account is not to read what is typed there.
		{"creview-sessions", "change-manager", "session-approve:account:" + accountID},
	} {
		if got := gatewayCreatePolicy(t, gateway.baseURL, adminToken, p[0], p[1], p[2], "allow", ""); got != http.StatusCreated {
			t.Fatalf("policy %s: %d", p[0], got)
		}
	}
	if got := gatewayOnboardAccount(t, gateway.baseURL, adminToken, accountID, "reviewed", "root", "127.0.0.1", "not-a-real-secret"); got != http.StatusCreated {
		t.Fatalf("onboard: %d", got)
	}
	holderToken, holder := login("creview-holder", "dba")
	_, oncall := login("creview-oncall", "sre")
	_, approver := login("creview-approver", "change-manager")
	sess, status := gatewayCreateSession(t, gateway.baseURL, holderToken, "", nil, accountID)
	if status != http.StatusCreated {
		t.Fatalf("session: %d", status)
	}

	proxy, front := pki.clientAs(t, mtls.SSHProxy), pki.clientAs(t, mtls.APIGateway)
	do := func(c *http.Client, method, target string, body any, want int) map[string]any {
		t.Helper()
		status, raw := mustCall(t, c, method, target, body)
		if status != want {
			t.Fatalf("%s %s: %d %s, want %d", method, target, status, raw, want)
		}
		var out map[string]any
		_ = json.Unmarshal([]byte(raw), &out)
		return out
	}
	const secretLine = "reboot --token=REVIEWED-LINE-MARKER"
	run := time.Now().UnixNano()
	reviewID := func(n int) string { return fmt.Sprintf("%016x%016x", run, n) }
	internal, public := broker.baseURL+"/internal/v1/command-reviews", broker.baseURL+"/command-reviews"
	record := func(line string) int {
		t.Helper()
		out := do(proxy, "POST", recorder.baseURL+"/recorder/v1/command-entries", map[string]any{"entries": []map[string]any{
			{"session_id": sess.ID, "ts": time.Now().UTC(), "command": line}}}, http.StatusAccepted)
		last, _ := out["last_sequences"].(map[string]any)[sess.ID].(float64)
		return int(last)
	}
	ask := func(n, sequence, want int) {
		t.Helper()
		do(proxy, "POST", internal, map[string]any{"review_id": reviewID(n), "session_id": sess.ID, "rule": 1, "program": "reboot",
			"policy_sha256": strings.Repeat("ab", 32), "first_sequence": sequence, "last_sequence": sequence}, want)
	}
	claim := func(n int, want string) {
		t.Helper()
		if got := do(proxy, "POST", internal+"/"+reviewID(n)+"/claim", map[string]any{"session_id": sess.ID}, http.StatusOK)["status"]; got != want {
			t.Fatalf("claim: %v, want %s", got, want)
		}
	}
	decide := func(n int, who, decision string, want int) {
		t.Helper()
		do(front, "POST", public+"/"+reviewID(n)+"/"+decision, map[string]any{"decidedBy": who, "revision": 1}, want)
	}

	record("id")
	rank := record(secretLine)
	if rank != 2 {
		t.Fatalf("the line has rank %d", rank)
	}
	ask(1, rank, http.StatusAccepted)
	ask(2, rank, http.StatusConflict) // one line at a time
	claim(1, "pending")

	// Whoever has the right sees it, and neither the holder nor who approves sessions does.
	for who, sees := range map[string]bool{oncall: true, holder: false, approver: false} {
		items, _ := do(front, "GET", public+"?callerId="+url.QueryEscape(who), nil, http.StatusOK)["items"].([]any)
		if found := strings.Contains(fmt.Sprint(items), reviewID(1)); found != sees {
			t.Errorf("%s: in the list %v, want %v", who, found, sees)
		}
		want := http.StatusNotFound
		if sees {
			want = http.StatusOK
		}
		do(front, "GET", public+"/"+reviewID(1)+"?callerId="+url.QueryEscape(who), nil, want)
	}
	decide(1, holder, "approve", http.StatusNotFound)
	decide(1, approver, "approve", http.StatusNotFound)
	lines := func(first, last int, roles string, want int) string {
		t.Helper()
		out := do(front, "GET", fmt.Sprintf("%s/recorder/v1/sessions/%s/reviewed-lines?first=%d&last=%d&accountId=%s&callerId=%s&actorRoles=%s",
			recorder.baseURL, sess.ID, first, last, accountID, oncall, roles), nil, want)
		return fmt.Sprint(out["lines"])
	}
	if got := lines(rank, rank, "sre", http.StatusOK); got != "["+secretLine+"]" {
		t.Errorf("the reviewer reads %s", got)
	}
	lines(rank, rank, "change-manager", http.StatusForbidden)
	lines(rank, rank+1, "sre", http.StatusNotFound)

	// Every other identity is refused each route.
	for _, name := range []string{mtls.RDPVNCProxy, mtls.WorkflowService, mtls.AdminCLI} {
		other := pki.clientAs(t, name)
		do(other, "POST", internal+"/"+reviewID(1)+"/claim", map[string]any{"session_id": sess.ID}, http.StatusForbidden)
		do(other, "POST", public+"/"+reviewID(1)+"/approve", map[string]any{"decidedBy": oncall, "revision": 1}, http.StatusForbidden)
	}
	do(proxy, "POST", public+"/"+reviewID(1)+"/approve", map[string]any{"decidedBy": oncall, "revision": 1}, http.StatusForbidden)
	do(proxy, "POST", workflow.baseURL+"/internal/v1/approval-requests/"+reviewID(1)+"/consume", nil, http.StatusForbidden)

	decide(1, oncall, "approve", http.StatusOK)
	decide(1, oncall, "reject", http.StatusConflict)
	claim(1, "granted")
	claim(1, "expired")

	ask(3, rank, http.StatusAccepted)
	decide(3, oncall, "reject", http.StatusOK)
	claim(3, "rejected")

	ask(4, rank, http.StatusAccepted)
	do(proxy, "POST", internal+"/"+reviewID(4)+"/cancel", map[string]any{"session_id": sess.ID, "reason_code": "operator_abandoned"}, http.StatusNoContent)
	claim(4, "cancelled")

	// Approved, then the services stop one after the other: no answer lets the line go.
	ask(5, rank, http.StatusAccepted)
	decide(5, oncall, "approve", http.StatusOK)
	unanswered := func(what string) {
		t.Helper()
		do(proxy, "POST", internal+"/"+reviewID(5)+"/claim", map[string]any{"session_id": sess.ID}, http.StatusServiceUnavailable)
		if t.Failed() {
			t.Fatalf("without the %s", what)
		}
	}
	stop := func(p *mtlsProc) { _ = p.cmd.Process.Kill(); _, _ = p.cmd.Process.Wait() }
	stop(authn)
	unanswered("Authentication Service")
	ask(6, rank, http.StatusServiceUnavailable)
	stop(workflow)
	unanswered("Workflow Service")
	stop(audit)
	ask(7, rank, http.StatusServiceUnavailable)
	lines(rank, rank, "sre", http.StatusServiceUnavailable)

	// The line is in the recording, and in no log.
	for name, p := range map[string]*mtlsProc{"broker": broker, "workflow": workflow, "recorder": recorder, "audit": audit, "authorization": authz} {
		if strings.Contains(p.out.String(), "REVIEWED-LINE-MARKER") {
			t.Errorf("the log of the %s has the line", name)
		}
	}
}
