package integration_test

// ADR-0163, increment 6: a user's activity and profile end to end, on real processes. Audit
// Service, Authentication and Gateway; Authentication on a real PostgreSQL, so that an account can
// be disabled after its token was issued.
//
//   - GET /me/activity holds the caller's own events and the refusals under their exact name, as
//     the Authentication Service wrote them to the real chain; another user's events, a refusal
//     under another case of the name, and every detail stay out.
//   - GET /me/profile is the token's user as the Authentication Service knows them now: a disabled
//     account gets 401, its activity included is not the question.
//   - The client never names who it is: any parameter beyond the period is refused.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeActivityAndProfile_EndToEnd_OnesOwnRecord_AsTheChainAndTheDirectoryHoldIt(t *testing.T) {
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
	// The User Portal, when built, under the same Gateway (ADR-0075 § 7), for the browser part.
	portal := filepath.Join(root, "web", "user-portal", "dist")
	gatewayEnv := []string{"AUTHENTICATION_URL=", "CLIENT_LOGIN_BURST=20", "CLIENT_REQUEST_BURST=1000"}
	if _, err := os.Stat(filepath.Join(portal, "index.html")); err == nil {
		gatewayEnv = append(gatewayEnv, "USER_PORTAL_DIR="+portal)
	} else {
		portal = ""
	}
	audit := startService(t, root, buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-me"), "19671")
	authn := startService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authn-me"), "19672",
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "DATABASE_URL="+dsn, "TOKEN_SIGNING_KEY_HEX="+strings.Repeat("ab", 32))
	gatewayEnv[0] = "AUTHENTICATION_URL=" + authn.baseURL
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "gateway-me"), "19673",
		append(gatewayEnv, "AUDIT_URL="+audit.baseURL)...)

	// Unique per run: Authentication's database outlives the test.
	run := fmt.Sprintf("me%d", time.Now().UnixNano())
	aliceName, bobName := run+"-alice", run+"-bob"
	authCreateUser(t, authn.baseURL, aliceName, "Alice Me", "alice-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, bobName, "Bob Me", "bob-password-1234", []string{"auditor"})

	from := time.Now().UTC().Add(-time.Minute)
	recorded := time.Now()
	// Two refusals: one under alice's exact name, one under another case of it.
	if _, status := gatewayLogin(t, gateway.baseURL, aliceName, "wrong-password-1"); status != http.StatusUnauthorized {
		t.Fatalf("a wrong password: %d", status)
	}
	if _, status := gatewayLogin(t, gateway.baseURL, strings.ToUpper(aliceName), "wrong-password-2"); status != http.StatusUnauthorized {
		t.Fatalf("a wrong password under another case: %d", status)
	}
	alice, status := gatewayLogin(t, gateway.baseURL, aliceName, "alice-password-123")
	if status != http.StatusOK {
		t.Fatalf("alice login: %d", status)
	}
	bob, status := gatewayLogin(t, gateway.baseURL, bobName, "bob-password-1234")
	if status != http.StatusOK {
		t.Fatalf("bob login: %d", status)
	}
	aliceID, bobID := userIDOf(t, alice), userIDOf(t, bob)

	get := func(token, path string) (int, http.Header, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, gateway.baseURL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, raw
	}
	type event struct {
		ID, At, Action, Result, ResourceType, ResourceID string
	}
	activity := func(token string) []event {
		t.Helper()
		// The period ends at the test's clock: the Audit Service, on the same machine, reads its
		// own a moment later.
		to := time.Now().UTC()
		q := url.Values{"from": {from.Format(time.RFC3339Nano)}, "to": {to.Format(time.RFC3339Nano)}}
		status, h, raw := get(token, "/me/activity?"+q.Encode())
		if status != http.StatusOK || h.Get("Cache-Control") != "no-store" {
			t.Fatalf("activity: %d %v %s", status, h, raw)
		}
		var out struct {
			Events    []map[string]any `json:"events"`
			Truncated bool             `json:"truncated"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.Truncated {
			t.Fatalf("activity: %v %s", err, raw)
		}
		var events []event
		for _, e := range out.Events {
			if len(e) != 6 {
				t.Fatalf("an event with %d fields: %v", len(e), e)
			}
			s := func(k string) string { v, _ := e[k].(string); return v }
			events = append(events, event{s("id"), s("at"), s("action"), s("result"), s("resourceType"), s("resourceId")})
		}
		for _, leak := range []string{"127.0.0.1", "wrong-password", "password", "details", "address", "hash"} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("the activity holds %q: %s", leak, raw)
			}
		}
		return events
	}

	t.Run("the caller's own events and the refusals under their exact name, and nothing of another's", func(t *testing.T) {
		events := activity(alice)
		var login, refused int
		for _, e := range events {
			switch {
			case e.Action == "auth.login_refused" && e.ResourceType == "login" && e.ResourceID == aliceName && e.Result == "failure":
				refused++
			case strings.HasPrefix(e.Action, "auth.login") && e.Result == "success":
				login++
			default:
				t.Fatalf("an event that is not alice's: %+v (all %+v)", e, events)
			}
			if strings.Contains(e.ResourceID, strings.ToUpper(aliceName)) || strings.Contains(e.ResourceID, bobName) || e.ResourceID == bobID {
				t.Fatalf("another's event: %+v", e)
			}
		}
		if login != 1 || refused != 1 {
			t.Fatalf("alice's activity: %d logins, %d refusals, want 1 and 1: %+v", login, refused, events)
		}
		// Newest first: the login came after the refusal.
		if !strings.HasPrefix(events[0].Action, "auth.login") || events[0].Result != "success" {
			t.Fatalf("not newest first: %+v", events)
		}
		for _, e := range activity(bob) {
			if e.Action == "auth.login_refused" || e.ResourceID == aliceName || e.ResourceID == aliceID {
				t.Fatalf("bob sees alice's record: %+v", e)
			}
		}
	})

	t.Run("the client never names who it is", func(t *testing.T) {
		q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {time.Now().UTC().Format(time.RFC3339)}}
		for _, extra := range []string{"actor_id=" + url.QueryEscape(bobID), "login_name=" + url.QueryEscape(bobName), "user=" + url.QueryEscape(bobID)} {
			if status, _, raw := get(alice, "/me/activity?"+q.Encode()+"&"+extra); status != http.StatusBadRequest {
				t.Fatalf("activity with %s: %d %s", extra, status, raw)
			}
		}
		if status, _, raw := get(alice, "/me/profile?user_id="+url.QueryEscape(bobID)); status != http.StatusBadRequest {
			t.Fatalf("profile with a user: %d %s", status, raw)
		}
		// A period the Audit Service refuses is refused, in the Gateway's words.
		long := url.Values{"from": {time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339)}, "to": {time.Now().UTC().Format(time.RFC3339)}}
		if status, _, raw := get(alice, "/me/activity?"+long.Encode()); status != http.StatusBadRequest || !strings.Contains(string(raw), "31 days") {
			t.Fatalf("a 40-day period: %d %s", status, raw)
		}
	})

	t.Run("in the built portal, in a headless Chrome: the activity and the profile as the user sees them", func(t *testing.T) {
		if portal == "" {
			t.Skip("the User Portal is not built (make ui-build)")
		}
		chrome := findChrome()
		if chrome == "" {
			t.Skip("no Chrome: set CHROME, or put google-chrome or chromium on PATH")
		}
		// The portal's period ends 10 s before the page's clock (ADR-0163, increment 5): the
		// events above show once they are that old, as they would for the user.
		if wait := time.Until(recorded.Add(11 * time.Second)); wait > 0 {
			time.Sleep(wait)
		}
		dump := t.TempDir()
		page := startHeadlessChrome(t, chrome)
		page.dump = dump
		page.viewport(1400, 1000)
		page.call("Page.navigate", map[string]any{"url": gateway.baseURL + "/portal/"})
		page.waitTrue("the portal's login form", `!!document.querySelector('input[autocomplete="username"]')`, 30*time.Second)
		page.fill(`input[autocomplete="username"]`, aliceName)
		page.clickButton("Continuer") // the identifier, then the password (ADR-0165)
		page.waitTrue("the password step", `!!document.querySelector('input[autocomplete="current-password"]')`, 10*time.Second)
		page.fill(`input[autocomplete="current-password"]`, "alice-password-123")
		page.clickButton("Se connecter")
		section := func(name string) string {
			return `[...document.querySelectorAll('nav[aria-label="Rubriques"] button, nav[aria-label="Rubriques"] a')].find((b) => b.innerText.trim().split("\n")[0] === "` + name + `")`
		}
		page.waitTrue("the portal's sections", "!!"+section("Activité"), 30*time.Second)
		page.eval(section("Activité") + ".click(), true")
		rows := `[...document.querySelectorAll("table tbody tr")].map((r) => r.innerText.replace(/\s+/g, " "))`
		page.waitTrue("the activity's rows", rows+".length >= 2", 30*time.Second)
		got := evalString(t, page, "JSON.stringify("+rows+")")
		var lines []string
		if err := json.Unmarshal([]byte(got), &lines); err != nil {
			t.Fatal(err)
		}
		var sawRefusal, sawLogin bool
		for _, l := range lines {
			sawRefusal = sawRefusal || (strings.Contains(l, "Connexion refusée sous votre nom") && strings.Contains(l, aliceName))
			sawLogin = sawLogin || strings.Contains(l, "Réussie")
			if strings.Contains(l, strings.ToUpper(aliceName)) || strings.Contains(l, bobName) {
				t.Fatalf("another's event in the portal: %q", l)
			}
		}
		if !sawRefusal || !sawLogin {
			page.screenshot(dump, "portal-activity.png")
			t.Fatalf("the portal's activity: %q", lines)
		}
		if body := evalString(t, page, "document.body.innerText"); !strings.Contains(body, "N'y figurent pas les gestes d'autres personnes") {
			t.Fatalf("the activity does not say what is not there: %s", body)
		}

		page.eval(section("Profil") + ".click(), true")
		page.waitTrue("the profile", `[...document.querySelectorAll("dd code")].some((c) => c.textContent === `+jsString(aliceName)+`)`, 30*time.Second)
		profile := evalString(t, page, `document.querySelector("section[aria-labelledby='portal-profile-title']").innerText`)
		for _, want := range []string{"Alice Me", "Compte local", "dba", "Non configurée", aliceID} {
			if !strings.Contains(profile, want) {
				page.screenshot(dump, "portal-profile.png")
				t.Fatalf("the portal's profile lacks %q: %s", want, profile)
			}
		}
		// The profile links to the dedicated security page without changing a factor itself.
		if got := evalString(t, page, `JSON.stringify([...document.querySelectorAll("section[aria-labelledby='portal-profile-title'] button")].map((b) => b.textContent))`); got != `["Actualiser","Gérer ma sécurité"]` {
			t.Fatalf("the profile's buttons: %s", got)
		}
		page.clickButton("Gérer ma sécurité")
		page.waitTrue("the security page", `!!document.querySelector("#portal-security-title")`, 10*time.Second)
	})

	t.Run("the profile is the token's user, and a disabled account gets 401", func(t *testing.T) {
		status, h, raw := get(alice, "/me/profile")
		if status != http.StatusOK || h.Get("Cache-Control") != "no-store" {
			t.Fatalf("profile: %d %s", status, raw)
		}
		var p map[string]any
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		roles, _ := p["roles"].([]any)
		mfa, _ := p["mfa"].(map[string]any)
		keys, _ := mfa["securityKeys"].([]any)
		if p["id"] != aliceID || p["username"] != aliceName || p["displayName"] != "Alice Me" || p["identitySource"] != "local" ||
			len(roles) != 1 || roles[0] != "dba" || mfa["totp"] != false || keys == nil || len(keys) != 0 {
			t.Fatalf("profile %s", raw)
		}
		for _, leak := range []string{"argon2", "password", "hash", bobName} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("the profile holds %q: %s", leak, raw)
			}
		}
		if _, err := db.Exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, aliceID); err != nil {
			t.Fatal(err)
		}
		if status, _, raw := get(alice, "/me/profile"); status != http.StatusUnauthorized || strings.Contains(string(raw), aliceName) {
			t.Fatalf("a disabled account's profile: %d %s", status, raw)
		}
		// Bob, still active, is not touched by alice's state.
		if status, _, raw := get(bob, "/me/profile"); status != http.StatusOK || !strings.Contains(string(raw), bobName) {
			t.Fatalf("bob's profile: %d %s", status, raw)
		}
	})
}

// jsString is s as a JavaScript string literal.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
