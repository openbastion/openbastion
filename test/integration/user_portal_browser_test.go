package integration_test

// The User Portal's language and addressable routes, in a real browser and through the real
// Gateway (ADR-0183 and ADR-0184). The browser opens a deep link directly, changes language on
// the login screen, signs in through Authentication, follows a React Router link, then reloads
// that deep link. The Gateway must serve the SPA entry point on both direct navigation and reload;
// the language preference survives while the access token deliberately does not.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func injectPortalAxe(t *testing.T, page *cdpPage, root string) {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(root, "web", "user-portal", "node_modules", "axe-core", "axe.min.js"))
	if err != nil {
		t.Fatalf("read axe-core browser bundle: %v (run npm --prefix web/user-portal ci)", err)
	}
	// Evaluate the bundled UMD source in the current page context. Registering a new-document
	// script and reloading is unnecessary here and can race the page's navigation lifecycle.
	page.eval("(() => {\n" + string(source) + "\n; return typeof axe === \"object\" && typeof axe.run === \"function\"; })()")
	page.waitTrue("axe-core to load in the browser", `typeof axe === "object" && typeof axe.run === "function"`, 10*time.Second)
}

func auditPortalA11y(t *testing.T, page *cdpPage, screen string) {
	t.Helper()
	raw := page.eval(`(async () => {
		const result = await axe.run(document, { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"] } });
		return result.violations.map((violation) => ({
			id: violation.id, impact: violation.impact, help: violation.help,
			nodes: violation.nodes.map((node) => ({ target: node.target, summary: node.failureSummary })),
		}));
	})()`)
	var violations []struct {
		ID     string `json:"id"`
		Impact string `json:"impact"`
		Help   string `json:"help"`
		Nodes  []struct {
			Target  []string `json:"target"`
			Summary string   `json:"summary"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &violations); err != nil {
		t.Fatalf("decode axe-core results for %s: %v; raw=%s", screen, err, raw)
	}
	if len(violations) != 0 {
		report, _ := json.MarshalIndent(violations, "", "  ")
		page.screenshot(page.dump, "accessibility-"+strings.ReplaceAll(screen, " ", "-")+".png")
		t.Errorf("axe-core found %d accessibility violation(s) on %s:\n%s", len(violations), screen, report)
	}
}

func TestUserPortal_BilingualAndAddressableRoutesInARealBrowser(t *testing.T) {
	root := repoRoot(t)
	portal := filepath.Join(root, "web", "user-portal", "dist")
	if _, err := os.Stat(filepath.Join(portal, "index.html")); err != nil {
		t.Skip("the User Portal is not built (npm --prefix web/user-portal run build)")
	}
	chrome := os.Getenv("CHROME")
	if chrome == "" {
		t.Skip("CHROME is not set; run from the dedicated frontend browser CI job")
	}

	audit := startService(t, root, buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-portal-browser"), "19681")
	authn := startService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authn-portal-browser"), "19682",
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL)
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "gateway-portal-browser"), "19683",
		"AUTHENTICATION_URL="+authn.baseURL, "AUDIT_URL="+audit.baseURL, "USER_PORTAL_DIR="+portal)

	username := fmt.Sprintf("portal-browser-%d", time.Now().UnixNano())
	authCreateUser(t, authn.baseURL, username, "Portal Browser", "portal-password-123", []string{"dba"})

	page := startHeadlessChrome(t, chrome)
	page.dump = os.Getenv("USER_PORTAL_BROWSER_DUMP")
	page.viewport(1400, 1000)

	// A deep URL is the first navigation, not a click from the root. This exercises the Gateway's
	// /portal/* fallback as well as BrowserRouter's basename.
	page.call("Page.navigate", map[string]any{"url": gateway.baseURL + "/portal/sessions"})
	page.waitTrue("the login form on a deep link", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	page.waitTrue("the French default locale and preserved deep URL",
		`location.pathname === "/portal/sessions" && document.documentElement.lang === "fr" && !!document.querySelector('select[aria-label="Langue"]')`, 10*time.Second)
	injectPortalAxe(t, page, root)
	auditPortalA11y(t, page, "login (fr)")

	// The language control is present before authentication; switching updates the document and
	// every translated string without reloading the page.
	page.choose(`select[aria-label="Langue"]`, "en")
	page.waitTrue("the English login screen",
		`document.documentElement.lang === "en" && !!document.querySelector('select[aria-label="Language"]') && document.body.innerText.includes("Sign in to the portal")`, 10*time.Second)
	if got := evalString(t, page, `document.querySelector('select[aria-label="Language"]').value`); got != "en" {
		t.Fatalf("language selector holds %q, want en", got)
	}
	auditPortalA11y(t, page, "login (en)")

	// Authentication is real: the browser posts to the Gateway, which delegates to Authentication.
	page.fill(`input[name="username"]`, username)
	page.clickButton("Continue")
	page.waitTrue("the English password step", `!!document.querySelector('input[name="password"]') && document.body.innerText.includes("Password")`, 10*time.Second)
	page.fill(`input[name="password"]`, "portal-password-123")
	page.clickButton("Sign in")
	page.waitTrue("the authenticated English navigation", `!!document.querySelector('nav[aria-label="Sections"]')`, 30*time.Second)
	// The token lives in memory only, so the deep URL passed through the sign-in form: the address
	// asked for is restored, not replaced by the home screen (ADR-0137).
	page.waitTrue("the deep URL is restored after sign-in", `location.pathname === "/portal/sessions"`, 15*time.Second)
	page.clickButton("Home")
	page.waitTrue("the English home route", `location.pathname === "/portal/" || location.pathname === "/portal"`, 15*time.Second)
	auditPortalA11y(t, page, "home (en)")

	// Axe runs in the real Chromium rendering engine here, so color contrast is included. Exercise
	// every delivered route in both locales rather than inferring accessibility from jsdom alone.
	routes := []struct{ label, path, screen string }{
		{"Resources", "/portal/resources", "resources"},
		{"Requests", "/portal/requests", "requests"},
		{"Sessions", "/portal/sessions", "sessions"},
		{"Approvals", "/portal/approvals", "approvals"},
		{"Activity", "/portal/activity", "activity"},
		{"Notifications", "/portal/notifications", "notifications"},
		{"Security", "/portal/security", "security"},
		{"Profile", "/portal/profile", "profile"},
	}
	for _, route := range routes {
		page.clickButton(route.label)
		page.waitTrue("the English "+route.screen+" route", fmt.Sprintf(`location.pathname === %q`, route.path), 15*time.Second)
		auditPortalA11y(t, page, route.screen+" (en)")
	}

	page.choose(`select[aria-label="Language"]`, "fr")
	page.waitTrue("the French authenticated shell", `document.documentElement.lang === "fr"`, 10*time.Second)
	for _, route := range routes {
		page.clickButton(map[string]string{"Resources": "Ressources", "Requests": "Demandes", "Sessions": "Sessions", "Approvals": "Approbations", "Activity": "Activité", "Notifications": "Notifications", "Security": "Sécurité", "Profile": "Profil"}[route.label])
		page.waitTrue("the French "+route.screen+" route", fmt.Sprintf(`location.pathname === %q`, route.path), 15*time.Second)
		auditPortalA11y(t, page, route.screen+" (fr, light)")
	}

	// Repeat the route audit in dark mode. This checks actual rendered foreground/background
	// pairs rather than only the design-token palette.
	page.choose(`select[aria-label="Langue"]`, "en")
	page.waitTrue("the English dark-theme locale", `document.documentElement.lang === "en"`, 10*time.Second)
	page.choose(`label:has(select option[value="dark"]) select`, "dark")
	page.waitTrue("the dark theme", `document.documentElement.dataset.theme === "dark"`, 10*time.Second)
	page.clickButton("Home")
	page.waitTrue("the English home route in dark mode", `location.pathname === "/portal/" || location.pathname === "/portal"`, 15*time.Second)
	auditPortalA11y(t, page, "home (en, dark)")
	for _, route := range routes {
		page.clickButton(route.label)
		page.waitTrue("the English "+route.screen+" route in dark mode", fmt.Sprintf(`location.pathname === %q`, route.path), 15*time.Second)
		auditPortalA11y(t, page, route.screen+" (en, dark)")
	}
	page.choose(`select[aria-label="Language"]`, "fr")
	page.waitTrue("the French dark theme", `document.documentElement.lang === "fr" && document.documentElement.dataset.theme === "dark"`, 10*time.Second)
	for _, route := range routes {
		page.clickButton(map[string]string{"Resources": "Ressources", "Requests": "Demandes", "Sessions": "Sessions", "Approvals": "Approbations", "Activity": "Activité", "Notifications": "Notifications", "Security": "Sécurité", "Profile": "Profil"}[route.label])
		page.waitTrue("the French "+route.screen+" route in dark mode", fmt.Sprintf(`location.pathname === %q`, route.path), 15*time.Second)
		auditPortalA11y(t, page, route.screen+" (fr, dark)")
	}

	// Return to the light theme and English for the final deep-link reload assertion.
	page.choose(`label:has(select option[value="dark"]) select`, "light")
	page.waitTrue("the light theme", `document.documentElement.dataset.theme === "light"`, 10*time.Second)
	page.choose(`select[aria-label="Langue"]`, "en")
	page.waitTrue("the English authenticated shell", `document.documentElement.lang === "en"`, 10*time.Second)

	// Keyboard users can bypass the persistent navigation and land on the main landmark.
	// Emulate forced colors before the first Tab so the focus assertion observes the actual
	// keyboard-focused skip link, rather than trying to restart sequential navigation after
	// focus has already moved to the main landmark.
	page.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "forced-colors", "value": "active"},
	}})
	page.waitTrue("the browser exposes forced-colors preference", `matchMedia("(forced-colors: active)").matches`, 5*time.Second)
	page.eval(`document.activeElement && document.activeElement.blur(); true`)
	page.press(cdpKey{"Tab", "Tab", 9})
	page.waitTrue("the skip link receives keyboard focus",
		`document.activeElement.matches("a[data-slot='skip-link']") && document.activeElement.getAttribute("href") === "#main-content"`, 5*time.Second)
	page.waitTrue("forced-colors keeps the keyboard focus indicator visible",
		`document.activeElement.matches("a[data-slot='skip-link']") && getComputedStyle(document.activeElement).outlineStyle !== "none" && parseFloat(getComputedStyle(document.activeElement).outlineWidth) >= 2`, 5*time.Second)
	page.press(cdpKey{"Enter", "Enter", 13})
	page.waitTrue("the skip link moves focus to the main landmark",
		`location.hash === "#main-content" && document.activeElement.id === "main-content"`, 5*time.Second)

	// A 640 CSS-pixel viewport approximates 200% zoom from a 1280px desktop; 320px
	// approximates 400%. Assert the rendered document does not force page-level horizontal scroll.
	for _, width := range []int{640, 320} {
		page.viewport(width, 900)
		page.waitTrue(fmt.Sprintf("the %dpx viewport is applied", width), fmt.Sprintf(`window.innerWidth === %d`, width), 5*time.Second)
		page.waitTrue(fmt.Sprintf("the portal has no horizontal page overflow at %dpx", width),
			`document.documentElement.scrollWidth <= window.innerWidth && document.body.scrollWidth <= window.innerWidth`, 5*time.Second)
	}
	page.viewport(1400, 1000)

	// Emulate the reduced-motion OS preference and verify shell transitions are suppressed.
	page.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-reduced-motion", "value": "reduce"},
	}})
	page.waitTrue("the browser exposes reduced-motion preference",
		`matchMedia("(prefers-reduced-motion: reduce)").matches`, 5*time.Second)
	page.waitTrue("the shell suppresses motion when requested",
		`(() => { const style = getComputedStyle(document.querySelector('[data-slot="app-workspace"]')); if (style.transitionProperty === "none") return true; return style.transitionDuration.split(",").every((raw) => { const value = raw.trim(); const amount = Number.parseFloat(value); return Number.isFinite(amount) && (value.endsWith("ms") ? amount <= 0.01 : value.endsWith("s") ? amount <= 0.00001 : amount === 0); }); })()`, 5*time.Second)
	page.call("Emulation.setEmulatedMedia", map[string]any{"features": []any{}})

	// A user-visible navigation action must update the address, not only component state.
	page.clickButton("Sessions")
	page.waitTrue("the addressable Sessions route",
		`location.pathname === "/portal/sessions" && document.body.innerText.includes("My sessions")`, 20*time.Second)

	// The access token is intentionally memory-only. Reloading a deep route therefore returns to
	// sign-in, but the Gateway still serves the SPA and the locale preference remains persisted.
	page.call("Page.reload", map[string]any{})
	page.waitTrue("the login form after reload", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	page.waitTrue("the deep route and English preference after reload",
		`location.pathname === "/portal/sessions" && document.documentElement.lang === "en" && !!document.querySelector('select[aria-label="Language"]') && document.body.innerText.includes("Sign in to the portal")`, 10*time.Second)
	if got := evalString(t, page, `localStorage.getItem("openbastion.user-portal.language.v1")`); got != "en" {
		t.Fatalf("persisted language is %q, want en", got)
	}
}
