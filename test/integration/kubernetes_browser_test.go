package integration_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ADR-0238, in Chromium: both applications as the Gateway serves them, under its own policy, to a
// real cluster through the real services over mutual TLS.
func TestKubernetesShell_InAHeadlessBrowser_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	admin, portal, chrome := filepath.Join(root, "web", "admin-ui", "dist"), filepath.Join(root, "web", "user-portal", "dist"), findChrome()
	for _, dir := range []string{admin, portal} {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil || chrome == "" {
			if os.Getenv("OPENBASTION_KUBERNETES_REQUIRED") != "" {
				t.Fatalf("the Kubernetes browser test needs Chrome (%q) and %s", chrome, dir)
			}
			t.Skip("Chrome or a built application is missing: ", dir)
		}
	}
	rig := startKubernetesRig(t, 20900, admin, portal)
	account := rig.account("browser", nil)
	id := rig.session(account)
	page := startHeadlessChrome(t, chrome)
	page.dump = os.Getenv("KUBERNETES_BROWSER_DUMP")
	page.viewport(1400, 1000)
	line := func(text string) {
		t.Helper()
		// busybox's shell drops the line being typed when its window is resized, and the page sends the size
		// it settles on up to a second after the first.
		time.Sleep(1500 * time.Millisecond)
		page.call("Input.insertText", map[string]any{"text": text})
		typeLine(page, "")
	}

	// A page loaded again has lost its token: the person signs in each time.
	openInPortal := func(session string) {
		t.Helper()
		page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/portal/sessions/" + session + "/terminal"})
		page.waitTrue("the portal's login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
		page.enterCredentials("alice"+rig.run, "a-long-password")
	}
	openInPortal(id)
	page.waitTrue("the terminal", terminalPaneReady(1), 30*time.Second)

	t.Run("the portal's terminal is a shell of the pod", func(t *testing.T) {
		line("echo portal-$(hostname) | tee /tmp/portal")
		page.waitTrue("the pod's answer", terminalPaneShows(1, "portal-web-0"), 15*time.Second)
		if got := rig.cluster.inPod(t, "web-0", "cat /tmp/portal"); got != "portal-web-0" {
			t.Fatalf("the pod holds %q", got)
		}
		page.screenshot(page.dump, "kubernetes-portal.png")
	})

	t.Run("nothing axe finds", func(t *testing.T) {
		injectPortalAxe(t, page, root)
		if found := evalString(t, page, `(async () => { const found = await axe.run(document.querySelector('section[aria-labelledby="portal-terminal-title"]'));
			return JSON.stringify(found.violations.map((v) => [v.id, v.nodes.map((n) => n.target + " " + n.failureSummary)])); })()`); found != "[]" {
			t.Errorf("accessibility: %s", found)
		}
	})

	t.Run("a session ended elsewhere says so", func(t *testing.T) {
		rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
		page.waitTrue("the reason", shows("La session a été terminée."), 15*time.Second)
	})

	t.Run("a shell that is refused says why", func(t *testing.T) {
		refused := rig.session(rig.account("node", func(_, kubernetes map[string]any) { kubernetes["pod"] = "node-0" }))
		openInPortal(refused)
		page.waitTrue("the reason", shows("Ce conteneur peut agir sur le nœud du cluster, et ce compte n'y est pas autorisé."), 30*time.Second)
		page.screenshot(page.dump, "kubernetes-refused.png")
	})

	t.Run("the pod is chosen in the portal", func(t *testing.T) {
		picked := rig.session(rig.account("picked", func(body, kubernetes map[string]any) {
			delete(kubernetes, "pod")
			kubernetes["podSelector"], body["initialSecret"] = "app=web", []byte(rig.cluster.token(t, "picker"))
		}))
		openInPortal(picked)
		page.waitTrue("the pods", shows("Dans quel pod ouvrir le shell ?"), 30*time.Second)
		if got := evalString(t, page, `[...document.querySelectorAll('[aria-label="Dans quel pod ouvrir le shell ?"] button')].map((b) => b.innerText.trim()).join()`); got != "web-0,web-1" {
			t.Fatalf("offered %q", got)
		}
		injectPortalAxe(t, page, root)
		if found := evalString(t, page, `(async () => JSON.stringify((await axe.run(document.querySelector('section[aria-labelledby="portal-terminal-title"]'))).violations.map((v) => [v.id, v.nodes.map((n) => n.target + " " + n.failureSummary)])))()`); found != "[]" {
			t.Errorf("accessibility: %s", found)
		}
		page.screenshot(page.dump, "kubernetes-choose.png")
		page.clickButton("web-1")
		page.waitTrue("the terminal", terminalPaneReady(1), 30*time.Second)
		line("echo picked-$(hostname)")
		page.waitTrue("the pod's answer", terminalPaneShows(1, "picked-web-1"), 15*time.Second)
	})

	created := "acc_0_k8s_form_" + rig.run // first in the list, which shows twenty
	t.Run("an administrator onboards a pod, then allows its node", func(t *testing.T) {
		page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
		page.signIn("admin"+rig.run, "a-long-password")
		page.clickButton("Accès privilégiés")
		page.waitTrue("the accounts", shows("Enregistrer un compte"), 15*time.Second)
		page.clickButton("Enregistrer un compte")
		page.waitTrue("the form", `!!document.querySelector("#onboard-protocol")`, 5*time.Second)
		page.choose("#onboard-protocol", "kubernetes")
		page.waitTrue("the pod's fields", `!!document.querySelector("#onboard-pod")`, 5*time.Second)
		for field, value := range map[string]string{"id": created, "name": created, "target": rig.cluster.addr, "username": "openbastion", "namespace": "shop", "pod": "node-0", "container": "app",
			"command": "/bin/sh", "server-name": "kubernetes", "authority": rig.cluster.authority, "secret": rig.token} {
			page.fill("#onboard-"+field, value)
		}
		page.screenshot(page.dump, "kubernetes-onboard.png")
		page.eval(`document.querySelector("#onboard-secret").form.requestSubmit(), true`)
		row := fmt.Sprintf(`[...document.querySelectorAll("tr")].find((r) => r.innerText.includes(%q))`, created)
		page.waitTrue("the account", row+` !== undefined && !document.querySelector("#onboard-secret")?.value`, 15*time.Second)
		page.eval(`document.querySelector('[role="tab"]').scrollIntoView({ block: "center", behavior: "instant" }), true`)
		clickBrowserTab(t, page, "Comptes")
		page.waitTrue("the account's actions", row+`?.innerText.includes("Permettre l'accès au nœud")`, 10*time.Second)
		page.eval(`[...` + row + `.querySelectorAll("button")].find((b) => b.innerText.trim() === "Permettre l'accès au nœud").click(), true`)
		page.waitTrue("the confirmation", `document.querySelector('[role="alertdialog"]')?.innerText.includes("`+created+`") === true`, 5*time.Second)
		page.screenshot(page.dump, "kubernetes-node.png")
		page.eval(`[...document.querySelectorAll('[role="alertdialog"] button')].find((b) => b.innerText.trim() === "Permettre l'accès au nœud").click(), true`)
		page.waitTrue("the account's new state", row+`.innerText.includes("Refuser l'accès au nœud")`, 15*time.Second)
	})

	t.Run("the Admin UI opens the same shell", func(t *testing.T) {
		id := rig.session(created)
		page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
		page.signIn("alice"+rig.run, "a-long-password")
		page.showSession(id)
		page.waitTrue("the terminal's button", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir le terminal" && !b.disabled)`, 15*time.Second)
		page.clickButton("Ouvrir le terminal")
		const pane = `document.querySelector('[role="region"][data-phase]')`
		page.waitTrue("the terminal", pane+`?.dataset.phase === "ready"`, 30*time.Second)
		page.eval(pane + `.querySelector("textarea").focus(), true`)
		line("echo admin-$(hostname) | tee /tmp/admin")
		page.waitTrue("the pod's answer", pane+`.querySelector(".xterm-rows").textContent.includes("admin-node-0")`, 15*time.Second)
		page.screenshot(page.dump, "kubernetes-admin.png")
		page.clickButton("Fermer le terminal")
		waitUntil(t, 10*time.Second, "the shell to end", func() bool { return rig.cluster.inPod(t, "node-0", "ps -o args | grep -c '^/bin/sh' || true") == "0" })
	})
}
