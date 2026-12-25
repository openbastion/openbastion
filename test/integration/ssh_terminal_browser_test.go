package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The terminal pane numbered n, as the page names it, and what its terminal shows.
func terminalPane(n int) string {
	return fmt.Sprintf(`document.querySelector('[role="group"][aria-label="Volet %d"]')`, n)
}

func terminalPaneReady(n int) string {
	return terminalPane(n) + `?.dataset.phase === "ready"`
}

func terminalPaneShows(n int, text string) string {
	said, _ := json.Marshal(text)
	return fmt.Sprintf(`!!%s?.querySelector(".xterm-rows")?.textContent.includes(%s)`, terminalPane(n), said)
}

// typeLine types a line of lower case letters and Enter with the keyboard, where the focus is.
func typeLine(page *cdpPage, line string) {
	page.t.Helper()
	for _, c := range line {
		up := strings.ToUpper(string(c))
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "Key" + up, "key": string(c), "text": string(c), "windowsVirtualKeyCode": int(up[0])})
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Key" + up, "key": string(c), "windowsVirtualKeyCode": int(up[0])})
	}
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "Enter", "key": "Enter", "text": "\r", "windowsVirtualKeyCode": 13})
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Enter", "key": "Enter", "windowsVirtualKeyCode": 13})
}

// pasteHere puts text in the browser's clipboard, then runs the browser's own paste command where the
// focus is: the page receives the event a person's paste gives it, not one made by a script.
func pasteHere(page *cdpPage, text string) {
	page.t.Helper()
	said, _ := json.Marshal(text)
	page.eval(`navigator.clipboard.writeText(` + string(said) + `).then(() => true)`)
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "code": "Insert", "key": "Insert", "windowsVirtualKeyCode": 45, "modifiers": 8, "commands": []string{"paste"}})
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Insert", "key": "Insert", "windowsVirtualKeyCode": 45, "modifiers": 8})
}

// ADR-0201: tabs and panes of the web terminal, in Chromium, through the real Gateway, Broker, Vault,
// SSH proxy, Command Recorder and Audit Service, to an SSH server that says what it was sent.
func TestSSHWebTerminal_TabsAndPanesInAHeadlessBrowser_AcrossRealProcesses(t *testing.T) {
	portal, chrome := os.Getenv("OPENBASTION_TERMINAL_UI_DIR"), findChrome()
	if portal == "" || chrome == "" {
		if os.Getenv("OPENBASTION_TERMINAL_BROWSER_REQUIRED") != "" {
			t.Fatalf("the terminal browser test needs OPENBASTION_TERMINAL_UI_DIR (%q) and Chrome (%q)", portal, chrome)
		}
		t.Skip("OPENBASTION_TERMINAL_UI_DIR (make ui-build-terminal) or Chrome is missing")
	}
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-0201-ui") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20461")
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20462")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20463", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20464",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	recorder := startService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20465",
		"AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy"), "20466", "20467",
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL, "PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL,
		"RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT=localhost:20467")
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20468",
		"AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20466")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20469",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL,
		"PASSWORD_VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"SESSION_ACTION_BURST=100", "SESSION_ACTION_RATE_PER_MINUTE=600", "USER_PORTAL_DIR="+portal,
		"WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "OPENBASTION_ENV=test")

	var mu sync.Mutex
	var got []string
	const secret = "terminal-ui-target-secret"
	target := startObservedInteractiveTargetSSHServer(t, secret, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, line)
	})
	received := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
	platform := []string{"platform-admin"}
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "vault:account-admin:*", "allow")
	authCreateUser(t, authn.baseURL, "terminal-user", "terminal-user", "terminal-password-123", []string{"operator"})
	token, status := gatewayLogin(t, gw.baseURL, "terminal-user", "terminal-password-123")
	if status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	sessions := map[string]string{}
	for _, account := range []string{"acc_term_web", "acc_term_db"} {
		onboardAccountFull(t, vault.baseURL, account, account, "root", target, secret, []string{"vault-admin"})
		authzCreatePolicy(t, authz.baseURL, platform, "operator", "vault:account:"+account, "allow")
		session, status := gatewayCreateSession(t, gw.baseURL, token, "", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("session on %s: %d", account, status)
		}
		sessions[account] = session.ID
	}
	web, db := sessions["acc_term_web"], sessions["acc_term_db"]

	page := startHeadlessChrome(t, chrome)
	page.dump = os.Getenv("TERMINAL_BROWSER_DUMP")
	page.viewport(1400, 1000)
	page.call("Browser.grantPermissions", map[string]any{"origin": gw.baseURL, "permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}})
	page.call("Page.navigate", map[string]any{"url": gw.baseURL + "/portal/sessions/" + web + "/terminal"})
	page.waitTrue("the portal's login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	page.enterCredentials("terminal-user", "terminal-password-123")
	page.waitTrue("the first pane", terminalPaneReady(1), 30*time.Second)

	t.Run("two panes are two shells, and the keyboard is where the page says", func(t *testing.T) {
		typeLine(page, "un")
		page.waitTrue("the first shell's answer", terminalPaneShows(1, "out:un"), 10*time.Second)
		page.clickButton("Ajouter un volet")
		page.waitTrue("the second pane", terminalPaneReady(2), 20*time.Second)
		typeLine(page, "deux")
		page.waitTrue("the second shell's answer", terminalPaneShows(2, "out:deux"), 10*time.Second)
		if string(page.eval(terminalPaneShows(1, "deux")+` || `+terminalPaneShows(2, "out:un"))) != "false" {
			t.Error("a pane shows what the other one received")
		}
		if focused := string(page.eval(`[...document.querySelectorAll('[role="group"][data-focused="true"]')].map((p) => p.getAttribute("aria-label")).join()`)); focused != `"Volet 2"` {
			t.Errorf("the pane said to have the keyboard: %s", focused)
		}
		page.screenshot(page.dump, "terminal-two-panes.png")
	})

	t.Run("a paste of several lines waits for the person", func(t *testing.T) {
		before := received()
		pasteHere(page, "ligne-a\nligne-b\n")
		page.waitTrue("the confirmation", `document.querySelector('[role="alertdialog"]')?.innerText.includes("Coller 2 lignes ?") === true`, 10*time.Second)
		time.Sleep(500 * time.Millisecond)
		if after := received(); len(after) != len(before) {
			t.Fatalf("the target received %q before the confirmation", after[len(before):])
		}
		page.screenshot(page.dump, "terminal-paste.png")
		page.eval(`[...document.querySelectorAll('[role="alertdialog"] button')].find((b) => b.innerText.trim() === "Coller").click(), true`)
		page.waitTrue("both lines run", terminalPaneShows(2, "out:ligne-b"), 10*time.Second)
		if after := received()[len(before):]; !slices.Equal(after, []string{"ligne-a", "ligne-b"}) {
			t.Errorf("the target received %q", after)
		}
		pasteHere(page, "simple")
		page.waitTrue("a plain line pasted at once", terminalPaneShows(2, "$ simple"), 10*time.Second)
		if string(page.eval(`!!document.querySelector('[role="alertdialog"]')`)) != "false" {
			t.Error("a plain line asks for a confirmation")
		}
		typeLine(page, "")
	})

	// The portal's policy (style-src 'self') ignores the style elements and attributes xterm writes: without
	// their copy through the CSSOM, the text is in the page's color on the terminal's background.
	t.Run("the text is in the terminal's colors under the Gateway's own policy", func(t *testing.T) {
		rows := terminalPane(2) + `.querySelector(".xterm-rows")`
		if got := evalString(t, page, `(() => { const s = document.createElement("style"); s.textContent = "body { --policy-probe: open }"; document.head.append(s);
			const v = getComputedStyle(document.body).getPropertyValue("--policy-probe"); s.remove(); return v; })()`); got != "" {
			t.Fatal("the page applies an inline style element: this subtest proves nothing")
		}
		if got := evalString(t, page, `(() => { const s = getComputedStyle(`+rows+`); return [s.color, s.whiteSpace, s.fontSize].join(" "); })()`); got != "rgb(230, 237, 243) pre 13px" {
			t.Errorf("the terminal's rows are drawn in %q", got)
		}
		pasteHere(page, "\x1b[38;2;255;120;0morange\x1b[0m\n")
		page.waitTrue("the confirmation", `!!document.querySelector('[role="alertdialog"]')`, 10*time.Second)
		page.eval(`[...document.querySelectorAll('[role="alertdialog"] button')].find((b) => b.innerText.trim() === "Coller").click(), true`)
		page.waitTrue("a color asked for by the program", `[...`+rows+`.querySelectorAll("span")].some((s) => s.textContent.includes("orange") && getComputedStyle(s).color === "rgb(255, 120, 0)")`, 10*time.Second)
		page.screenshot(page.dump, "terminal-colors.png")
	})

	t.Run("a long paste crosses the Gateway in several frames", func(t *testing.T) {
		long := strings.Repeat("é", 40_000) // 80,000 bytes, on an odd limit for two-byte characters
		pasteHere(page, long+"\nfin\n")
		page.waitTrue("the confirmation", `!!document.querySelector('[role="alertdialog"]')`, 10*time.Second)
		page.eval(`[...document.querySelectorAll('[role="alertdialog"] button')].find((b) => b.innerText.trim() === "Coller").click(), true`)
		waitUntil(t, 30*time.Second, "the whole paste at the target", func() bool { lines := received(); return len(lines) > 1 && lines[len(lines)-1] == "fin" })
		if lines := received(); lines[len(lines)-2] != long {
			t.Errorf("the long line arrived with %d bytes, want %d", len(lines[len(lines)-2]), len(long))
		}
		if string(page.eval(terminalPaneReady(2))) != "true" {
			t.Error("the pane did not survive the paste")
		}
	})

	t.Run("a tab opens from the person's own sessions, and the others stay connected", func(t *testing.T) {
		page.clickButton("+ Nouvel onglet")
		page.waitTrue("the other session", `!!document.querySelector("#portal-terminal-picker li button")`, 10*time.Second)
		if offered := string(page.eval(`[...document.querySelectorAll("#portal-terminal-picker li code")].map((c) => c.textContent).join()`)); offered != fmt.Sprintf("%q", db) {
			t.Errorf("offered %s, want only %s", offered, db)
		}
		page.eval(`document.querySelector("#portal-terminal-picker li button").click(), true`)
		page.waitTrue("the other session's pane", `location.pathname.includes("`+db+`") && `+terminalPaneReady(1), 20*time.Second)
		if tabs := string(page.eval(`[...document.querySelectorAll('[role="tab"][data-session]')].map((b) => b.innerText.trim()).join()`)); tabs != `"acc_term_web (2 volets),acc_term_db"` {
			t.Errorf("the tabs are named %s", tabs)
		}
		typeLine(page, "trois")
		page.waitTrue("the other session's answer", terminalPaneShows(1, "out:trois"), 10*time.Second)

		page.eval(`document.querySelector('nav button[aria-label="Accueil"]').click(), true`)
		page.waitTrue("the notice of the open terminals", `document.body.innerText.includes("2 terminaux SSH restent ouverts")`, 10*time.Second)
		page.screenshot(page.dump, "terminal-elsewhere.png")
		page.clickButton("Revenir au terminal")
		page.waitTrue("the same terminal, as it was", terminalPaneShows(1, "out:trois"), 10*time.Second)
		page.eval(`document.querySelector('[role="tab"][data-session="` + web + `"]').focus(), true`)
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "Enter", "key": "Enter", "text": "\r", "windowsVirtualKeyCode": 13})
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Enter", "key": "Enter", "windowsVirtualKeyCode": 13})
		page.waitTrue("the first tab's panes, as they were", terminalPaneReady(1)+` && `+terminalPaneReady(2)+` && `+terminalPaneShows(2, "out:fin"), 10*time.Second)
	})

	t.Run("on a narrow screen the panes are one above the other, inside the page", func(t *testing.T) {
		page.viewport(400, 900)
		page.waitTrue("the panes stacked", `(() => { const [a, b] = [`+terminalPane(1)+`, `+terminalPane(2)+`].map((p) => p.getBoundingClientRect());
			return b.top >= a.bottom && a.left >= 0 && a.right <= innerWidth && b.right <= innerWidth && document.documentElement.scrollWidth <= innerWidth; })()`, 10*time.Second)
		page.screenshot(page.dump, "terminal-narrow.png")
		page.viewport(1400, 1000)
	})

	t.Run("nothing axe finds in the terminals", func(t *testing.T) {
		injectPortalAxe(t, page, root)
		if found := evalString(t, page, `(async () => { const found = await axe.run(document.querySelector('section[aria-labelledby="portal-terminal-title"]'));
			return JSON.stringify(found.violations.map((v) => [v.id, v.nodes.map((n) => n.target + " " + n.failureSummary)])); })()`); found != "[]" {
			t.Errorf("accessibility: %s", found)
		}
	})

	t.Run("Terminer cuts every pane of the session, and only of that one", func(t *testing.T) {
		page.clickButton("Terminer la session")
		page.waitTrue("the confirmation", `document.querySelector('[role="alertdialog"]')?.innerText.includes("ses 2 volets sont coupés") === true`, 10*time.Second)
		if s := gatewayGetSession(t, gw.baseURL, token, web); s["status"] != "active" {
			t.Fatalf("the session before the confirmation: %v", s["status"])
		}
		page.eval(`[...document.querySelectorAll('[role="alertdialog"] button')].find((b) => b.innerText.trim() === "Terminer").click(), true`)
		page.waitTrue("the other tab alone", `document.querySelectorAll('[role="tab"][data-session]').length === 1 && location.pathname.includes("`+db+`")`, 15*time.Second)
		if s := gatewayGetSession(t, gw.baseURL, token, web); s["status"] != "terminated" {
			t.Errorf("the session after the confirmation: %v", s["status"])
		}
		page.waitTrue("the other session, untouched", terminalPaneReady(1), 5*time.Second)
	})

	t.Run("a session ended elsewhere closes its pane, says so, and is not reconnected", func(t *testing.T) {
		if code, _, body := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+db, token, ""); code != http.StatusOK {
			t.Fatalf("end: %d %s", code, body)
		}
		page.waitTrue("the reason", `document.body.innerText.includes("La session est terminée : le terminal est fermé.")`, 15*time.Second)
		if string(page.eval(`[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Rouvrir")`)) != "false" {
			t.Error("an ended session is offered again")
		}
	})
}
