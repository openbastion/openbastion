package integration_test

// ADR-0239: one client, one installation. Two complete installations run side by side on one machine —
// nine processes each, their own authority, keys and database — with the same user names, the same account
// id and the same roles, and each is attacked with what the other holds.

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// ownDatabase makes a database for this test alone, on the server of TEST_DATABASE_URL.
func ownDatabase(t *testing.T, name string) (dsn string, db *sql.DB) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	admin, err := sql.Open("postgres", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name = fmt.Sprintf("ob_%s_%d", name, time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // registered first, so run once the processes are gone
		if _, err := admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`); err != nil {
			t.Logf("dropping %s: %v", name, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	if db, err = sql.Open("postgres", u.String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return u.String(), db
}

func TestPostgresMigrate_ADatabaseBelongsToOneInstallation(t *testing.T) {
	_, db := ownDatabase(t, "claim")
	files := fstest.MapFS{"001_init.sql": {Data: []byte(`CREATE TABLE claimed (n INTEGER);`)}}
	apply := func(installation, component string) error {
		t.Setenv(migrate.InstallationEnv, installation)
		_, err := migrate.Apply(context.Background(), db, component, files)
		return err
	}
	tables := func() (n int) {
		if err := db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// A database of before the name, then named by the first process that has one.
	for _, installation := range []string{"", "acme", "acme"} {
		if err := apply(installation, "one"); err != nil {
			t.Fatalf("as %q: %v", installation, err)
		}
	}
	before := tables()
	for _, other := range []string{"globex", ""} {
		err := apply(other, "two")
		if err == nil || !strings.Contains(err.Error(), "belongs to another installation") || !strings.Contains(err.Error(), `"acme"`) {
			t.Fatalf("as %q: %v", other, err)
		}
	}
	for _, bad := range []string{"Acme", "-acme", "acme-", "a_b", "a b", strings.Repeat("a", 41)} {
		if err := apply(bad, "two"); err == nil || !strings.Contains(err.Error(), "must be 1 to 40") {
			t.Fatalf("the name %q: %v", bad, err)
		}
	}
	if tables() != before {
		t.Fatal("a refused process changed the database")
	}
}

// Every service that has a schema goes through migrate.Apply: none opens another client's database unseen.
func TestEveryServiceWithASchema_AsksWhoseDatabaseItIs(t *testing.T) {
	root := repoRoot(t)
	dirs, err := filepath.Glob(filepath.Join(root, "services/*/*/migrations"))
	if err != nil || len(dirs) != 10 {
		t.Fatalf("%d services with migrations, want 10 (%v)", len(dirs), err)
	}
	for _, dir := range dirs {
		stores, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "internal/infrastructure/*.go"))
		found := false
		for _, store := range stores {
			raw, err := os.ReadFile(store)
			if err != nil {
				t.Fatal(err)
			}
			found = found || strings.Contains(string(raw), "migrate.Apply(ctx, db, ")
		}
		if !found {
			t.Errorf("%s does not go through migrate.Apply", filepath.Dir(dir))
		}
	}
}

type installation struct {
	name, dsn   string
	db          *sql.DB
	p           *testPKI
	at          func(int) string
	api         workbenchAPI
	sshAddr     string
	admin, user string // tokens
	env         map[string][]string
	bins        map[string]string
	targetSaw   func() int
}

const sharedAccount = "acc_same_in_both"

func startInstallation(t *testing.T, root, name string, base int) *installation {
	t.Helper()
	in := &installation{name: name, env: map[string][]string{}, bins: map[string]string{}}
	in.dsn, in.db = ownDatabase(t, name)
	in.p = newTestPKIIn(t, name+".openbastion.local")
	in.at = func(n int) string { return "https://127.0.0.1:" + strconv.Itoa(base+n) }
	at := in.at
	start := func(n int, service, path string, env ...string) *mtlsProc {
		t.Helper()
		in.bins[service] = buildBinary(t, root, path+"/cmd/"+service, service+"-239")
		in.env[service] = append([]string{migrate.InstallationEnv + "=" + name, "DATABASE_URL=" + in.dsn}, env...)
		return startMTLSService(t, root, in.bins[service], strconv.Itoa(base+n), in.p, service, in.env[service]...)
	}
	key := func(name string) string { return name + "=" + testKMSKeyHex(t) }
	start(1, mtls.AuditService, "./services/recording-audit/audit-service", key("AUDIT_CHAIN_KEY_HEX"), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	start(2, mtls.Authorization, "./services/access/authorization", "AUDIT_URL="+at(1), "AUTHENTICATION_URL="+at(3))
	start(3, mtls.Authentication, "./services/access/authentication", "AUDIT_URL="+at(1), key("TOKEN_SIGNING_KEY_HEX"), "SKIP_DEMO_SEED=1")
	start(4, mtls.PasswordVault, "./services/vault/password-vault", key("KMS_KEY_HEX"), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	start(5, mtls.CommandRecorder, "./services/recording-audit/command-recorder", key("KMS_KEY_HEX"), "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	start(6, mtls.WorkflowService, "./services/access/workflow-service", "AUTHENTICATION_URL="+at(3), "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	in.sshAddr = "127.0.0.1:" + strconv.Itoa(base+10)
	start(7, mtls.SSHProxy, "./services/proxy/ssh-proxy", "SSH_PORT="+strconv.Itoa(base+10), "VAULT_URL="+at(4), "AUDIT_URL="+at(1), "RECORDER_URL="+at(5), "RECORDING_POLICY=required")
	start(8, mtls.SessionBroker, "./services/access/session-broker", "AUTHORIZATION_URL="+at(2), "AUTHENTICATION_URL="+at(3), "VAULT_URL="+at(4), "AUDIT_URL="+at(1), "SSH_PROXY_URL="+at(7), "WORKFLOW_SERVICE_URL="+at(6))
	in.bins[mtls.APIGateway] = buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-239")
	in.env[mtls.APIGateway] = []string{migrate.InstallationEnv + "=" + name, "DATABASE_URL=" + in.dsn,
		"AUTHENTICATION_URL=" + at(3), "AUTHORIZATION_URL=" + at(2), "SESSION_BROKER_URL=" + at(8), "WORKFLOW_SERVICE_URL=" + at(6), "VAULT_URL=" + at(4), "COMMAND_RECORDER_URL=" + at(5), "AUDIT_URL=" + at(1),
		"CLIENT_LOGIN_BURST=100", "CLIENT_REQUEST_BURST=600"}
	in.api = workbenchAPI{t, startService(t, root, in.bins[mtls.APIGateway], strconv.Itoa(base+9), in.p.env(mtls.APIGateway, in.env[mtls.APIGateway]...)...).baseURL}

	for i, rule := range [][2]string{{"vault-admin", "vault:account-admin:*"}, {"dba", "vault:account:*"}, {"dba", "recording:session:*"}} {
		if _, err := in.db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, $3, '*', 'allow')`, fmt.Sprintf("it239-%d", i), rule[0], rule[1]); err != nil {
			t.Fatal(err)
		}
	}
	cli := in.p.clientAs(t, mtls.AdminCLI)
	login := func(user, role string) string {
		mtlsCreateUser(t, cli, at(3), user, "a-long-password", []string{role})
		return jsonField(t, in.api.must("", http.MethodPost, "/auth/login", map[string]any{"username": user, "password": "a-long-password"}, http.StatusOK), "accessToken")
	}
	in.admin, in.user = login("admin", "vault-admin"), login("alice", "dba")
	seen := make(chan string, 1000)
	target := startObservedInteractiveTargetSSHServer(t, "the-secret-of-"+name, func(line string) { seen <- line })
	in.targetSaw = func() int { return len(seen) }
	in.api.must(in.admin, http.MethodPost, "/vault/accounts", withHostKey(map[string]any{"id": sharedAccount, "name": "db", "username": "root", "targetHost": target,
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("the-secret-of-" + name)}), http.StatusCreated)
	return in
}

func (in *installation) session(t *testing.T) (id, ticket string) {
	t.Helper()
	id = jsonField(t, in.api.must(in.user, http.MethodPost, "/sessions", map[string]any{"targetAccountId": sharedAccount, "protocol": "ssh", "justification": "ADR-0239"}, http.StatusCreated), "id")
	return id, jsonField(t, in.api.must(in.user, http.MethodPost, "/sessions/"+id+"/connect", nil, http.StatusOK), "ticket")
}

func TestPostgresFlow_TwoInstallations_NothingOfOneOpensTheOther(t *testing.T) {
	root := repoRoot(t)
	acme := startInstallation(t, root, "acme", 21100)
	globex := startInstallation(t, root, "globex", 21120)

	// Each works, with the same names everywhere, and reaches its own target.
	sessions := map[*installation]string{}
	for _, in := range []*installation{acme, globex} {
		id, ticket := in.session(t)
		sessions[in] = id
		sh := openShell(t, in.sshAddr, ticket)
		fmt.Fprint(sh.stdin, "whoami\r")
		sh.waitFor("out:whoami")
	}
	if acme.targetSaw() == 0 || globex.targetSaw() == 0 {
		t.Fatal("a target saw nothing: this test would prove nothing")
	}

	for _, pair := range [][2]*installation{{acme, globex}, {globex, acme}} {
		mine, other := pair[0], pair[1]
		t.Run(mine.name+" against "+other.name, func(t *testing.T) {
			t.Run("a token opens nothing", func(t *testing.T) {
				for _, token := range []string{mine.admin, mine.user} {
					for _, path := range []string{"/vault/accounts", "/me/accounts", "/me/sessions", "/sessions/" + sessions[other], "/sessions/" + sessions[other] + "/recording"} {
						if status, out, _ := other.api.call(token, http.MethodGet, path, nil); status != http.StatusUnauthorized {
							t.Errorf("GET %s: %d %s", path, status, out)
						}
					}
				}
			})
			t.Run("a session is unknown", func(t *testing.T) {
				if status, out, _ := other.api.call(other.user, http.MethodGet, "/sessions/"+sessions[mine], nil); status != http.StatusNotFound {
					t.Fatalf("%d %s", status, out)
				}
			})
			t.Run("a ticket opens no shell, and stays good at home", func(t *testing.T) {
				_, ticket := mine.session(t)
				before := other.targetSaw()
				if client, err := ssh.Dial("tcp", other.sshAddr, &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(ticket)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second}); err == nil {
					_ = client.Close()
					t.Fatal("accepted")
				}
				if other.targetSaw() != before {
					t.Fatal("the other client's target was reached")
				}
				openShell(t, mine.sshAddr, ticket)
			})
			t.Run("no certificate is admitted", func(t *testing.T) {
				// A service of this installation, whoever it is, at each door of the other.
				for _, service := range pki.StandardServices {
					cert, err := tls.LoadX509KeyPair(pki.CertFile(mine.p.dir, service), pki.KeyFile(mine.p.dir, service))
					if err != nil {
						t.Fatal(err)
					}
					for n := 1; n <= 8; n++ {
						if status, out, err := call(newMTLSClient(other.p.roots(), &cert), http.MethodGet, other.at(n)+"/healthz", nil); err == nil {
							t.Errorf("%s was answered by %s: %d %s", service, other.at(n), status, out)
						}
					}
				}
				// Even signed by the other authority, by mistake, under this installation's trust domain.
				wrong, err := pki.LoadCA(other.p.ca.CertPEM(), caKey(t, other.p.ca), mine.p.domain)
				if err != nil {
					t.Fatal(err)
				}
				leaf, err := wrong.Issue(mtls.SSHProxy, pki.IssueOptions{TTL: time.Hour})
				if err != nil {
					t.Fatal(err)
				}
				if status, out, err := call(clientWith(t, other.p.roots(), leaf), http.MethodGet, other.at(4)+"/healthz", nil); err == nil && status != http.StatusForbidden {
					t.Errorf("another trust domain: %d %s", status, out)
				}
			})
			t.Run("no service starts on the other database", func(t *testing.T) {
				state := func() string {
					var name, migrations string
					if err := other.db.QueryRow(`SELECT (SELECT name FROM openbastion_installation), (SELECT string_agg(component || version, ',' ORDER BY component, version) FROM schema_migrations)`).Scan(&name, &migrations); err != nil {
						t.Fatal(err)
					}
					return name + " " + migrations
				}
				before := state()
				checked := 0
				dsn, password := withPassword(t, other.dsn)
				for service, env := range mine.env {
					if service == mtls.SSHProxy {
						continue // it has no database
					}
					checked++
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					cmd := exec.CommandContext(ctx, mine.bins[service])
					cmd.Env = append(append(buildEnv(root), "PORT=21199"), mine.p.env(service, append(env, "DATABASE_URL="+dsn)...)...)
					out, err := cmd.CombinedOutput()
					cancel()
					if err == nil || ctx.Err() == context.DeadlineExceeded || !strings.Contains(string(out), `belongs to another installation: it is "`+other.name+`"`) {
						t.Errorf("%s: %v\n%s", service, err, out)
					}
					if strings.Contains(string(out), ":"+password+"@") {
						t.Errorf("%s wrote the password of the database", service)
					}
				}
				if checked != 8 {
					t.Fatalf("%d services checked, want 8", checked)
				}
				if after := state(); after != before {
					t.Fatalf("the database changed: %s, then %s", before, after)
				}
			})
			t.Run("a sealed secret copied over does not open", func(t *testing.T) {
				var material []byte
				if err := mine.db.QueryRow(`SELECT encrypted_material FROM vault_secrets WHERE privileged_account_id = $1`, sharedAccount).Scan(&material); err != nil {
					t.Fatal(err)
				}
				var original []byte
				if err := other.db.QueryRow(`SELECT encrypted_material FROM vault_secrets WHERE privileged_account_id = $1`, sharedAccount).Scan(&original); err != nil {
					t.Fatal(err)
				}
				put := func(m []byte) {
					if _, err := other.db.Exec(`UPDATE vault_secrets SET encrypted_material = $1 WHERE privileged_account_id = $2`, m, sharedAccount); err != nil {
						t.Fatal(err)
					}
				}
				put(material)
				_, ticket := other.session(t)
				before := other.targetSaw()
				if client, err := ssh.Dial("tcp", other.sshAddr, &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(ticket)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second}); err == nil {
					defer client.Close()
					if s, err := client.NewSession(); err == nil {
						defer s.Close()
						if stdin, err := s.StdinPipe(); err == nil && s.RequestPty("xterm", 80, 40, ssh.TerminalModes{}) == nil && s.Shell() == nil {
							fmt.Fprint(stdin, "whoami\r")
							_ = s.Wait()
						}
					}
				}
				if other.targetSaw() != before {
					t.Fatal("a session opened with a secret of the other installation")
				}
				put(original) // and it was the secret that stopped it
				_, ticket = other.session(t)
				sh := openShell(t, other.sshAddr, ticket)
				fmt.Fprint(sh.stdin, "whoami\r")
				sh.waitFor("out:whoami")
			})
			t.Run("the audit names nobody of the other", func(t *testing.T) {
				var n, all int
				if err := other.db.QueryRow(`SELECT count(*) FILTER (WHERE resource_id = $1), count(*) FROM audit_events`, sessions[mine]).Scan(&n, &all); err != nil {
					t.Fatal(err)
				}
				// The only trace: the read this test tried, refused as unknown, is not written.
				if n != 0 || all == 0 {
					t.Fatalf("%d events of the other installation, among %d", n, all)
				}
			})
		})
	}
}

// withPassword is dsn with the password in it. A server that asks for none, as on a local socket,
// is given one that it ignores: the test then has something to look for.
func withPassword(t *testing.T, dsn string) (string, string) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if pw, ok := u.User.Password(); ok && pw != "" {
		return dsn, u.User.String()[strings.Index(u.User.String(), ":")+1:]
	}
	const canary = "canary-of-the-database"
	u.User = url.UserPassword(u.User.Username(), canary)
	return u.String(), canary
}

func caKey(t *testing.T, ca *pki.CA) []byte {
	t.Helper()
	pem, err := ca.KeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	return pem
}

// The tooling: what init.sh draws for two clients shares nothing, Compose keeps their volumes and networks
// apart, and check-installations.sh sees each thing that is shared.
func TestInstallationTooling(t *testing.T) {
	root := repoRoot(t)
	script := func(name string, args ...string) (string, error) {
		out, err := exec.Command("sh", append([]string{filepath.Join(root, "deploy/docker-compose", name)}, args...)...).CombinedOutput()
		return string(out), err
	}
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	for i, name := range []string{"acme", "globex"} {
		if out, err := script("init.sh", "--name", name, "--gateway-port", strconv.Itoa(8081+i), "--ssh-port", strconv.Itoa(2223+i), file(name)); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	for _, args := range [][]string{
		{"--name", "Acme", "--gateway-port", "1", "--ssh-port", "2", file("x")}, {"--name", "-a", "--gateway-port", "1", "--ssh-port", "2", file("x")},
		{"--name", strings.Repeat("a", 41), "--gateway-port", "1", "--ssh-port", "2", file("x")},
		{"--name", "a", "--gateway-port", "1", "--ssh-port", "1", file("x")}, {"--name", "a", "--gateway-port", "1", file("x")}, {"--name", "a", "--gateway-port", "70000", "--ssh-port", "2", file("x")},
		{"--name", "a", "--gateway-port", "1", "--ssh-port", "2"}, {"--gateway-port", "1", "--ssh-port", "2", file("x")}, {"--nmae", "a", file("x")}, {file("x"), file("y")},
	} {
		if out, err := script("init.sh", args...); err == nil {
			t.Errorf("init.sh %v: accepted: %s", args, out)
		}
	}
	if _, err := os.Stat(file("x")); err == nil {
		t.Error("a refused init.sh left a file")
	}
	if out, err := script("check-installations.sh", file("acme"), file("globex")); err != nil {
		t.Fatalf("%v %s", err, out)
	}

	acme, globex := readEnvFile(t, file("acme")), readEnvFile(t, file("globex"))
	raw, err := os.ReadFile(file("globex"))
	if err != nil {
		t.Fatal(err)
	}
	// Every secret drawn, copied one at a time, is seen, and its value is not written.
	keys := []string{"INSTALLATION_NAME", "COMPOSE_PROJECT_NAME", "OB_TRUST_DOMAIN", "OB_GATEWAY_PORT", "OB_SSH_PORT"}
	for key, value := range acme {
		if len(value) >= 44 {
			keys = append(keys, key)
		}
	}
	if len(keys) != 5+27 {
		t.Fatalf("%d variables compared, want 32: init.sh changed, so must this test", len(keys))
	}
	for _, key := range keys {
		shared := regexp.MustCompile(`(?m)^`+key+`=.*$`).ReplaceAllLiteralString(string(raw), key+"="+acme[key])
		if err := os.WriteFile(file("shared"), []byte(shared), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := script("check-installations.sh", file("acme"), file("shared"))
		if err == nil || !strings.Contains(out, key) {
			t.Errorf("%s shared: %v %s", key, err, out)
		}
		if len(acme[key]) >= 44 && strings.Contains(out, acme[key]) {
			t.Errorf("the value of %s was written", key)
		}
	}
	for name, extra := range map[string]string{
		"under another name, in quotes": "PG_PASSWORD_AUTHORIZATION=\"" + acme["TOKEN_SIGNING_KEY_HEX"] + "\"",
		"the last one wins":             "TOKEN_SIGNING_KEY_HEX=" + acme["TOKEN_SIGNING_KEY_HEX"],
		"a port of another kind":        "OB_SSH_PORT=" + acme["OB_GATEWAY_PORT"],
	} {
		if err := os.WriteFile(file("shared"), []byte(string(raw)+"\n"+extra+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := script("check-installations.sh", file("acme"), file("shared")); err == nil {
			t.Errorf("%s: not seen: %s", name, out)
		}
	}
	both := "\nWEBAUTHN_RP_ID=example.com\nVIDEO_RECORDER_TRANSIT_ADDR=https://bao\nVIDEO_RECORDER_TRANSIT_KEY=recordings\nVIDEO_RECORDER_TRANSIT_TOKEN_FILE=/run/token\n"
	for _, name := range []string{"acme", "globex"} {
		b, _ := os.ReadFile(file(name))
		if err := os.WriteFile(file(name+"-more"), []byte(string(b)+both), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := script("check-installations.sh", file("acme-more"), file("globex-more"))
	for _, key := range []string{"WEBAUTHN_RP_ID", "VIDEO_RECORDER_TRANSIT_KEY", "VIDEO_RECORDER_TRANSIT_TOKEN_FILE"} {
		if err == nil || !strings.Contains(out, key) {
			t.Errorf("%s shared: %v %s", key, err, out)
		}
	}
	for i := range 2 {
		if out, err := script("init.sh", file("unnamed"+strconv.Itoa(i))); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if err := os.WriteFile(file("empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"at least two": {file("acme")}, "given twice": {file("acme"), dir + "/./acme"}, "cannot be read": {file("acme"), file("missing")}, "is empty": {file("empty"), file("acme")},
		"INSTALLATION_NAME is not set": {file("unnamed0"), file("unnamed1")}, "is the port 8080": {file("unnamed0"), file("unnamed1")},
	} {
		if out, err := script("check-installations.sh", args...); err == nil || !strings.Contains(out, want) {
			t.Errorf("check-installations.sh %v: %v %s", args, err, out)
		}
	}

	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose is not here: the rest reads what it makes of the two files")
	}
	owned := map[string]string{}
	for name, env := range map[string]map[string]string{"acme": acme, "globex": globex} {
		cmd := exec.Command("docker", "compose", "-f", filepath.Join(root, "deploy/docker-compose/docker-compose.yml"), "--env-file", file(name),
			"--profile", "recording", "--profile", "rdp-vnc", "--profile", "database", "--profile", "kubernetes", "config", "--format", "json")
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker compose config: %v", err)
		}
		var config struct {
			Volumes, Networks map[string]struct{ Name string }
			Services          map[string]struct {
				Environment map[string]*string
				Ports       []struct{ Published string }
			}
		}
		if err := json.Unmarshal(raw, &config); err != nil {
			t.Fatal(err)
		}
		var things []string
		for _, v := range config.Volumes {
			things = append(things, "volume "+v.Name)
		}
		for _, n := range config.Networks {
			things = append(things, "network "+n.Name)
		}
		named := 0
		for service, s := range config.Services {
			for _, p := range s.Ports {
				things = append(things, "port "+p.Published)
			}
			if s.Environment["INTERNAL_TLS"] == nil {
				continue
			}
			named++
			for key, want := range map[string]string{"INSTALLATION_NAME": name, "TLS_TRUST_DOMAIN": env["OB_TRUST_DOMAIN"]} {
				if got := s.Environment[key]; got == nil || *got != want {
					t.Errorf("%s of %s: %s is not %q", service, name, key, want)
				}
			}
			if got := s.Environment["S3_TLS_SERVICE"]; got != nil && (s.Environment["S3_TLS_TRUST_DOMAIN"] == nil || *s.Environment["S3_TLS_TRUST_DOMAIN"] != env["OB_TRUST_DOMAIN"]) {
				t.Errorf("%s of %s looks for its object store in another trust domain", service, name)
			}
		}
		if named < 12 || len(things) < 12 {
			t.Fatalf("%d services and %d volumes, networks and ports: the file was not read", named, len(things))
		}
		for _, thing := range things {
			if other, ok := owned[thing]; ok && other != name {
				t.Errorf("%s is shared by %s and %s", thing, other, name)
			}
			owned[thing] = name
		}
	}
}
