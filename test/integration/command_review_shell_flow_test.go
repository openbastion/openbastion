package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// TestCommandReviewFlow_ARealBashWaitsForAnotherPerson is ADR-0228 (c2): an operator types at a real
// bash, the SSH proxy holds the Enter, and a second person decides through the public API. Every
// service is a real process under mutual TLS.
func TestCommandReviewFlow_ARealBashWaitsForAnotherPerson(t *testing.T) {
	root, pki := repoRoot(t), newTestPKI(t)
	bin := func(pkg, name string) string { return buildBinary(t, root, pkg, "creview2-"+name) }
	var mu sync.Mutex
	var notices []string
	channel := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		notices = append(notices, string(body))
	}))
	t.Cleanup(channel.Close)

	const authnURL, brokerURL = "https://127.0.0.1:20613", "https://127.0.0.1:20617"
	audit := startMTLSService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20611", pki, mtls.AuditService)
	authz := startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authz"), "20612", pki, mtls.Authorization,
		"AUDIT_URL="+audit.baseURL, "AUTHENTICATION_URL="+authnURL)
	authn := startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authn"), "20613", pki, mtls.Authentication,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	vault := startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "vault"), "20614", pki, mtls.PasswordVault,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	workflow := startMTLSService(t, root, bin("./services/access/workflow-service/cmd/workflow-service", "workflow"), "20615", pki, mtls.WorkflowService,
		"AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	recorder := startMTLSService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "recorder"), "20616", pki, mtls.CommandRecorder,
		"AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	proxy := startMTLSService(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "proxy"), "20618", pki, mtls.SSHProxy,
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL, "RECORDER_URL="+recorder.baseURL, "SESSION_BROKER_URL="+brokerURL,
		"RECORDING_POLICY=required", "SSH_PORT=20619", "SSH_PUBLIC_ENDPOINT=127.0.0.1:20619")
	broker := startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "broker"), "20617", pki, mtls.SessionBroker,
		"AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"WORKFLOW_SERVICE_URL="+workflow.baseURL, "SSH_PROXY_URL="+proxy.baseURL, "BREAKGLASS_NOTIFY_URL="+channel.URL)
	// Both applications, when they are built, for the screens of the review (c3).
	adminUI, portal := filepath.Join(root, "web", "admin-ui", "dist"), filepath.Join(root, "web", "user-portal", "dist")
	screens := []string{"ADMIN_UI_DIR=" + adminUI, "USER_PORTAL_DIR=" + portal}
	for _, dir := range []string{adminUI, portal} {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
			screens = nil
		}
	}
	gateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "gateway"), "20610", append(pki.env(mtls.APIGateway,
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"WORKFLOW_SERVICE_URL="+workflow.baseURL, "AUDIT_URL="+audit.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL, "CLIENT_LOGIN_BURST=50", "CLIENT_REQUEST_BURST=1000"), screens...)...)

	const account, secret = "acc_review_shell", "bash-target-secret"
	target, home := startBashTargetSSHServer(t, secret)
	admin := pki.clientAs(t, mtls.AdminCLI)
	login := func(name, role string) string {
		t.Helper()
		mtlsCreateUser(t, admin, authn.baseURL, name, name+"-long-password", strings.Split(role, ","))
		token, status := gatewayLogin(t, gateway.baseURL, name, name+"-long-password")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", name, status)
		}
		return token
	}
	adminToken := login("rshell-admin", "platform-admin,vault-admin")
	for _, p := range [][3]string{
		{"rshell-vault", "vault-admin", "vault:account-admin:*"},
		{"rshell-open", "dba", "vault:account:" + account},
		{"rshell-own", "dba", "command-review:account:" + account},
		{"rshell-oncall", "sre", "command-review:account:" + account},
		{"rshell-audit", "auditor", "audit:journal:all"},
	} {
		if got := gatewayCreatePolicy(t, gateway.baseURL, adminToken, p[0], p[1], p[2], "allow", ""); got != http.StatusCreated {
			t.Fatalf("policy %s: %d", p[0], got)
		}
	}
	if got := gatewayOnboardAccount(t, gateway.baseURL, adminToken, account, "review shell", "root", target, secret); got != http.StatusCreated {
		t.Fatalf("onboard: %d", got)
	}
	if code, _, answer := rawRequest(t, http.MethodPut, gateway.baseURL+"/vault/accounts/"+account+"/command-policy", adminToken,
		`{"commandPolicy":{"rules":[{"command":"touch","outcome":"review"}],"otherwise":"allow"}}`); code != http.StatusOK {
		t.Fatalf("a policy with a review: %d %s", code, answer)
	}
	holder, oncall, auditor, stranger := login("rshell-holder", "dba"), login("rshell-oncall", "sre"), login("rshell-auditor", "auditor"), login("rshell-stranger", "nothing")
	connect := func() (string, *shell) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gateway.baseURL, holder, "", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("create: %d", status)
		}
		endpoint, ticket, status := gatewayConnect(t, gateway.baseURL, holder, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		sh := openShell(t, endpoint, ticket)
		sh.waitFor("ready> ")
		return sess.ID, sh
	}
	typeKeys := func(sh *shell, keys ...string) {
		t.Helper()
		for _, k := range keys {
			if _, err := io.WriteString(sh.stdin, k); err != nil {
				t.Fatal(err)
			}
			time.Sleep(350 * time.Millisecond)
		}
	}
	made := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, name))
		return err == nil
	}
	appears := func(name string) {
		t.Helper()
		waitUntil(t, 10*time.Second, name+" to be made", func() bool { return made(name) })
	}
	says := func(sh *shell, text string, times int) {
		t.Helper()
		waitUntil(t, 10*time.Second, fmt.Sprintf("%q, %d times", text, times), func() bool { return strings.Count(sh.output(), text) >= times })
		time.Sleep(350 * time.Millisecond) // what follows a refusal at once is dropped
	}
	type review struct {
		ID, SessionID, AccountID, Program, Status string
		Revision                                  int
		Lines                                     []string
	}
	pending := func(token string) []review {
		t.Helper()
		code, _, raw := rawRequest(t, http.MethodGet, gateway.baseURL+"/command-reviews", token, "")
		var list struct{ Items []review }
		if code != http.StatusOK || json.Unmarshal([]byte(raw), &list) != nil {
			t.Fatalf("list: %d %s", code, raw)
		}
		return list.Items
	}
	waiting := func() review {
		t.Helper()
		var got []review
		waitUntil(t, 10*time.Second, "a review to wait", func() bool { got = pending(oncall); return len(got) == 1 })
		return got[0]
	}
	decide := func(token string, r review, decision string, want int) {
		t.Helper()
		if code, _, raw := rawRequest(t, http.MethodPost, gateway.baseURL+"/command-reviews/"+r.ID+"/"+decision, token, `{"revision":1}`); code != want {
			t.Fatalf("%s: %d %s, want %d", decision, code, raw, want)
		}
	}
	stop := func(p *mtlsProc) { _ = p.cmd.Process.Kill(); _, _ = p.cmd.Process.Wait() }

	id, sh := connect()
	typeKeys(sh, "touch approved # REVIEWED-LINE-MARKER", "\r")
	r := waiting()
	if r.SessionID != id || r.AccountID != account || r.Program != "touch" || r.Status != "pending" || len(r.Lines) != 0 {
		t.Errorf("the list says %+v", r)
	}
	for name, token := range map[string]string{"the holder, who has the right": holder, "a stranger": stranger} {
		if got := pending(token); len(got) != 0 {
			t.Errorf("%s sees %+v", name, got)
		}
		if code, _, _ := rawRequest(t, http.MethodGet, gateway.baseURL+"/command-reviews/"+r.ID, token, ""); code != http.StatusNotFound {
			t.Errorf("%s reads it: %d", name, code)
		}
		decide(token, r, "approve", http.StatusNotFound)
	}
	code, _, raw := rawRequest(t, http.MethodGet, gateway.baseURL+"/command-reviews/"+r.ID, oncall, "")
	var shown review
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &shown) != nil || len(shown.Lines) != 1 || shown.Lines[0] != "touch approved # REVIEWED-LINE-MARKER" {
		t.Fatalf("the reviewer reads %d %s", code, raw)
	}
	typeKeys(sh, "touch ahead\r")
	if made("approved") {
		t.Fatal("the line ran before anyone approved it")
	}
	decide(oncall, r, "approve", http.StatusOK)
	appears("approved")
	typeKeys(sh, "\r", "mkdir after\r")
	appears("after")
	if made("ahead") {
		t.Error("what was typed while the line waited ran")
	}
	waitUntil(t, 5*time.Second, "the notification", func() bool { mu.Lock(); defer mu.Unlock(); return len(notices) == 1 })
	if mu.Lock(); !strings.Contains(notices[0], `"command_review.requested"`) || !strings.Contains(notices[0], `"touch"`) || strings.Contains(notices[0], "MARKER") {
		t.Errorf("the channel reads %s", notices[0])
	}
	mu.Unlock()

	typeKeys(sh, "touch rejected\r")
	decide(oncall, waiting(), "reject", http.StatusOK)
	says(sh, "it was rejected", 1)
	typeKeys(sh, "touch dropped\r")
	r = waiting()
	typeKeys(sh, "\x03")
	says(sh, "you gave it up", 1)
	waitUntil(t, 10*time.Second, "the review to be over", func() bool { return len(pending(oncall)) == 0 })
	decide(oncall, r, "approve", http.StatusConflict)

	// The same decisions on the screens: approved in the User Portal, rejected in the Admin UI. The
	// line is on neither page before it is asked for.
	t.Run("on the screens", func(t *testing.T) {
		chrome := findChrome()
		if chrome == "" || screens == nil {
			t.Skip("no Chrome, or the applications are not built (make ui-build)")
		}
		for _, screen := range []struct{ name, path, line, done string }{
			{"portal", "/portal/approvals", "touch from-portal # " + strings.Repeat("x", 90), "Commande approuvée sur " + account},
			{"admin", "/ui/sessions/commands", "touch from-admin # " + strings.Repeat("x", 90), "Commande rejetée sur " + account},
		} {
			refused := strings.Count(sh.output(), "it was rejected")
			page := startHeadlessChrome(t, chrome)
			page.dump = os.Getenv("COMMAND_REVIEW_BROWSER_DUMP")
			page.viewport(1280, 1000)
			page.call("Page.navigate", map[string]any{"url": gateway.baseURL + screen.path})
			page.signIn("rshell-oncall", "rshell-oncall-long-password")
			page.waitTrue("an empty list", `document.body.innerText.includes("Aucune commande ne vous attend.")`, 20*time.Second)
			typeKeys(sh, screen.line+"\r")
			page.waitTrue("the waiting command, without a reload", `document.body.innerText.includes("Ligne avec touch")`, 20*time.Second)
			if string(page.eval(fmt.Sprintf(`document.documentElement.innerHTML.includes(%q)`, screen.line))) != "false" {
				t.Errorf("%s: the line is on the page before it is read", screen.name)
			}
			page.clickButton("Lire la ligne")
			page.waitTrue("the line", fmt.Sprintf(`[...document.querySelectorAll('[data-slot="command-reviews"] li code')].some((c) => c.innerText === %q)`, screen.line), 10*time.Second)
			page.screenshot(page.dump, "command-review-"+screen.name+".png")
			// On a phone, the line wraps: what is cut or needs a sideways scroll is not read.
			page.viewport(390, 1000)
			page.waitTrue("the line within the width of a phone", `(() => { const c = document.querySelector('[data-slot="command-reviews"] li code').getBoundingClientRect();
				return c.left >= 0 && c.right <= 390 && document.documentElement.scrollWidth <= 390; })()`, 5*time.Second)
			page.screenshot(page.dump, "command-review-"+screen.name+"-390.png")
			if screen.name == "portal" {
				page.clickButton("Approuver")
				page.clickButton("Approuver la ligne")
			} else {
				page.clickButton("Rejeter")
			}
			page.waitTrue("the decision", fmt.Sprintf(`document.body.innerText.includes(%q)`, screen.done), 10*time.Second)
			if screen.name == "portal" {
				appears("from-portal")
				time.Sleep(350 * time.Millisecond)
			} else {
				says(sh, "it was rejected", refused+1)
			}
		}
		if made("from-admin") {
			t.Error("a line rejected on the screen ran")
		}
	})

	// The session is ended by somebody else while its line waits, then the line is approved.
	cutID, cut := connect()
	typeKeys(cut, "touch cut\r")
	r = waiting()
	if code, _, raw := rawRequest(t, http.MethodDelete, gateway.baseURL+"/sessions/"+cutID, holder, ""); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("terminate: %d %s", code, raw)
	}
	cut.waitClosed()
	if code, _, _ := rawRequest(t, http.MethodPost, gateway.baseURL+"/command-reviews/"+r.ID+"/approve", oncall, `{"revision":1}`); code == http.StatusOK {
		t.Error("a line of a session that is over is approved")
	}

	refusals := func(session string) (n int) {
		code, _, raw := rawRequest(t, http.MethodGet, gateway.baseURL+"/audit/events?pageSize=100", auditor, "")
		var page struct {
			Items []struct{ Action, ResourceID string }
		}
		if code != http.StatusOK || json.Unmarshal([]byte(raw), &page) != nil {
			t.Fatalf("the journal: %d %s", code, raw)
		}
		for _, e := range page.Items {
			if e.Action == "session.command_refused" && e.ResourceID == session {
				n++
			}
		}
		return n
	}
	waitUntil(t, 5*time.Second, "the refusals in the journal", func() bool { return refusals(id) == 2 && refusals(cutID) == 1 })

	// Without the Workflow Service, a line that waits stays, and a new one is refused; without the
	// Session Broker too.
	typeKeys(sh, "\r", "touch waits\r")
	waiting()
	stop(workflow)
	time.Sleep(2500 * time.Millisecond) // two claims at least
	if strings.Contains(sh.output(), "could not be read") {
		t.Error("the line is given up at the first claim without an answer")
	}
	typeKeys(sh, "\x03")
	says(sh, "you gave it up", 2)
	time.Sleep(3 * time.Second) // the Broker is told three times, in vain, before the next review
	typeKeys(sh, "touch unasked\r")
	says(sh, "could not be asked for", 1)
	time.Sleep(3 * time.Second)
	stop(broker)
	typeKeys(sh, "\r", "touch alone\r")
	says(sh, "could not be asked for", 2)
	typeKeys(sh, "\r", "mkdir still\r")
	appears("still")

	for _, name := range []string{"ahead", "rejected", "dropped", "cut", "waits", "unasked", "alone"} {
		if made(name) {
			t.Errorf("%q ran", name)
		}
	}
	for name, p := range map[string]*mtlsProc{"proxy": proxy, "broker": broker, "workflow": workflow, "recorder": recorder, "audit": audit, "authorization": authz} {
		if strings.Contains(p.out.String(), "REVIEWED-LINE-MARKER") {
			t.Errorf("the log of the %s has the line", name)
		}
	}
}
