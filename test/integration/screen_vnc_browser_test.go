package integration_test

// A VNC screen through the Admin UI, in a real browser: the services of the screen flow on real
// processes, the built Admin UI served by the Gateway under its strict policy (ADMIN_UI_DIR), and
// a headless Chrome that logs in, finds the session on the Sessions page, opens its screen, sees
// the first frame, types a key that the target itself testifies to, and sees the screen end when
// the session is terminated. Then ADR-0133 in one piece: an operator with a second factor types a
// password through the page's button, and the target receives it. Last, the same screen from the
// User Portal (ADR-0162), when it is built: served by the same Gateway under /portal/, opened from
// "Mes sessions", a key typed through it, its end said in the portal's words. The VNC tests of screen_flow_test.go prove the protocol and its
// refusals through the public API; this one proves that the operator's page reaches them.
//
// The target is the real TigerVNC of the PostgreSQL CI job (OPENBASTION_VNC_TARGET, its X11 input
// oracle), or the fake RFB target of screen_flow_test.go without it. Skipped without
// TEST_DATABASE_URL (the Video Recorder), the built Admin UI (make ui-build), or a Chrome.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestScreenFlow_VNCInAHeadlessBrowser(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Video Recorder needs PostgreSQL")
	}
	root := repoRoot(t)
	ui := filepath.Join(root, "web", "admin-ui", "dist")
	if _, err := os.Stat(filepath.Join(ui, "index.html")); err != nil {
		if os.Getenv("OPENBASTION_SCREEN_BROWSER_REQUIRED") != "" {
			t.Fatalf("the Admin UI is required for the VNC browser test: %v", err)
		}
		t.Skip("the Admin UI is not built (make ui-build)")
	}
	chrome := findChrome()
	if chrome == "" {
		if os.Getenv("OPENBASTION_SCREEN_BROWSER_REQUIRED") != "" {
			t.Fatal("Chrome/Chromium is required for the VNC browser test")
		}
		t.Skip("no Chrome: set CHROME, or put google-chrome or chromium on PATH")
	}

	// The VNC target, real or fake: where it is, what it holds, its pin, and what it saw typed.
	const fakeSecret = "VNC-browser-42"
	var (
		address, user, secret string
		certPEM               []byte
		pin                   *pinnedTarget
		keys                  func() []uint32
	)
	if real := realVNCTargetFromEnv(t); real != nil {
		address, user, secret, certPEM, pin, keys = real.address, real.user, real.password, real.certPEM, real.pin(), real.keySequence
		t.Logf("the real VNC target at %s", address)
	} else {
		fake := newFakeRFBTarget(t, "vnc-target.test", fakeSecret)
		address, user, secret, certPEM, pin, keys = fake.address, "operator", fakeSecret, fake.certPEM, fake.pin(), fake.keySequence
		t.Logf("the fake RFB target at %s", address)
	}

	// The screen stack of the RDP flow serves VNC too: its acc_rdp is onboarded and never used.
	// The User Portal, when built, under the same Gateway (ADR-0075 § 7).
	gatewayEnv := []string{"ADMIN_UI_DIR=" + ui}
	portal := filepath.Join(root, "web", "user-portal", "dist")
	if _, err := os.Stat(filepath.Join(portal, "index.html")); err == nil {
		gatewayEnv = append(gatewayEnv, "USER_PORTAL_DIR="+portal)
	} else {
		if os.Getenv("OPENBASTION_SCREEN_BROWSER_REQUIRED") != "" {
			t.Fatalf("the User Portal is required for the multi-screen browser test: %v", err)
		}
		portal = ""
	}
	stack := startRDPScreenStack(t, root, dsn, rdpStackTarget{address: "127.0.0.1:9", pin: pin.fingerprint, serverName: pin.domain,
		user: "unused", password: "unused", certPEM: certPEM}, nil, gatewayEnv)
	status, raw := stack.api.call(stack.adminToken, http.MethodPost, "/vault/accounts", map[string]any{
		"id": "acc_vnc", "name": "acc_vnc", "username": user, "targetHost": address, "protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(secret),
	})
	if status != http.StatusCreated {
		t.Fatalf("onboarding the VNC account: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.adminToken, http.MethodPut, "/vault/accounts/acc_vnc/tls-pin", map[string]any{"tlsCertificateSha256": pin.fingerprint, "targetDomain": pin.domain})
	if status != http.StatusOK {
		t.Fatalf("pinning the VNC account: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.operatorToken, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": "acc_vnc", "protocol": "vnc", "justification": "VNC through the Admin UI", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("VNC session: %d %s", status, raw)
	}
	id := jsonField(t, raw, "id")

	dump := os.Getenv("VNC_BROWSER_DUMP")
	page := startHeadlessChrome(t, chrome)
	page.dump = dump
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": stack.gatewayURL + "/ui/"})
	page.signIn("rdp-operator", "op-password-123")
	page.showSession(id)
	page.openScreen()
	page.waitTrue("the first frame", `(() => { const c = document.querySelector("canvas.screen-canvas"); return !!c && !c.hidden && c.width > 0; })()`, 60*time.Second)
	if string(page.eval(screenEndedNotice)) == "true" {
		t.Fatal("the screen shows its end with its first frame")
	}
	// A VNC session has no Ctrl+Alt+Suppr: that button is RDP's.
	if string(page.eval(`[...document.querySelectorAll(".screen button")].some((b) => b.innerText.trim() === "Ctrl+Alt+Suppr")`)) == "true" {
		t.Fatal("the VNC screen offers Ctrl+Alt+Suppr")
	}
	page.eval(`document.querySelector("canvas.screen-canvas").scrollIntoView({ block: "center" }), true`)
	page.screenshot(dump, "vnc-browser-1-first-frame.png")

	// A key typed on the canvas, as a person does: focused by a click, then pressed. The target
	// says it received the keysym of "a" (0x61); the page holds nothing of it.
	var at []float64
	if err := json.Unmarshal(page.eval(`(() => { const c = document.querySelector("canvas.screen-canvas"); const r = c.getBoundingClientRect();
		const x = r.left + r.width / 2, y = r.top + r.height / 2; return document.elementFromPoint(x, y) === c ? [x, y] : null; })()`), &at); err != nil || len(at) != 2 {
		page.screenshot(dump, "vnc-browser-canvas-hidden.png")
		t.Fatalf("the canvas is not where the page shows it: %v %v", at, err)
	}
	page.clickAt(at[0], at[1])
	page.press(cdpKeyA)
	waitUntil(t, 15*time.Second, "the key typed in the page, received by the target", func() bool { return slices.Contains(keys(), 0x61) })

	// The session terminated: the proxy ends the screen, and the page says so.
	status, raw = stack.api.call(stack.operatorToken, http.MethodDelete, "/sessions/"+id, nil)
	if status/100 != 2 {
		t.Fatalf("terminate: %d %s", status, raw)
	}
	page.waitTrue("the screen's end, shown by the page", screenEndedNotice, 30*time.Second)
	page.screenshot(dump, "vnc-browser-2-ended.png")

	t.Run("an operator's password, from the page's button to the target (ADR-0133)", func(t *testing.T) {
		vncOperatorPasteInTheBrowser(t, stack, chrome, dump, keys)
	})

	t.Run("the same screen from the User Portal (ADR-0162)", func(t *testing.T) {
		if portal == "" {
			t.Skip("the User Portal is not built (make ui-build)")
		}
		vncScreenInThePortal(t, stack, chrome, dump, keys)
	})
	t.Run("two simultaneous screens in the User Portal (ADR-0197 increment 5)", func(t *testing.T) {
		if portal == "" {
			t.Skip("the User Portal is not built (make ui-build)")
		}
		vncTwoScreensInThePortal(t, stack, chrome, dump, keys, address, user, secret, pin)
	})
}

// vncScreenInThePortal is UP-05 in one piece (ADR-0162, increment 3): the built User Portal in
// Chrome, served by the Gateway under /portal/ with the policy of /ui/, the real services, the
// target. The requester signs in, opens the screen of their session from "Mes sessions", sees the
// first frame, types a key the target testifies to, and sees the end said in the portal's words
// when the session is terminated. The attach cookie the portal's connect lets land is what opens
// the socket: no token is in its URL, and the page cannot read the cookie.
func vncScreenInThePortal(t *testing.T, stack *rdpScreenStack, chrome, dump string, keys func() []uint32) {
	status, raw := stack.api.call(stack.operatorToken, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": "acc_vnc", "protocol": "vnc", "justification": "VNC through the User Portal", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("VNC session for the portal: %d %s", status, raw)
	}
	id := jsonField(t, raw, "id")
	defer func() { _, _ = stack.api.call(stack.operatorToken, http.MethodDelete, "/sessions/"+id, nil) }()

	page := startHeadlessChrome(t, chrome)
	page.dump = dump
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": stack.gatewayURL + "/portal/"})
	page.waitTrue("the portal's login form", `!!document.querySelector('input[autocomplete="username"]')`, 30*time.Second)
	page.fill(`input[autocomplete="username"]`, "rdp-operator")
	page.clickButton("Continuer") // the identifier, then the password (ADR-0165)
	page.waitTrue("the password step", `!!document.querySelector('input[autocomplete="current-password"]')`, 10*time.Second)
	page.fill(`input[autocomplete="current-password"]`, "op-password-123")
	page.clickButton("Se connecter")
	// The portal's sections: "Sessions", among the items of its navigation.
	sessions := `[...document.querySelectorAll('nav[aria-label="Rubriques"] button, nav[aria-label="Rubriques"] a')].find((b) => b.innerText.trim().split("\n")[0] === "Sessions")`
	page.waitTrue("the portal's sections", "!!"+sessions, 30*time.Second)
	page.eval(sessions + ".click(), true")
	open := `document.querySelector('button[aria-label="Ouvrir l\'écran de la session sur acc_vnc"]')`
	page.waitTrue("the session's screen button", "!!"+open, 20*time.Second)
	if n := string(page.eval(`document.querySelectorAll('button[aria-label^="Ouvrir l\'écran"]').length`)); n != "1" {
		page.screenshot(dump, "portal-vnc-buttons.png")
		t.Fatalf("%s screen buttons, want the one of the active session", n)
	}
	page.eval(open + ".click(), true")
	page.waitTrue("the first frame", `(() => { const c = document.querySelector("canvas.screen-canvas"); return !!c && !c.hidden && c.width > 0; })()`, 60*time.Second)
	if string(page.eval(screenEndedNotice)) == "true" {
		t.Fatal("the portal's screen shows its end with its first frame")
	}
	if got := evalString(t, page, `document.querySelector("#portal-screen-title")?.textContent ?? ""`); got != "Écran de la session sur acc_vnc" {
		page.screenshot(dump, "portal-vnc-title.png")
		t.Fatalf("the portal's screen heading: %s", got)
	}
	// The page holds neither the attach nor the token: the cookie is HttpOnly, and the only thing
	// kept is the theme, a preference (ADR-0075 § 6).
	if got := evalString(t, page, `JSON.stringify([document.cookie, sessionStorage.length, Object.keys(localStorage).filter((k) => k !== "openbastion.portal.theme")])`); got != `["",0,[]]` {
		t.Fatalf("the portal holds something it should not: %s", got)
	}
	page.eval(`document.querySelector("canvas.screen-canvas").scrollIntoView({ block: "center" }), true`)
	page.screenshot(dump, "portal-vnc-1-first-frame.png")

	// A key typed on the canvas, received by the target.
	before := 0
	for _, k := range keys() {
		if k == 0x61 {
			before++
		}
	}
	var at []float64
	if err := json.Unmarshal(page.eval(`(() => { const c = document.querySelector("canvas.screen-canvas"); const r = c.getBoundingClientRect();
		const x = r.left + r.width / 2, y = r.top + r.height / 2; return document.elementFromPoint(x, y) === c ? [x, y] : null; })()`), &at); err != nil || len(at) != 2 {
		page.screenshot(dump, "portal-vnc-canvas-hidden.png")
		t.Fatalf("the canvas is not where the portal shows it: %v %v", at, err)
	}
	page.clickAt(at[0], at[1])
	page.press(cdpKeyA)
	waitUntil(t, 15*time.Second, "the key typed in the portal, received by the target", func() bool {
		n := 0
		for _, k := range keys() {
			if k == 0x61 {
				n++
			}
		}
		return n > before
	})

	// Terminated: the screen ends, in the portal's words, and does not reopen on its own.
	status, raw = stack.api.call(stack.operatorToken, http.MethodDelete, "/sessions/"+id, nil)
	if status/100 != 2 {
		t.Fatalf("terminate: %d %s", status, raw)
	}
	page.waitTrue("the screen's end, said by the portal", screenEndedNotice, 30*time.Second)
	if got := evalString(t, page, `document.querySelector('.screen > [role="alert"]').textContent`); !strings.Contains(got, "La session est terminée.") && !strings.Contains(got, "révoquée") {
		page.screenshot(dump, "portal-vnc-end.png")
		t.Fatalf("the portal's end notice: %s", got)
	}
	if string(page.eval(`[...document.querySelectorAll(".screen button")].some((b) => b.innerText.trim() === "Rouvrir l'écran")`)) != "true" {
		t.Fatal("the portal offers no way to reopen the screen")
	}
	page.screenshot(dump, "portal-vnc-2-ended.png")
}

// vncOperatorPasteInTheBrowser is ADR-0133 in one piece: the built Admin UI in Chrome, served by the
// Gateway, the real services, the target. An operator with a second factor signs in, opens the screen
// of their session, types a password in the page's masked field, confirms with the factor; the
// target receives it key by key; the recording keeps only its size and salted fingerprint; nothing
// else holds it.
func vncOperatorPasteInTheBrowser(t *testing.T, stack *rdpScreenStack, chrome, dump string, keys func() []uint32) {
	const password = "Browser-Paste-7"
	if status := gatewayCreatePolicy(t, stack.gatewayURL, stack.adminToken, "vnc-stepup-paste", "rdp-stepup", "secret:paste:account:acc_vnc", "allow", "ignored"); status != http.StatusCreated {
		t.Fatalf("paste policy: %d", status)
	}
	status, raw := stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": "acc_vnc", "protocol": "vnc", "justification": "ADR-0133 through the Admin UI", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("VNC session for the paste: %d %s", status, raw)
	}
	id := jsonField(t, raw, "id")
	defer func() { _, _ = stack.api.call(stack.stepUpToken, http.MethodDelete, "/sessions/"+id, nil) }()
	// What the target received, without the modifiers a real X server adds (typedKeys).
	typed := func() []uint32 {
		var out []uint32
		for _, k := range keys() {
			if k < 0xffe1 || k > 0xffee {
				out = append(out, k)
			}
		}
		return out
	}

	// Signing in: the password, then the second factor, as a person does.
	page := startHeadlessChrome(t, chrome)
	page.dump = dump
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": stack.gatewayURL + "/ui/"})
	page.waitTrue("the login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	page.enterCredentials("rdp-stepup", "stepup-password-123")
	page.waitTrue("the login's second factor", `!!document.querySelector('form[aria-label="Code du second facteur"] input[name="code"]')`, 20*time.Second)
	step := stack.enrollmentStep + 1
	waitForTOTPStep(t, step)
	page.fill(`form[aria-label="Code du second facteur"] input[name="code"]`, totpCode(t, stack.totpSecret, time.Unix(step*30+1, 0)))
	page.clickButton("Vérifier et continuer")
	page.waitTrue("the sections", `[...document.querySelectorAll("nav button")].some((b) => b.innerText.trim() === "Sessions")`, 30*time.Second)
	page.showSession(id)
	page.openScreen()
	page.waitTrue("the first frame", `(() => { const c = document.querySelector("canvas.screen-canvas"); return !!c && !c.hidden && c.width > 0; })()`, 60*time.Second)
	before := len(typed())

	// The page's button, its masked field, its second factor.
	page.waitTrue("the paste button", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Saisir un mot de passe…")`, 15*time.Second)
	page.clickButton("Saisir un mot de passe…")
	page.waitTrue("the masked field", `document.querySelector('#operator-paste-password')?.type === "password"`, 10*time.Second)
	page.fill("#operator-paste-password", password)
	page.clickButton("Continuer")
	page.waitTrue("the paste's second factor", `!!document.querySelector('input[name="totp_code"]')`, 15*time.Second)
	step++
	waitForTOTPStep(t, step)
	page.fill(`input[name="totp_code"]`, totpCode(t, stack.totpSecret, time.Unix(step*30+1, 0)))
	page.clickButton("Confirmer et saisir")

	want := make([]uint32, 0, len(password))
	for _, r := range password {
		want = append(want, uint32(r))
	}
	waitUntil(t, 30*time.Second, "the password, typed by the proxy, at the target", func() bool { return len(typed()) >= before+len(want) })
	if got := typed()[before:]; !slices.Equal(got, want) {
		page.screenshot(dump, "vnc-browser-paste-keys.png")
		t.Fatalf("the target received %v, want %v", got, want)
	}
	page.waitTrue("the sent notice", `document.body.innerText.includes("envoyé chiffré au proxy")`, 10*time.Second)
	if string(page.eval(screenEndedNotice)) == "true" {
		t.Fatal("the screen ended with the paste")
	}
	page.screenshot(dump, "vnc-browser-3-pasted.png")

	// The recording: one marker, its size, and SHA-256(salt‖password); nothing else holds it.
	status, events := stack.api.call(stack.auditorToken, http.MethodGet, "/sessions/"+id+"/recording/video/events?limit=100", nil)
	if status != http.StatusOK || strings.Contains(events, password) {
		t.Fatalf("the recording's events: %d %s", status, events)
	}
	var recorded struct {
		Events []struct {
			EventType   string `json:"eventType"`
			Source      string `json:"source"`
			PasteBytes  int    `json:"pasteBytes"`
			PasteSalt   string `json:"pasteSalt"`
			PasteSHA256 string `json:"pasteSha256"`
		} `json:"events"`
	}
	if err := json.Unmarshal([]byte(events), &recorded); err != nil {
		t.Fatal(err)
	}
	markers := 0
	for _, e := range recorded.Events {
		if e.EventType != "secret_paste_started" {
			continue
		}
		markers++
		salt, err := hex.DecodeString(e.PasteSalt)
		sum := sha256.Sum256(append(salt, password...))
		if err != nil || len(salt) != 16 || e.Source != "operator" || e.PasteBytes != len(password) || e.PasteSHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("the paste marker: %+v", e)
		}
	}
	if markers != 1 {
		t.Fatalf("%d paste marker(s), want one", markers)
	}
	if stack.store.holds([]byte(password)) {
		t.Fatal("the object store holds the password in clear")
	}
	if !stack.audit.saw("session.secret_pasted", id) {
		t.Fatal("the typed paste is not audited")
	}
	stack.audit.mu.Lock()
	defer stack.audit.mu.Unlock()
	for _, event := range stack.audit.events {
		if strings.Contains(event, password) {
			t.Fatalf("an audit event holds the password: %s", event)
		}
	}
	if strings.Contains(stack.proxyOut.String(), password) {
		t.Fatal("the screen proxy printed the password")
	}
}

// evalString is the string an expression gives in the page, decoded from its JSON.
func evalString(t *testing.T, page *cdpPage, expression string) string {
	t.Helper()
	var out string
	if err := json.Unmarshal(page.eval(expression), &out); err != nil {
		t.Fatalf("%s: not a string: %v", expression, err)
	}
	return out
}

// vncTwoScreensInThePortal proves ADR-0197 increment 5 end to end against the real Gateway and
// real service processes. Two independent sessions are opened in the browser; both canvases stay
// mounted and live while tabs are switched, and keyboard input reaches the target from the active
// screen. The two Vault accounts are distinct even though they point to the same test RFB target.
func vncTwoScreensInThePortal(t *testing.T, stack *rdpScreenStack, chrome, dump string, keys func() []uint32, address, user, secret string, pin *pinnedTarget) {
	status, raw := stack.api.call(stack.adminToken, http.MethodPost, "/vault/accounts", map[string]any{
		"id": "acc_vnc_second", "name": "acc_vnc_second", "username": user, "targetHost": address,
		"protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(secret),
	})
	if status != http.StatusCreated {
		t.Fatalf("onboarding second VNC account: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.adminToken, http.MethodPut, "/vault/accounts/acc_vnc_second/tls-pin", map[string]any{
		"tlsCertificateSha256": pin.fingerprint, "targetDomain": pin.domain,
	})
	if status != http.StatusOK {
		t.Fatalf("pinning second VNC account: %d %s", status, raw)
	}

	ids := make([]string, 0, 2)
	for _, account := range []string{"acc_vnc", "acc_vnc_second"} {
		status, raw = stack.api.call(stack.operatorToken, http.MethodPost, "/sessions", map[string]any{
			"targetAccountId": account, "protocol": "vnc", "justification": "ADR-0197 two-screen browser test", "durationMinutes": 10,
		})
		if status != http.StatusCreated {
			t.Fatalf("VNC session on %s: %d %s", account, status, raw)
		}
		id := jsonField(t, raw, "id")
		ids = append(ids, id)
		defer func(id string) { _, _ = stack.api.call(stack.operatorToken, http.MethodDelete, "/sessions/"+id, nil) }(id)
	}

	page := startHeadlessChrome(t, chrome)
	page.dump = dump
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": stack.gatewayURL + "/portal/"})
	page.waitTrue("the portal login form", `!!document.querySelector('input[autocomplete="username"]')`, 30*time.Second)
	page.fill(`input[autocomplete="username"]`, "rdp-operator")
	page.clickButton("Continuer")
	page.waitTrue("the portal password step", `!!document.querySelector('input[autocomplete="current-password"]')`, 10*time.Second)
	page.fill(`input[autocomplete="current-password"]`, "op-password-123")
	page.clickButton("Se connecter")
	// Authentication completes before the portal shell necessarily mounts. Wait for the
	// destination's stable accessible name, then click it without relying on innerText
	// (which can be empty while the navigation is still rendering).
	page.waitTrue("the portal sessions navigation", `!!document.querySelector('button[aria-label="Sessions"]')`, 30*time.Second)
	page.eval(`document.querySelector('button[aria-label="Sessions"]').click(), true`)
	page.waitTrue("the portal sessions route", `location.pathname === "/portal/sessions"`, 10*time.Second)
	buttons := `document.querySelectorAll("button[aria-label^=\"Ouvrir l'écran de la session\"]")`
	page.waitTrue("both active sessions", buttons+`.length === 2`, 30*time.Second)
	page.eval(buttons + `[0].click(), true`)
	page.waitTrue("the first live screen tab", `document.querySelectorAll('[role="tab"][data-phase="live"]').length === 1`, 60*time.Second)
	page.eval(buttons + `[1].click(), true`)
	page.waitTrue("two live screen tabs", `document.querySelectorAll('[role="tab"][data-phase="live"]').length === 2`, 60*time.Second)
	page.waitTrue("two mounted canvases", `document.querySelectorAll('.screen-workspace-panel canvas.screen-canvas').length === 2`, 10*time.Second)
	if got := evalString(t, page, `JSON.stringify([...document.querySelectorAll('[role="tab"]')].map((tab) => tab.getAttribute('aria-selected')))`); got != `["false","true"]` {
		page.screenshot(dump, "portal-vnc-two-screens-tabs.png")
		t.Fatalf("the second screen should be the only active tab: %s", got)
	}
	if got := evalString(t, page, `JSON.stringify([...document.querySelectorAll('.screen-workspace-panel')].map((panel) => panel.hidden))`); got != `[true,false]` {
		page.screenshot(dump, "portal-vnc-two-screens-panels.png")
		t.Fatalf("only the selected screen panel should be visible: %s", got)
	}
	page.screenshot(dump, "portal-vnc-two-screens-second-active.png")

	// Switch back: the second screen remains connected and recorded in the background.
	page.eval(`document.querySelectorAll('[role="tab"]')[0].click(), true`)
	page.waitTrue("the first tab selected", `document.querySelectorAll('[role="tab"]')[0].getAttribute('aria-selected') === "true"`, 10*time.Second)
	page.waitTrue("the first panel visible and the second hidden", `!document.querySelectorAll('.screen-workspace-panel')[0].hidden && document.querySelectorAll('.screen-workspace-panel')[1].hidden`, 10*time.Second)
	page.waitTrue("both screen connections remain live after switching", `document.querySelectorAll('[role="tab"][data-phase="live"]').length === 2`, 10*time.Second)

	var at []float64
	if err := json.Unmarshal(page.eval(`(() => { const c = document.querySelector('.screen-workspace-panel:not([hidden]) canvas.screen-canvas'); const r = c.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`), &at); err != nil || len(at) != 2 {
		t.Fatalf("the selected screen canvas is not available: %v %v", at, err)
	}
	before := len(keys())
	page.clickAt(at[0], at[1])
	page.press(cdpKeyA)
	waitUntil(t, 15*time.Second, "keyboard input from the selected screen to reach the VNC target", func() bool { return len(keys()) > before })
	page.screenshot(dump, "portal-vnc-two-screens-first-active.png")

	// End both sessions through the Gateway. Each screen must receive its END message.
	for _, id := range ids {
		status, raw = stack.api.call(stack.operatorToken, http.MethodDelete, "/sessions/"+id, nil)
		if status/100 != 2 {
			t.Fatalf("terminate %s: %d %s", id, status, raw)
		}
	}
	page.waitTrue("both remote screens report termination", `document.querySelectorAll('.screen-workspace-panel [role="alert"]').length === 2`, 30*time.Second)
}
