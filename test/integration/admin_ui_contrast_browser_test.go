package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// contrastFindings is what axe-core says of the text of the page as Chromium draws it: the colour, what is
// really behind it, and the ratio. A design token is right or wrong only on the surface it lands on.
const contrastFindings = `(async () => {
	await Promise.all(document.getAnimations().map((a) => a.finished.catch(() => {})));
	const found = await axe.run(document, { runOnly: ["color-contrast"] });
	return JSON.stringify(found.violations.flatMap((v) => v.nodes.flatMap((n) => n.any.map((c) =>
		c.data.contrastRatio + ":1 " + c.data.fgColor + " on " + c.data.bgColor + " " + n.html.slice(0, 110)))));
})()`

// sidebarIconFindings is the same question for the icons of the sidebar, which axe-core does not read: they
// need 3:1 (WCAG 1.4.11), and the sidebar stays navy in the light theme, where the page's greys are dark.
const sidebarIconFindings = `(() => {
	const canvas = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
	const light = (color) => { canvas.clearRect(0, 0, 1, 1); canvas.fillStyle = color; canvas.fillRect(0, 0, 1, 1);
		const [r, g, b] = [...canvas.getImageData(0, 0, 1, 1).data].map((v) => v / 255).map((v) => v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
		return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
	const behind = (e) => { for (; e; e = e.parentElement) { const c = getComputedStyle(e).backgroundColor; if (!/, 0\)$|transparent/.test(c)) return c; } return "white"; };
	const icons = [...document.querySelectorAll("aside button svg")].filter((s) => s.getBoundingClientRect().width > 0);
	if (!icons.length) return JSON.stringify(["no icon in the sidebar: this check reads nothing"]);
	return JSON.stringify(icons.flatMap((s) => { const [a, b] = [light(getComputedStyle(s).color), light(behind(s))].sort((x, y) => y - x);
		const ratio = (a + 0.05) / (b + 0.05); return ratio >= 3 ? [] : [ratio.toFixed(2) + ":1 icon in " + s.closest("button").innerText.trim().slice(0, 40)]; }));
})()`

// Every screen of the Admin UI, in both themes, on data the real services answer: no text under WCAG AA.
// The tokens are checked in pairs elsewhere (check-contrast.mjs); this is where a screen puts one on a
// surface nobody had paired it with. The User Portal has the same walk of its own.
func TestAdminUI_EveryScreenIsReadableInBothThemes(t *testing.T) {
	root := repoRoot(t)
	ui, chrome := filepath.Join(root, "web", "admin-ui", "dist"), findChrome()
	if _, err := os.Stat(filepath.Join(ui, "index.html")); err != nil || chrome == "" {
		if os.Getenv("OPENBASTION_WORKBENCH_BROWSER_REQUIRED") != "" {
			t.Fatalf("this test needs Chrome (%q) and %s", chrome, ui)
		}
		t.Skip("Chrome or the built Admin UI is missing: ", ui)
	}
	site := &remoteSite{name: fmt.Sprint("lyon-", time.Now().UnixNano())}
	rig := startWorkbenchRigIn(t, 20960, "127.0.0.0/8", site, ui, "")
	// Every screen, so every right, for the role of this run alone; the review of an emergency access must be named (ADR-0191).
	for i, resource := range []string{"*", "breakglass-review:account:*"} {
		if _, err := rig.db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, $3, '*', 'allow')`, fmt.Sprintf("it-contrast-%d-%s", i, rig.run), "adm"+rig.run, resource); err != nil {
			t.Fatal(err)
		}
	}
	rig.session(rig.good)
	// Every colour of the remote sites (ADR-0250): an agent connected, one that waits, one revoked, and a site
	// whose only agent never came.
	agent := func(site, name string) string {
		t.Helper()
		return rig.gateway.must(rig.admin, http.MethodPost, "/sites/"+site+"/agents", map[string]any{"name": name}, http.StatusCreated)
	}
	agent(site.name, "waits")
	agent(site.name, "revoked")
	rig.gateway.must(rig.admin, http.MethodPost, "/sites/"+site.name+"/agents/revoked/revocation", nil, http.StatusNoContent)
	gone := "gone-" + rig.run
	rig.gateway.must(rig.admin, http.MethodPost, "/sites", map[string]any{"name": gone}, http.StatusCreated)
	enrol := exec.Command(site.bin, "--dir", t.TempDir(), "enroll")
	enrol.Stdin = strings.NewReader(agent(gone, "a1"))
	if out, err := enrol.CombinedOutput(); err != nil {
		t.Fatalf("enrol: %v %s", err, out)
	}
	// Agent Control says since when after its next round, and the page reads the sites once.
	waitUntil(t, 30*time.Second, "the site whose agent never came to be unreachable", func() bool {
		var listed struct {
			Items []struct{ Name, UnreachableSince string }
		}
		if err := json.Unmarshal([]byte(rig.gateway.must(rig.admin, http.MethodGet, "/sites", nil, http.StatusOK)), &listed); err != nil {
			t.Fatal(err)
		}
		for _, s := range listed.Items {
			if s.Name == gone {
				return s.UnreachableSince != ""
			}
		}
		return false
	})

	page := startHeadlessChrome(t, chrome)
	page.dump = os.Getenv("WORKBENCH_BROWSER_DUMP")
	page.viewport(1400, 1400)
	page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
	page.signIn("admin"+rig.run, "a-long-password")
	injectPortalAxe(t, page, root)

	found := map[string][]string{}
	read := func(screen, findings string) {
		t.Helper()
		var lines []string
		if err := json.Unmarshal([]byte(evalString(t, page, findings)), &lines); err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			found[line] = append(found[line], screen)
		}
	}
	for _, theme := range []string{"light", "dark"} {
		page.eval(fmt.Sprintf(`document.documentElement.dataset.theme = %q, true`, theme))
		for _, path := range []string{
			"/overview", "/infrastructure/overview", "/infrastructure/sites", "/security",
			"/access/resources", "/access/accounts", "/access/policies", "/access/requests", "/access/hierarchy", "/access/users",
			"/sessions/live", "/sessions/mine", "/sessions/history", "/sessions/recordings", "/sessions/alerts", "/sessions/reviews", "/sessions/commands",
			"/audit/journal", "/audit/reports", "/audit/evidence", "/audit/retention",
			"/settings/general", "/settings/security", "/settings/identities", "/settings/integrations", "/settings/notifications",
			"/no-such-screen",
		} {
			// The token lives in memory only: a screen is reached by its address without reloading the page.
			page.eval(fmt.Sprintf(`history.pushState(null, "", "/ui%s"), dispatchEvent(new PopStateEvent("popstate")), true`, path))
			page.waitTrue(path, fmt.Sprintf(`location.pathname === "/ui%s" && !!document.querySelector("main h1") && !document.querySelector('main [aria-busy="true"]')`, path), 20*time.Second)
			time.Sleep(500 * time.Millisecond) // what the services answer replaces what the screen shows while it asks
			name := theme + " " + path
			if path == "/infrastructure/sites" {
				page.eval(`document.querySelector('main [role="checkbox"][aria-checked="false"], main input[type="checkbox"]:not(:checked)')?.click(), true`)
				page.waitTrue("every state of a site and of an agent", `["Joignable", "Injoignable depuis", "Connecté", "Déconnecté", "À enrôler", "Révoqué"].every((s) => document.querySelector("main").innerText.includes(s))`, 20*time.Second)
			}
			if string(page.eval(`!!document.querySelector('[data-status="403"]')`)) == "true" {
				t.Errorf("%s is refused to this user: its screen was not read", name)
			}
			read(name, contrastFindings)
			page.screenshot(page.dump, "contrast-"+strings.NewReplacer(" ", "-", "/", "-").Replace(name)+".png")
		}
		read(theme+" sidebar", sidebarIconFindings)
	}
	lines := make([]string, 0, len(found))
	for line, screens := range found {
		lines = append(lines, fmt.Sprintf("%s\n    %s", line, strings.Join(screens, ", ")))
	}
	sort.Strings(lines)
	if len(lines) > 0 {
		t.Errorf("%d texts or icons too close to what is behind them:\n%s", len(lines), strings.Join(lines, "\n"))
	}
}
