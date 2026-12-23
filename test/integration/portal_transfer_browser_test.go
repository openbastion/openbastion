package integration_test

// The portal's transfer commands work as shown (ADR-0170, increment 3): the built User Portal,
// served by the Gateway, in a headless Chrome; "Se connecter" on an SSH session; then each
// command the ticket panel shows — sftp, scp both ways, rsync — run as it is written, with the
// ticket the panel shows as password, through the real SSH Proxy to a real target. The files
// arrive intact, and the auditor reads each transfer in the recording.
//
// Only the placeholders (<fichier>, <chemin>, <dossier>) are filled in, and the options that make
// ssh trust a test target without asking are added: the program, its port flag, the host and the
// order of the words are the panel's.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sshTestOptions make an OpenSSH client take the test target's key and the ticket by askpass.
var sshTestOptions = []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
	"-o", "PreferredAuthentications=password", "-o", "PubkeyAuthentication=no", "-o", "LogLevel=ERROR"}

// shellWords splits a command the way a POSIX shell would for what the panel writes: words on
// spaces, a single-quoted part kept whole.
func shellWords(t *testing.T, cmd string) []string {
	t.Helper()
	var words []string
	var w strings.Builder
	quoted, any := false, false
	for _, r := range cmd {
		switch {
		case r == '\'':
			quoted, any = !quoted, true
		case r == ' ' && !quoted:
			if any {
				words = append(words, w.String())
				w.Reset()
				any = false
			}
		default:
			w.WriteRune(r)
			any = true
		}
	}
	if quoted {
		t.Fatalf("an unbalanced quote in %q", cmd)
	}
	if any {
		words = append(words, w.String())
	}
	return words
}

func TestPortalTransfers_TheCommandsTheTicketPanelShows_WorkAsShown(t *testing.T) {
	for _, bin := range []string{"sftp", "scp", "rsync"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	root := repoRoot(t)
	portal := filepath.Join(root, "web", "user-portal", "dist")
	if _, err := os.Stat(filepath.Join(portal, "index.html")); err != nil {
		t.Skip("the User Portal is not built (make ui-build)")
	}
	chrome := findChrome()
	if chrome == "" {
		t.Skip("no Chrome: set CHROME, or put google-chrome or chromium on PATH")
	}

	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-170")
	}
	audit := startService(t, root, bins["audit"], "19592")
	vault := startService(t, root, bins["vault"], "19591", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19593", "AUDIT_URL="+audit.baseURL)
	authz := startService(t, root, bins["authz"], "19593")
	authn := startService(t, root, bins["authn"], "19597", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "19599", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "19595", "19596", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:19599", "RECORDING_POLICY=required")
	broker := startService(t, root, bins["broker"], "19594", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19595")
	gateway := startService(t, root, bins["gateway"], "19598", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:19599", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"USER_PORTAL_DIR="+portal, "SESSION_ACTION_BURST=50", "SESSION_ACTION_RATE_PER_MINUTE=60")

	const accountID = "acc_portal_transfer"
	targetAddr := startTransferTarget(t, "app", "app-pw")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+accountID, "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "session-auditor", "recording:session:*", "allow")
	onboardAccountFull(t, vault.baseURL, accountID, "Serveur de fichiers", "app", targetAddr, "app-pw", []string{"vault-admin"})
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, "auditor", "Auditor", "aud-password-123", []string{"session-auditor"})
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gateway.baseURL, "auditor", "aud-password-123")
	sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, accountID)
	if status != http.StatusCreated {
		t.Fatalf("create session: %d", status)
	}

	dump := t.TempDir()
	page := startHeadlessChrome(t, chrome)
	page.dump = dump
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": gateway.baseURL + "/portal/"})
	page.waitTrue("the portal's login form", `!!document.querySelector('input[autocomplete="username"]')`, 30*time.Second)
	page.fill(`input[autocomplete="username"]`, "operator")
	page.clickButton("Continuer")
	page.waitTrue("the password step", `!!document.querySelector('input[autocomplete="current-password"]')`, 10*time.Second)
	page.fill(`input[autocomplete="current-password"]`, "op-password-123")
	page.clickButton("Se connecter")
	section := func(name string) string {
		return `[...document.querySelectorAll('nav[aria-label="Rubriques"] button, nav[aria-label="Rubriques"] a')].find((b) => b.innerText.trim().split("\n")[0] === "` + name + `")`
	}
	page.waitTrue("the portal's sections", "!!"+section("Sessions"), 30*time.Second)
	page.eval(section("Sessions") + ".click(), true")
	connectButton := `[...document.querySelectorAll("table tbody tr button")].find((b) => b.innerText.trim() === "Se connecter")`
	page.waitTrue("the session's Se connecter", "!!"+connectButton, 30*time.Second)

	// connect clicks "Se connecter" and returns the ticket and the commands the panel then shows.
	// Each click is a new ticket: one connection each.
	previous := ""
	connect := func(t *testing.T) (string, []string) {
		t.Helper()
		page.eval(connectButton + ".click(), true")
		ticketNow := `((document.querySelector('[data-testid="ssh-ticket"]') || {}).textContent || "")`
		page.waitTrue("a new ticket", ticketNow+` !== "" && `+ticketNow+` !== `+fmt.Sprintf("%q", previous), 15*time.Second)
		ticket := evalString(t, page, ticketNow)
		previous = ticket
		raw := evalString(t, page, `JSON.stringify([...document.querySelector('section[aria-label="Transférer des fichiers"]').querySelectorAll("code")].map((c) => c.textContent))`)
		var commands []string
		if err := json.Unmarshal([]byte(raw), &commands); err != nil {
			t.Fatal(err)
		}
		return ticket, commands
	}

	ticket, commands := connect(t)
	want := []string{
		"sftp -P 19596 127.0.0.1",
		"scp -P 19596 <fichier> 127.0.0.1:<chemin>",
		"scp -P 19596 127.0.0.1:<chemin> <fichier>",
		"rsync -a -e 'ssh -p 19596' <dossier>/ 127.0.0.1:<chemin>/",
	}
	if strings.Join(commands, "\n") != strings.Join(want, "\n") {
		page.screenshot(dump, "portal-transfers.png")
		t.Fatalf("the panel shows %q, want %q", commands, want)
	}

	work := t.TempDir()
	remote := t.TempDir() // the target serves this machine's filesystem
	content := []byte("le rapport trimestriel\n" + strings.Repeat("x", 50000))
	upload := filepath.Join(work, "rapport.txt")
	if err := os.WriteFile(upload, content, 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(work, "dossier")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "note.txt"), []byte("une note\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// run runs a command of the panel: its words, the placeholders filled, the test options added
	// to ssh (after the program for sftp and scp, inside -e for rsync).
	run := func(t *testing.T, ticket, stdin, shown string, fill map[string]string) {
		t.Helper()
		words := shellWords(t, shown)
		for i, w := range words {
			for k, v := range fill {
				w = strings.ReplaceAll(w, k, v)
			}
			words[i] = w
		}
		args := words[1:]
		switch words[0] {
		case "sftp", "scp":
			args = append(append([]string{}, sshTestOptions...), args...)
		case "rsync":
			for i, w := range args {
				if strings.HasPrefix(w, "ssh ") {
					args[i] = "ssh " + strings.Join(sshTestOptions, " ") + strings.TrimPrefix(w, "ssh")
				}
			}
		}
		if out, err := withTicket(t, ticket, stdin, words[0], args...); err != nil {
			t.Fatalf("%s (shown %q): %v\n%s", words[0], shown, err, out)
		}
	}

	t.Run("sftp, as shown", func(t *testing.T) {
		run(t, ticket, fmt.Sprintf("put %s %s/via-sftp.txt\nbye\n", upload, remote), commands[0], nil)
		if got, _ := os.ReadFile(filepath.Join(remote, "via-sftp.txt")); string(got) != string(content) {
			t.Fatalf("sftp: %d bytes arrived, want %d", len(got), len(content))
		}
	})
	t.Run("scp up, then down, as shown", func(t *testing.T) {
		tk, _ := connect(t)
		run(t, tk, "", commands[1], map[string]string{"<fichier>": upload, "<chemin>": remote + "/via-scp.txt"})
		tk, _ = connect(t)
		back := filepath.Join(work, "back.txt")
		run(t, tk, "", commands[2], map[string]string{"<chemin>": remote + "/via-scp.txt", "<fichier>": back})
		if got, _ := os.ReadFile(back); string(got) != string(content) {
			t.Fatalf("scp: %d bytes came back, want %d", len(got), len(content))
		}
	})
	t.Run("rsync, as shown", func(t *testing.T) {
		tk, _ := connect(t)
		run(t, tk, "", commands[3], map[string]string{"<dossier>": folder, "<chemin>": remote + "/synchro"})
		if got, _ := os.ReadFile(filepath.Join(remote, "synchro", "note.txt")); string(got) != "une note\n" {
			t.Fatalf("rsync: %q", got)
		}
	})
	t.Run("a ticket the panel showed opens one connection only", func(t *testing.T) {
		tk, _ := connect(t)
		run(t, tk, "bye\n", commands[0], nil)
		out, err := withTicket(t, tk, "bye\n", "sftp", append(append([]string{}, sshTestOptions...), "-P", "19596", "127.0.0.1")...)
		if err == nil {
			t.Fatalf("a used ticket opened a second connection:\n%s", out)
		}
	})
	t.Run("the auditor reads what the panel said is kept", func(t *testing.T) {
		var all string
		waitUntil(t, 10*time.Second, "the transfers in the recording", func() bool {
			status, _, page := gatewayGetRecording(t, gateway.baseURL, auditorToken, sess.ID, "?pageSize=200")
			all = strings.Join(page.commands(), "\n")
			return status == http.StatusOK && strings.Contains(all, " ended: exit ")
		})
		sum := shaHex(content)
		for _, want := range []string{
			fmt.Sprintf("sftp upload %q (%d bytes, sha256 %s)", remote+"/via-sftp.txt", len(content), sum),
			fmt.Sprintf("sftp upload %q (%d bytes, sha256 %s)", remote+"/via-scp.txt", len(content), sum),
			fmt.Sprintf("sftp download %q (%d bytes, sha256 %s)", remote+"/via-scp.txt", len(content), sum),
			fmt.Sprintf("rsync upload to %q (options ", remote+"/synchro/"),
			fmt.Sprintf("rsync upload to %q ended: exit 0, ", remote+"/synchro/"),
		} {
			if !strings.Contains(all, want) {
				t.Fatalf("the recording lacks %q:\n%s", want, all)
			}
		}
		if strings.Contains(all, "le rapport trimestriel") {
			t.Fatal("a file's content is in the recording: the panel says it is never kept")
		}
	})
}
