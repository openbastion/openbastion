package integration_test

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The editor lives in a shadow root (ADR-0237): this is where the page keeps it, in the shown tab.
const workbenchEditor = `document.querySelector('[role="tabpanel"][data-state="active"] [data-slot="workbench-editor"]').shadowRoot`

// writeStatement replaces what the editor holds, with the keyboard, and leaves the cursor after it.
func writeStatement(page *cdpPage, text string) {
	page.t.Helper()
	page.eval(workbenchEditor + `.querySelector(".cm-content").focus(), true`)
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "code": "KeyA", "key": "a", "windowsVirtualKeyCode": 65, "modifiers": 2, "commands": []string{"selectAll"}})
	page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "KeyA", "key": "a", "windowsVirtualKeyCode": 65, "modifiers": 2})
	page.call("Input.insertText", map[string]any{"text": text})
}

func shows(text string) string {
	said, _ := json.Marshal(text)
	return `document.body.innerText.includes(` + string(said) + `)`
}

// ADR-0237 (a), in Chromium: both applications as the Gateway serves them, under its own policy, to a
// real PostgreSQL through the real services over mutual TLS.
func TestDatabaseWorkbench_InAHeadlessBrowser_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	admin, portal, chrome := filepath.Join(root, "web", "admin-ui", "dist"), filepath.Join(root, "web", "user-portal", "dist"), findChrome()
	for _, dir := range []string{admin, portal} {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil || chrome == "" {
			if os.Getenv("OPENBASTION_WORKBENCH_BROWSER_REQUIRED") != "" {
				t.Fatalf("the workbench browser test needs Chrome (%q) and %s", chrome, dir)
			}
			t.Skip("Chrome or a built application is missing: ", dir)
		}
	}
	servers := startMySQLTargets(t)
	keys := startRedisTargets(t)
	documents := startMongoDBTargets(t)
	batches := startSQLServerTargets(t)
	rig := startWorkbenchRig(t, 20680, admin, portal, servers[0].Authority, servers[1].Authority, keys[0].Authority, keys[1].Authority, documents[0].Authority, documents[1].Authority, batches[0].Authority, batches[1].Authority)
	const hostile = `<img src=x onerror="window.hacked=1">`
	rig.target.Psql(t, `CREATE TABLE public.notes (id int PRIMARY KEY, body text); INSERT INTO public.notes VALUES (7, '`+hostile+`'); GRANT ALL ON public.notes TO app;`)
	connections := func() string {
		return rig.target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app'")
	}
	id := rig.session(rig.good)
	page := startHeadlessChrome(t, chrome)
	page.dump = os.Getenv("WORKBENCH_BROWSER_DUMP")
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/portal/sessions/" + id + "/workbench"})
	page.waitTrue("the portal's login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	page.enterCredentials("alice"+rig.run, "a-long-password")
	const listed = `[...document.querySelectorAll('nav[aria-label="Explorateur"] button')].some((b) => b.innerText.startsWith("notes"))`
	page.waitTrue("the tables of the database", listed, 30*time.Second)

	t.Run("a statement typed and run with the keyboard shows its rows, as text", func(t *testing.T) {
		writeStatement(page, "SELECT id, body FROM notes")
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "code": "Enter", "key": "Enter", "windowsVirtualKeyCode": 13, "modifiers": 2})
		page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Enter", "key": "Enter", "windowsVirtualKeyCode": 13, "modifiers": 2})
		page.waitTrue("the row", shows(hostile), 15*time.Second)
		if got := string(page.eval(`window.hacked === undefined && !document.querySelector('[role="tabpanel"] img')`)); got != "true" {
			t.Error("a value of the database became part of the page")
		}
		page.screenshot(page.dump, "workbench-portal.png")
	})

	t.Run("the editor is drawn under the Gateway's own policy", func(t *testing.T) {
		if got := evalString(t, page, `(() => { const s = document.createElement("style"); s.textContent = "body { --policy-probe: open }"; document.head.append(s);
			const v = getComputedStyle(document.body).getPropertyValue("--policy-probe"); s.remove(); return v; })()`); got != "" {
			t.Fatal("the page applies an inline style element: this subtest proves nothing")
		}
		if got := evalString(t, page, `(() => { const e = `+workbenchEditor+`; return [getComputedStyle(e.querySelector(".cm-scroller")).display, getComputedStyle(e.querySelector(".cm-content")).whiteSpace].join(" "); })()`); got != "flex break-spaces" {
			t.Errorf("the editor is drawn as %q", got)
		}
		if got := string(page.eval(workbenchEditor + `.querySelector(".cm-editor").getBoundingClientRect().height > 150`)); got != "true" {
			t.Error("the editor has no room for a statement")
		}
		if got := string(page.eval(`(() => { const words = [...` + workbenchEditor + `.querySelectorAll(".cm-line span")]; return words.some((w) => w.textContent === "SELECT" && getComputedStyle(w).fontWeight === "600"); })()`)); got != "true" {
			t.Error("the keywords are not distinguished")
		}
	})

	t.Run("what the database refuses is said, and a long statement stops on a click", func(t *testing.T) {
		writeStatement(page, "INSERT INTO notes VALUES (8, 'x')")
		page.clickButton("Exécuter")
		page.waitTrue("the refusal", shows("25006")+` && `+shows("Refusée par la base"), 15*time.Second)
		writeStatement(page, "SELECT pg_sleep(600)")
		page.clickButton("Exécuter")
		page.waitTrue("the stop button", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Arrêter")`, 10*time.Second)
		active := func() string {
			return rig.target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app' AND state = 'active'")
		}
		waitUntil(t, 10*time.Second, "the statement to run on the target", func() bool { return active() == "1" })
		page.clickButton("Arrêter")
		page.waitTrue("the end of the statement", shows("Arrêtée"), 15*time.Second)
		if n := active(); n != "0" {
			t.Errorf("%s statement(s) still run on the target", n)
		}
	})

	t.Run("nothing axe finds, wide or narrow", func(t *testing.T) {
		injectPortalAxe(t, page, root)
		for _, width := range []int{1400, 400} {
			page.viewport(width, 900)
			time.Sleep(300 * time.Millisecond)
			if found := evalString(t, page, `(async () => { const found = await axe.run(document.querySelector('section[aria-labelledby="portal-workbench-title"]'));
				return JSON.stringify(found.violations.map((v) => [v.id, v.nodes.map((n) => n.target + " " + n.failureSummary)])); })()`); found != "[]" {
				t.Errorf("accessibility at %d: %s", width, found)
			}
			if string(page.eval(`document.documentElement.scrollWidth <= innerWidth`)) != "true" {
				t.Errorf("the page is wider than a screen of %d", width)
			}
		}
		page.screenshot(page.dump, "workbench-narrow.png")
		page.viewport(1400, 1000)
	})

	t.Run("leaving the page closes the connection", func(t *testing.T) {
		if n := connections(); n != "1" {
			t.Fatalf("%s connection(s) before", n)
		}
		page.clickButton("Fermer l'atelier")
		waitUntil(t, 10*time.Second, "the connection to close", func() bool { return connections() == "0" })
	})

	t.Run("the Admin UI changes a cell by the statement it showed", func(t *testing.T) {
		rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+rig.good+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
		page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
		page.signIn("alice"+rig.run, "a-long-password")
		page.showSession(id)
		page.waitTrue("the session", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'atelier" && !b.disabled)`, 15*time.Second)
		page.clickButton("Ouvrir l'atelier")
		page.waitTrue("the tables of the database", listed, 30*time.Second)
		page.eval(`[...document.querySelectorAll('nav[aria-label="Explorateur"] button')].find((b) => b.innerText.startsWith("notes")).click(), true`)
		page.waitTrue("the structure", shows("PRIMARY KEY (id)"), 15*time.Second)
		page.clickButton("Voir les lignes")
		page.waitTrue("the row", shows(hostile), 15*time.Second)
		page.screenshot(page.dump, "workbench-admin.png")
		page.eval(`[...document.querySelectorAll('[role="tabpanel"] table button')].find((b) => b.innerText.includes("<img")).click(), true`)
		page.waitTrue("the value", `!!document.querySelector('[role="dialog"]')`, 5*time.Second)
		page.clickButton("Modifier")
		page.waitTrue("the new value's field", `!!document.querySelector('[role="dialog"] textarea')`, 5*time.Second)
		page.fill(`[role="dialog"] textarea`, "l'atelier")
		page.waitTrue("the statement that will run", `document.querySelector('[role="dialog"]').innerText.includes("'l''atelier' WHERE \"id\" = '7'")`, 5*time.Second)
		if got := rig.target.Psql(t, "SELECT body FROM notes"); got != hostile {
			t.Fatalf("the row changed before the confirmation: %s", got)
		}
		page.screenshot(page.dump, "workbench-edit.png")
		page.clickButton("Exécuter cette requête")
		waitUntil(t, 10*time.Second, "the change", func() bool { return rig.target.Psql(t, "SELECT body FROM notes") == "l'atelier" })
	})

	t.Run("a session ended elsewhere says so, and is not reconnected", func(t *testing.T) {
		rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
		page.waitTrue("the reason", shows("La session a été terminée."), 15*time.Second)
		if n := connections(); n != "0" {
			t.Errorf("%s connection(s) after the end", n)
		}
	})

	for _, target := range servers {
		t.Run("a cell changed on "+target.Flavour, func(t *testing.T) {
			target.Admin(t, "CREATE TABLE shop.notes (`the id` varbinary(4) PRIMARY KEY, body text); INSERT INTO shop.notes VALUES (0x00ff, '"+hostile+"'); GRANT ALL ON shop.* TO app")
			account, session := rig.mysqlAccount(t, target, target.Flavour, target.Fingerprint)
			rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
			page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
			page.signIn("alice"+rig.run, "a-long-password")
			page.showSession(session)
			page.waitTrue("the session", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'atelier" && !b.disabled)`, 15*time.Second)
			page.clickButton("Ouvrir l'atelier")
			page.waitTrue("the tables of the account's database, opened first", listed, 30*time.Second)
			page.eval(`[...document.querySelectorAll('nav[aria-label="Explorateur"] button')].find((b) => b.innerText.startsWith("notes")).click(), true`)
			page.waitTrue("the structure", shows("PRIMARY KEY (`the id`)"), 15*time.Second)
			page.clickButton("Voir les lignes")
			page.waitTrue("the row", shows(hostile)+" && "+shows("0x00ff"), 15*time.Second)
			page.screenshot(page.dump, "workbench-"+target.Flavour+".png")
			page.eval(`[...document.querySelectorAll('[role="tabpanel"] table button')].find((b) => b.innerText.includes("<img")).click(), true`)
			page.waitTrue("the value", `!!document.querySelector('[role="dialog"]')`, 5*time.Second)
			page.clickButton("Modifier")
			page.waitTrue("the new value's field", `!!document.querySelector('[role="dialog"] textarea')`, 5*time.Second)
			page.fill(`[role="dialog"] textarea`, `l'atelier \ é`)
			page.clickButton("Exécuter cette requête")
			waitUntil(t, 10*time.Second, "the change", func() bool {
				return target.Admin(t, "SELECT HEX(body) FROM shop.notes") == strings.ToUpper(hex.EncodeToString([]byte(`l'atelier \ é`)))
			})
		})
	}

	for _, target := range keys {
		t.Run("a value changed on "+target.Flavour, func(t *testing.T) {
			target.Admin(t, "ACL", "SETUSER", "app", "+@all")
			target.Admin(t, "HSET", "the key", "body", hostile)
			account, session := rig.redisAccount(t, target, target.Flavour, target.Fingerprint)
			rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
			page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
			page.signIn("alice"+rig.run, "a-long-password")
			page.showSession(session)
			page.waitTrue("the session", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'atelier" && !b.disabled)`, 15*time.Second)
			page.clickButton("Ouvrir l'atelier")
			page.waitTrue("the keys", `[...document.querySelectorAll('nav[aria-label="Explorateur"] button')].some((b) => b.innerText === "the key")`, 30*time.Second)
			page.eval(`[...document.querySelectorAll('nav[aria-label="Explorateur"] button')].find((b) => b.innerText === "the key").click(), true`)
			page.waitTrue("what the key holds", shows(hostile), 15*time.Second)
			if got := string(page.eval(`window.hacked === undefined && !document.querySelector('[role="tabpanel"] img')`)); got != "true" {
				t.Error("a value of the target became part of the page")
			}
			page.screenshot(page.dump, "workbench-"+target.Flavour+".png")
			page.eval(`[...document.querySelectorAll('[role="tabpanel"] table button')].find((b) => b.innerText.includes("<img")).click(), true`)
			page.waitTrue("the value", `!!document.querySelector('[role="dialog"]')`, 5*time.Second)
			page.clickButton("Modifier")
			page.waitTrue("the new value's field", `!!document.querySelector('[role="dialog"] textarea')`, 5*time.Second)
			page.fill(`[role="dialog"] textarea`, `l'atelier \ é`)
			page.waitTrue("the command that will run", `document.querySelector('[role="dialog"]').innerText.includes("HSET \"the key\" body ")`, 5*time.Second)
			if got := target.Admin(t, "HGET", "the key", "body"); got != hostile {
				t.Fatalf("the value changed before the confirmation: %s", got)
			}
			page.clickButton("Exécuter cette commande")
			waitUntil(t, 10*time.Second, "the change", func() bool { return target.Admin(t, "HGET", "the key", "body") == `l'atelier \ é` })

			page.waitTrue("the key read again", shows(`l'atelier \ é`), 15*time.Second)
			page.waitTrue("the command line", `!!document.querySelector('form input[autocapitalize="none"]')`, 5*time.Second)
			page.fill(`form input[autocapitalize="none"]`, "HLEN \"the key\"")
			page.eval(`document.querySelector('form input[autocapitalize="none"]').focus(), true`)
			page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "Enter", "key": "Enter", "text": "\r", "windowsVirtualKeyCode": 13})
			page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Enter", "key": "Enter", "windowsVirtualKeyCode": 13})
			page.waitTrue("the command run with the keyboard", `[...document.querySelectorAll("pre")].some((p) => p.textContent.includes('HLEN "the key"'))`, 15*time.Second)
			page.screenshot(page.dump, "workbench-"+target.Flavour+"-command.png")
		})
	}

	for _, target := range documents {
		t.Run("a document changed on "+target.Flavour, func(t *testing.T) {
			target.Shop(t, `db.notes.insertOne({_id: 7, n: Long("9007199254740993"), body: '`+hostile+`'}).acknowledged`)
			account, session := rig.mongoAccount(t, target, target.Flavour, target.Fingerprint)
			rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
			page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
			page.signIn("alice"+rig.run, "a-long-password")
			page.showSession(session)
			page.waitTrue("the session", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'atelier" && !b.disabled)`, 15*time.Second)
			page.clickButton("Ouvrir l'atelier")
			page.waitTrue("the collections", `[...document.querySelectorAll('nav button')].some((b) => b.innerText === "notes")`, 30*time.Second)
			page.eval(`[...document.querySelectorAll('nav button')].find((b) => b.innerText === "notes").click(), true`)
			page.clickButton("Exécuter")
			page.waitTrue("the documents", shows("onerror"), 15*time.Second)
			if got := string(page.eval(`window.hacked === undefined && !document.querySelector('[role="tabpanel"] img')`)); got != "true" {
				t.Error("a value of the target became part of the page")
			}
			injectPortalAxe(t, page, root)
			for _, width := range []int{390, 1400} {
				page.viewport(width, 1000)
				time.Sleep(300 * time.Millisecond)
				page.eval(`document.querySelector("nav:has(+ div form)").scrollIntoView(), true`)
				if found := evalString(t, page, `(async () => { const found = await axe.run(document.querySelector("nav:has(+ div form)").parentElement); return JSON.stringify(found.violations.map((v) => [v.id, v.nodes[0].html])) })()`); found != "[]" {
					t.Errorf("%d px: %s", width, found)
				}
				page.screenshot(page.dump, fmt.Sprintf("workbench-%s-%d.png", target.Flavour, width))
			}
			page.eval(`[...document.querySelectorAll('[role="tabpanel"] table button')].find((b) => b.innerText.includes("<img")).click(), true`)
			page.waitTrue("the document", `!!document.querySelector('[role="dialog"]')`, 5*time.Second)
			page.clickButton("Modifier")
			page.waitTrue("the new document's field", `!!document.querySelector('[role="dialog"] textarea')`, 5*time.Second)
			page.eval(`(() => { const field = document.querySelector('[role="dialog"] textarea'); const changed = field.value.replace(/"body": .*/, '"body": "l\'atelier é"'); Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set.call(field, changed); field.dispatchEvent(new Event("input", { bubbles: true })); return true; })()`)
			page.waitTrue("the command that will run", `document.querySelector('[role="dialog"] pre')?.textContent.includes("l'atelier é")`, 5*time.Second)
			page.screenshot(page.dump, "workbench-"+target.Flavour+"-change.png")
			if got := target.Shop(t, `db.notes.findOne({_id: 7}).body.startsWith("<img")`); got != "true" {
				t.Fatal("the document changed before the confirmation")
			}
			page.clickButton("Exécuter cette commande")
			waitUntil(t, 10*time.Second, "the change", func() bool {
				return target.Shop(t, `[db.notes.findOne({_id: 7}).body, String(db.notes.findOne({_id: 7}).n), db.notes.countDocuments()]`) == `["l'atelier é","9007199254740993",1]`
			})
		})
	}

	for _, target := range batches {
		t.Run("a cell changed on SQL Server "+target.Flavour, func(t *testing.T) {
			target.Shop(t, "CREATE TABLE [a]]b] ([x]]y] nvarchar(20) NOT NULL PRIMARY KEY, body nvarchar(max), raw varbinary(8))\nINSERT INTO [a]]b] VALUES (N'l''é', N'"+hostile+"', 0x00ff), (N'other', N'kept', 0x01)")
			_, session := rig.sqlserverAccount(t, target, "app", target.Fingerprint, "read_write")
			page.call("Page.navigate", map[string]any{"url": rig.gateway.url + "/ui/"})
			page.signIn("alice"+rig.run, "a-long-password")
			page.showSession(session)
			page.waitTrue("the session", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'atelier" && !b.disabled)`, 15*time.Second)
			page.clickButton("Ouvrir l'atelier")
			page.waitTrue("the tables", `[...document.querySelectorAll('nav button')].some((b) => b.innerText.startsWith("a]b"))`, 30*time.Second)
			page.eval(`[...document.querySelectorAll('nav button')].find((b) => b.innerText.startsWith("a]b")).click(), true`)
			page.waitTrue("its key", shows("PRIMARY KEY ([x]]y])"), 15*time.Second)
			page.clickButton("Voir les lignes")
			page.waitTrue("the rows", shows("onerror"), 15*time.Second)
			if got := string(page.eval(`window.hacked === undefined && !document.querySelector('[role="tabpanel"] img')`)); got != "true" {
				t.Error("a value of the target became part of the page")
			}
			injectPortalAxe(t, page, root)
			for _, width := range []int{390, 1400} {
				page.viewport(width, 1000)
				time.Sleep(300 * time.Millisecond)
				page.eval(`document.querySelector('[data-slot="workbench-editor"]').scrollIntoView(), true`)
				if found := evalString(t, page, `(async () => { const found = await axe.run(document.querySelector('[data-slot="workbench-editor"]').parentElement.parentElement); return JSON.stringify(found.violations.map((v) => [v.id, v.nodes[0].html])) })()`); found != "[]" {
					t.Errorf("%d px: %s", width, found)
				}
				page.screenshot(page.dump, fmt.Sprintf("workbench-sqlserver-%s-%d.png", target.Flavour, width))
			}
			page.eval(`[...document.querySelectorAll('[role="tabpanel"] table button')].find((b) => b.innerText.includes("<img")).click(), true`)
			page.waitTrue("the value", `!!document.querySelector('[role="dialog"]')`, 5*time.Second)
			page.clickButton("Modifier")
			page.waitTrue("the new value's field", `!!document.querySelector('[role="dialog"] textarea')`, 5*time.Second)
			page.fill(`[role="dialog"] textarea`, `l'atelier \ é 你`)
			page.clickButton("Exécuter cette requête")
			waitUntil(t, 10*time.Second, "the change", func() bool {
				return target.Shop(t, "SELECT CONCAT(body, '|', CONVERT(varchar(20), raw, 1)) FROM [a]]b] ORDER BY [x]]y]") == "l'atelier \\ é 你|0x00FF\nkept|0x01"
			})
			// The target shows the change before the page has its answer, and a running statement hides this button.
			page.waitTrue("the end of the change", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Plan d'exécution" && !b.disabled)`, 15*time.Second)
			page.clickButton("Plan d'exécution")
			page.waitTrue("the plan", `[...document.querySelectorAll("pre")].some((p) => p.textContent.includes("|--Clustered Index Scan"))`, 15*time.Second)
			page.screenshot(page.dump, "workbench-sqlserver-"+target.Flavour+"-plan.png")
		})
	}

	if recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK); !strings.Contains(recording, "SELECT id, body FROM notes") || !strings.Contains(recording, "pg_sleep(600)") {
		t.Error("the record does not hold what was typed")
	}
}
