package integration_test

// The User Portal's language and addressable routes, in a real browser and through the real
// Gateway (ADR-0183 and ADR-0184). The browser opens a deep link directly, changes language on
// the login screen, signs in through Authentication, follows a React Router link, then reloads
// that deep link. The Gateway must serve the SPA entry point on both direct navigation and reload;
// the language preference survives while the access token deliberately does not.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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

	// The language control is present before authentication; switching updates the document and
	// every translated string without reloading the page.
	page.choose(`select[aria-label="Langue"]`, "en")
	page.waitTrue("the English login screen",
		`document.documentElement.lang === "en" && !!document.querySelector('select[aria-label="Language"]') && document.body.innerText.includes("Sign in to the portal")`, 10*time.Second)
	if got := evalString(t, page, `document.querySelector('select[aria-label="Language"]').value`); got != "en" {
		t.Fatalf("language selector holds %q, want en", got)
	}

	// Authentication is real: the browser posts to the Gateway, which delegates to Authentication.
	page.fill(`input[name="username"]`, username)
	page.clickButton("Continue")
	page.waitTrue("the English password step", `!!document.querySelector('input[name="password"]') && document.body.innerText.includes("Password")`, 10*time.Second)
	page.fill(`input[name="password"]`, "portal-password-123")
	page.clickButton("Sign in")
	page.waitTrue("the authenticated English navigation", `!!document.querySelector('nav[aria-label="Sections"]')`, 30*time.Second)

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
