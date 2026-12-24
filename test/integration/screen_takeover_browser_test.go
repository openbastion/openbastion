package integration_test

// ADR-0206, increment (e): a takeover through the two built interfaces, in two real browsers, each
// person on their own Gateway replica: the administrator in the Admin UI, the requester in the User
// Portal. The interfaces are built with VITE_SESSION_TAKEOVER_ENABLED=true, which the shipped ones
// are not: OPENBASTION_TAKEOVER_UI_DIR holds them (make ui-build-takeover).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	takeoverBanner = `document.querySelector("[data-takeover-status]")`
	takeoverPanel  = `document.querySelector(".takeover-control")`
	takeoverCanvas = `(() => { const c = document.querySelector("canvas.screen-canvas"); return !!c && !c.hidden && c.width > 0; })()`
)

// bannerVisible is what a person sees: the banner, at its own place, under nothing.
const bannerVisible = `(() => { const b = ` + takeoverBanner + `; if (!b) return false; const r = b.getBoundingClientRect();
	const at = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return r.width > 0 && r.height > 0 && b.contains(at); })()`

func buttonShown(text string) string {
	label, _ := json.Marshal(text)
	return fmt.Sprintf(`[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === %s)`, label)
}

func bannerIs(status string) string {
	return fmt.Sprintf(`%s?.dataset.takeoverStatus === %q`, takeoverBanner, status)
}

func panelSays(text string) string {
	said, _ := json.Marshal(text)
	return fmt.Sprintf(`!!%s?.innerText.includes(%s)`, takeoverPanel, said)
}

// typeOnScreen clicks the canvas, as a person does, then presses the key.
func typeOnScreen(t *testing.T, page *cdpPage, key cdpKey) {
	t.Helper()
	var at []float64
	if err := json.Unmarshal(page.eval(`(() => { const c = document.querySelector("canvas.screen-canvas"); c.scrollIntoView({ block: "center" }); const r = c.getBoundingClientRect();
		const x = r.left + r.width / 2, y = r.top + r.height / 2; return document.elementFromPoint(x, y) === c ? [x, y] : null; })()`), &at); err != nil || len(at) != 2 {
		page.screenshot(page.dump, "takeover-canvas-hidden.png")
		t.Fatalf("the canvas is not where the page shows it: %v %v", at, err)
	}
	page.clickAt(at[0], at[1])
	page.press(key)
}

// auditTakeoverBanner runs axe-core on what a takeover adds to the portal. The rest of the page is not
// its subject.
func auditTakeoverBanner(t *testing.T, page *cdpPage) {
	t.Helper()
	if got := evalString(t, page, `(async () => { const found = await axe.run(`+takeoverBanner+`);
		return JSON.stringify(found.violations.map((v) => [v.id, v.nodes.map((n) => n.failureSummary)])); })()`); got != "[]" {
		t.Errorf("accessibility of the takeover banner: %s", got)
	}
}

func TestTakeoverFlow_VNCInTwoBrowsers(t *testing.T) {
	root := repoRoot(t)
	dir, chrome := os.Getenv("OPENBASTION_TAKEOVER_UI_DIR"), findChrome()
	if dir == "" || chrome == "" {
		if os.Getenv("OPENBASTION_VNC_REQUIRED") != "" {
			t.Fatalf("the takeover browser test needs OPENBASTION_TAKEOVER_UI_DIR (%q) and Chrome (%q)", dir, chrome)
		}
		t.Skip("OPENBASTION_TAKEOVER_UI_DIR (make ui-build-takeover) or Chrome is missing")
	}
	b := startTakeoverBench(t, "ADMIN_UI_DIR="+filepath.Join(dir, "admin-ui"), "USER_PORTAL_DIR="+filepath.Join(dir, "user-portal"))
	if status := gatewayCreatePolicy(t, b.gatewayURL, b.adminToken, "takeover-read", "takeover-admin", "session-read:account:"+takeoverAccount, "allow", "test"); status != http.StatusCreated {
		t.Fatalf("reading policy: %d", status)
	}
	status, raw := b.api.call(b.operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": takeoverAccount, "protocol": "vnc", "justification": "ADR-0206 in the browser", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	session := jsonField(t, raw, "id")
	dump := os.Getenv("VNC_BROWSER_DUMP")

	// The requester, at work in the portal.
	portal := startHeadlessChrome(t, chrome)
	portal.dump = dump
	portal.viewport(1400, 1000)
	portal.call("Page.navigate", map[string]any{"url": b.gatewayURL + "/portal/"})
	portal.waitTrue("the portal's login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	portal.enterCredentials("rdp-operator", "op-password-123")
	portal.waitTrue("the portal", `!!document.querySelector('button[aria-label="Sessions"]')`, 30*time.Second)
	portal.eval(`document.querySelector('button[aria-label="Sessions"]').click(), true`)
	open := `document.querySelector('button[aria-label="Ouvrir l\'écran de la session sur ` + takeoverAccount + `"]')`
	portal.waitTrue("the session's screen button", "!!"+open, 20*time.Second)
	portal.eval(open + ".click(), true")
	portal.waitTrue("the requester's screen", takeoverCanvas, 60*time.Second)

	// The administrator, with their second factor.
	admin := b.admin(t)
	name := fmt.Sprintf("takeover-admin-%d", b.users)
	code := func() string {
		admin.step++
		waitForTOTPStep(t, admin.step)
		return totpCode(t, admin.secret, time.Unix(admin.step*30+1, 0))
	}
	ui := startHeadlessChrome(t, chrome)
	ui.dump = dump
	ui.viewport(1400, 1000)
	ui.call("Page.navigate", map[string]any{"url": b.haGatewayURL + "/ui/"})
	ui.waitTrue("the login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	ui.enterCredentials(name, "takeover-password-123")
	ui.waitTrue("the login's second factor", `!!document.querySelector('form[aria-label="Code du second facteur"] input[name="code"]')`, 20*time.Second)
	ui.fill(`form[aria-label="Code du second facteur"] input[name="code"]`, code())
	ui.clickButton("Vérifier et continuer")
	ui.waitTrue("the sections", `[...document.querySelectorAll("nav button")].some((b) => b.innerText.trim() === "Sessions")`, 30*time.Second)
	ui.showSession(session)

	ask := func(mode, why string) {
		t.Helper()
		ui.waitTrue("the takeover button", buttonShown("Demander une prise en main"), 15*time.Second)
		ui.clickButton("Demander une prise en main")
		form := `.takeover-control `
		ui.waitTrue("the takeover form", `!!document.querySelector('`+form+`textarea')`, 15*time.Second)
		if string(ui.eval(`[...document.querySelectorAll("button")].find((b) => b.innerText.trim() === "Envoyer la demande de prise en main").disabled`)) != "true" {
			t.Error("an empty request can be sent")
		}
		ui.choose(form+"select", mode)
		ui.fill(form+`input[type="number"]`, "5")
		ui.fill(form+"textarea", why)
		ui.fill(form+`input[maxlength="128"]`, "INC-206")
		ui.fill(form+`input[autocomplete="one-time-code"]`, code())
		ui.clickButton("Envoyer la demande de prise en main")
		portal.waitTrue("the request, in the requester's portal", bannerIs("pending_consent"), 20*time.Second)
	}

	t.Run("nothing opens without the requester, who sees who asks, and why", func(t *testing.T) {
		ask("exclusive", "Aider à corriger la configuration")
		ui.waitTrue("the wait for the consent", panelSays("en attente du consentement"), 10*time.Second)
		if string(ui.eval(buttonShown("Se connecter à la session"))) == "true" {
			t.Error("the administrator can connect before the consent")
		}
		said := evalString(t, portal, takeoverBanner+".innerText")
		for _, want := range []string{"exclusive", "5 min", "Aider à corriger la configuration", "INC-206"} {
			if !strings.Contains(said, want) {
				t.Errorf("the banner does not say %q: %s", want, said)
			}
		}
		portal.screenshot(dump, "takeover-1-consent.png")
		injectPortalAxe(t, portal, root)
		auditTakeoverBanner(t, portal)
	})

	t.Run("the banner stays, on every page, and cannot be closed", func(t *testing.T) {
		portal.clickButton("Autoriser")
		ui.waitTrue("the consent", buttonShown("Se connecter à la session"), 15*time.Second)
		ui.clickButton("Se connecter à la session")
		ui.waitTrue("the administrator's screen", takeoverCanvas, 30*time.Second)

		portal.waitTrue("the active takeover", bannerIs("active"), 15*time.Second)
		for _, page := range []string{"Accueil", "Ressources", "Demandes", "Activité", "Sessions"} {
			portal.eval(fmt.Sprintf(`document.querySelector('button[aria-label=%q]').click(), true`, page))
			portal.waitTrue("the banner on "+page, bannerVisible, 5*time.Second)
		}
		if got := string(portal.eval(`[...document.querySelectorAll('button[aria-label^="Fermer l\'écran"]')].every((b) => b.disabled)`)); got != "true" {
			t.Error("the requester can close the screen, and the banner with it")
		}
		portal.screenshot(dump, "takeover-2-active-requester.png")
		ui.screenshot(dump, "takeover-3-active-administrator.png")
		auditTakeoverBanner(t, portal)
	})

	t.Run("exclusive: the administrator types, the requester does not", func(t *testing.T) {
		typeOnScreen(t, ui, cdpKeyA)
		b.reached(t, "the administrator", 0x61)
		typeOnScreen(t, portal, cdpKeyQ)
		waitUntil(t, 10*time.Second, "the refusal in the audit", func() bool { return b.audited(t, "session.takeover_input_refused", session) >= 1 })
		if b.target.sawKey(0x71) {
			t.Fatal("a suspended requester typed")
		}
	})

	t.Run("the control is said to be back when the server says so, not before", func(t *testing.T) {
		for _, broker := range b.brokers {
			signal(t, "STOP", broker)
		}
		stopped := true
		resume := func() {
			if stopped {
				stopped = false
				for _, broker := range b.brokers {
					signal(t, "CONT", broker)
				}
			}
		}
		defer resume()
		portal.clickButton("Restituer le contrôle maintenant")
		time.Sleep(3 * time.Second)
		if string(portal.eval(bannerIs("active"))) != "true" {
			t.Error("the portal says the control is back while the server has not answered")
		}
		resume()
		portal.waitTrue("the restitution", bannerIs("ended"), 30*time.Second)
		ui.waitTrue("the end, for the administrator", `!document.querySelector(".takeover-live") && `+buttonShown("Demander une prise en main"), 30*time.Second)
		typeOnScreen(t, portal, cdpKeyC)
		b.reached(t, "the requester, alone again,", 0x63)
		portal.screenshot(dump, "takeover-4-restored.png")
	})

	t.Run("refused: both are told, and nothing opens", func(t *testing.T) {
		ask("shared", "Une seconde demande à refuser")
		portal.clickButton("Refuser")
		portal.waitTrue("the refusal", bannerIs("rejected"), 15*time.Second)
		ui.waitTrue("the refusal, for the administrator", buttonShown("Demander une prise en main"), 15*time.Second)
		if string(ui.eval(buttonShown("Se connecter à la session"))) == "true" {
			t.Error("the administrator can connect to a session that was refused")
		}
		if !strings.Contains(evalString(t, ui, takeoverPanel+".innerText"), "refusée") {
			ui.screenshot(dump, "takeover-5-refused.png")
			t.Errorf("the administrator is not told of the refusal: %s", evalString(t, ui, takeoverPanel+".innerText"))
		}
	})
}
