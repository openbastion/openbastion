package interfaces_test

// The User Portal served by the Gateway under /portal/ (ADR-0075 § 7): the same origin and the
// same strict policy as the Admin UI, each application on its own directory and its own mount, and
// an application that is not configured is not served.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

// appDir builds a directory like a Vite build mounted at prefix, each file marked with who it is.
func appDir(t *testing.T, prefix, who string) string {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<!doctype html><title>`+who+`</title><script type="module" src="`+prefix+`/assets/app.js"></script>`), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte(`console.log("`+who+`")`), 0o644))
	must(os.WriteFile(filepath.Join(filepath.Dir(dir), "secret.txt"), []byte("outside"), 0o644))
	return dir
}

func serve(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/", nil)
	req.URL.Path, req.URL.RawPath = path, ""
	h.ServeHTTP(rec, req)
	return rec
}

func TestPortal_EveryAnswerCarriesTheStrictPolicy_AndTheRoutesGetThePage(t *testing.T) {
	h, err := interfaces.NewPortalHandler(appDir(t, "/portal", "portal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, body, cache string
		status            int
	}{
		{"/portal/", "<title>portal</title>", "no-store", 200},
		{"/portal/index.html", "<title>portal</title>", "no-store", 200},
		{"/portal/resources", "<title>portal</title>", "no-store", 200},
		{"/portal/assets/app.js", `console.log("portal")`, "", 200},
		{"/portal/assets/missing.js", "", "", 404},
	} {
		rec := serve(h, http.MethodGet, c.path)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.body) {
			t.Fatalf("%s: %d %q", c.path, rec.Code, rec.Body.String())
		}
		for k, want := range map[string]string{"Content-Security-Policy": wantCSP, "X-Content-Type-Options": "nosniff",
			"Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"} {
			if got := rec.Header().Get(k); got != want {
				t.Fatalf("%s: %s = %q, want %q", c.path, k, got, want)
			}
		}
		if c.cache != "" && rec.Header().Get("Cache-Control") != c.cache {
			t.Fatalf("%s: Cache-Control %q, want %q", c.path, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
}

func TestPortal_NothingOutsideItsDirectoryOrItsMount_AndOnlyReads(t *testing.T) {
	h, _ := interfaces.NewPortalHandler(appDir(t, "/portal", "portal"))
	for _, path := range []string{"/portal/../secret.txt", "/portal/%2e%2e/secret.txt", "/portal/assets/../../secret.txt", "/portal/..%2fsecret.txt"} {
		if rec := serve(h, http.MethodGet, path); strings.Contains(rec.Body.String(), "outside") {
			t.Fatalf("%s served a file outside the portal directory", path)
		}
	}
	// A path outside the mount, routed here by mistake, gets nothing — not the portal's page.
	for _, path := range []string{"/ui/", "/ui/assets/app.js", "/portalx/", "/", "/portal"} {
		if rec := serve(h, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %q, want 404", path, rec.Code, rec.Body.String())
		}
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if rec := serve(h, m, "/portal/"); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /portal/: %d, want 405", m, rec.Code)
		}
	}
}

func TestNewPortalHandler_RefusesADirectoryThatCannotBeThePortal(t *testing.T) {
	empty := t.TempDir()
	for _, dir := range []string{"", "web/user-portal/dist", "/nonexistent-dir-for-openbastion", empty} {
		if _, err := interfaces.NewPortalHandler(dir); err == nil {
			t.Fatalf("%q accepted", dir)
		}
	}
	// A relative path is refused even when it holds a build: what is served must not depend on
	// the directory the Gateway was started from.
	t.Chdir(filepath.Dir(appDir(t, "/portal", "portal")))
	rel := "."
	entries, _ := os.ReadDir(rel)
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(e.Name(), "index.html")); err == nil {
				rel = e.Name()
			}
		}
	}
	if rel == "." {
		t.Fatal("no build found to try as a relative path")
	}
	if _, err := interfaces.NewPortalHandler(rel); err == nil {
		t.Fatalf("relative %q accepted", rel)
	}
}

// Each application is served only when given, at its own mount, from its own directory.
func TestGateway_ServesEachApplicationOnlyWhenGivenIt_AtItsOwnMount(t *testing.T) {
	ui, _ := interfaces.NewUIHandler(appDir(t, "/ui", "admin"))
	portal, _ := interfaces.NewPortalHandler(appDir(t, "/portal", "portal"))
	type want struct{ ui, portal string } // "" = 404, otherwise the marker served
	for _, c := range []struct {
		name       string
		ui, portal http.Handler
		want       want
	}{
		{"none", nil, nil, want{"", ""}},
		{"Admin UI only", ui, nil, want{"admin", ""}},
		{"portal only", nil, portal, want{"", "portal"}},
		{"both", ui, portal, want{"admin", "portal"}},
	} {
		g := interfaces.NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithUI(c.ui).WithPortal(c.portal)
		routes := g.Routes()
		for _, p := range []struct{ path, want string }{
			{"/ui/", c.want.ui}, {"/ui/assets/app.js", c.want.ui},
			{"/portal/", c.want.portal}, {"/portal/resources", c.want.portal}, {"/portal/assets/app.js", c.want.portal},
		} {
			rec := serve(routes, http.MethodGet, p.path)
			if p.want == "" {
				if rec.Code != http.StatusNotFound {
					t.Fatalf("%s: %s: %d, want 404", c.name, p.path, rec.Code)
				}
				continue
			}
			other := map[string]string{"admin": "portal", "portal": "admin"}[p.want]
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), p.want) || strings.Contains(rec.Body.String(), other) ||
				rec.Header().Get("Content-Security-Policy") != wantCSP {
				t.Fatalf("%s: %s: %d %q %q", c.name, p.path, rec.Code, rec.Body.String(), rec.Header().Get("Content-Security-Policy"))
			}
		}
	}
}
