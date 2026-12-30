package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// cable is the network between the Vault and a target: it can be cut.
type cable struct {
	listener net.Listener
	mu       sync.Mutex
	cut      bool
	conns    []net.Conn
}

func newCable(t *testing.T, target string) *cable {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cable{listener: l}
	t.Cleanup(func() { _ = l.Close(); c.set(true) })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			c.mu.Lock()
			if err != nil || c.cut {
				_ = in.Close()
				if out != nil {
					_ = out.Close()
				}
				c.mu.Unlock()
				continue
			}
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	return c
}

func (c *cable) set(cut bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cut = cut; cut {
		for _, conn := range c.conns {
			_ = conn.Close()
		}
		c.conns = nil
	}
}

// ADR-0240 (b), with real processes over mutual TLS and a real PostgreSQL: the Vault makes one account for
// each opening, and removes it — killed at each step, the target gone, the audit gone.
func TestSessionAccounts_AcrossCrashesOfTheVault(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	target, stop, err := pgtest.Start()
	if err != nil {
		if os.Getenv("REQUIRE_POSTGRES_SERVER") != "" {
			t.Fatal(err)
		}
		t.Skip("no PostgreSQL server programs: ", err)
	}
	t.Cleanup(stop)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	network := newCable(t, target.Addr)
	const creatorSecret = "canary-password-of-the-creator"
	target.Psql(t, `CREATE ROLE app_rw NOLOGIN; CREATE TABLE orders (id int); INSERT INTO orders VALUES (7); GRANT ALL ON orders TO app_rw;
		GRANT CREATE ON SCHEMA public TO PUBLIC;
		CREATE ROLE maker LOGIN CREATEROLE PASSWORD '`+creatorSecret+`'; GRANT app_rw TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;`)

	root, p := repoRoot(t), newTestPKI(t)
	const auditPort, authorizationPort, vaultPort = "20901", "20902", "20903"
	at := func(port string) string { return "https://127.0.0.1:" + port }
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-240b") }
	authority := filepath.Join(t.TempDir(), "targets.pem")
	if err := os.WriteFile(authority, target.Authority, 0o600); err != nil {
		t.Fatal(err)
	}
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin, chainKey, anchors := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), testKMSKeyHex(t), t.TempDir()+"/anchors.jsonl"
	startAudit := func() *mtlsProc {
		return startMTLSService(t, root, auditBin, auditPort, p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+chainKey, "AUDIT_ANCHOR_FILE="+anchors)
	}
	audit := startAudit()
	startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), authorizationPort, p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at(auditPort), "AUTHENTICATION_URL="+at("20904"))
	vaultBin, kmsKey := bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), testKMSKeyHex(t)
	var logs []*syncBuffer
	startVault := func() *mtlsProc {
		v := startMTLSService(t, root, vaultBin, vaultPort, p, mtls.PasswordVault, "SKIP_DEMO_SEED=1", "DATABASE_URL="+dsn, "KMS_KEY_HEX="+kmsKey,
			"AUTHORIZATION_URL="+at(authorizationPort), "AUDIT_URL="+at(auditPort), "DATABASE_PER_SESSION_ACCOUNTS=true", "TARGET_TLS_ROOTS_FILE="+authority, "TARGET_ALLOWED_CIDRS=127.0.0.0/8")
		logs = append(logs, v.out)
		return v
	}
	kill := func(s *mtlsProc) {
		t.Helper()
		if err := s.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = s.cmd.Wait()
	}
	vault := startVault()

	run := fmt.Sprint(time.Now().UnixNano())
	account, role := "acc_maker_"+run, "adm"+run
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, 'vault:account-admin:*', '*', 'allow')`, "it240b-"+run, role); err != nil {
		t.Fatal(err)
	}
	gateway, broker, proxy := p.clientAs(t, mtls.APIGateway), p.clientAs(t, mtls.SessionBroker), p.clientAs(t, mtls.DatabaseProxy)
	for _, c := range []*http.Client{broker, proxy} {
		c.Timeout = time.Minute
	}
	do := func(c *http.Client, method, path string, body map[string]any, want int) string {
		t.Helper()
		status, raw := mustCall(t, c, method, at(vaultPort)+"/vault/v1/"+path, body)
		if status != want {
			t.Fatalf("%s: %d %s\n%s", path, status, raw, vault.out)
		}
		return raw
	}
	as := func(body map[string]any) map[string]any {
		body["actorId"], body["actorRoles"] = "ann", []string{role}
		return body
	}
	do(gateway, http.MethodPost, "onboard-account", as(map[string]any{"id": account, "name": account, "username": "maker", "targetHost": network.listener.Addr().String(), "protocol": "postgresql",
		"databaseName": "postgres", "rotationPolicy": "manual", "initialSecret": []byte(creatorSecret)}), http.StatusCreated)
	do(gateway, http.MethodPut, "accounts/"+account+"/tls-pin", as(map[string]any{"tlsCertificateSha256": target.Fingerprint, "targetDomain": pgtest.ServerName}), http.StatusOK)
	do(gateway, http.MethodPut, "accounts/"+account+"/database-identity", as(map[string]any{"databaseIdentity": "per_session", "databaseProfile": "app_rw"}), http.StatusOK)

	scope := func(session string) map[string]any {
		t.Helper()
		out := do(broker, http.MethodPost, "authorize-scope", map[string]any{"session_id": session, "privileged_account_id": account, "proxy_service_id": mtls.DatabaseProxy, "ttl_seconds": 60,
			"operator_id": "alice", "session_ends_at": time.Now().Add(time.Hour)}, http.StatusOK)
		return map[string]any{"scope_token": jsonField(t, out, "scope_token")}
	}
	type given struct {
		User     string `json:"target_user"`
		Material []byte `json:"credential_material"`
	}
	var secrets []string
	open := func(session string) given {
		t.Helper()
		var g given
		if err := json.Unmarshal([]byte(do(proxy, http.MethodPost, "fetch-credential", scope(session), http.StatusOK)), &g); err != nil || !strings.HasPrefix(g.User, "ob_") {
			t.Fatalf("%v, %v", g.User, err)
		}
		secrets = append(secrets, string(g.Material))
		return g
	}
	end := func(session string) {
		t.Helper()
		do(broker, http.MethodPost, "rotate-after-use", map[string]any{"accountId": account, "sessionId": session}, http.StatusOK)
	}
	connection := func(user, password string) *sql.DB {
		t.Helper()
		_, port, _ := net.SplitHostPort(target.Addr)
		c, err := sql.Open("postgres", fmt.Sprintf("host=127.0.0.1 port=%s user=%s password=%s dbname=postgres sslmode=require", port, user, password))
		if err != nil {
			t.Fatal(err)
		}
		c.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	onTarget := func() string {
		t.Helper()
		return strings.TrimSpace(target.Psql(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'ob\_%'`))
	}
	kept := func() (state string) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(string_agg(state, ',' ORDER BY created_at), '') FROM vault_session_accounts WHERE account_id = $1`, account).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	soon := func() { // what is left is due: the test does not wait for a lease or a retry to end
		t.Helper()
		if _, err := db.Exec(`UPDATE vault_session_accounts SET next_attempt_at = now() WHERE account_id = $1`, account); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(what string) {
		t.Helper()
		waitUntil(t, 40*time.Second, what+": the account to go", func() bool { return kept() == "" })
		if n := onTarget(); n != "0" {
			t.Fatalf("%s: the Vault says it is gone, and %s are on the target", what, n)
		}
	}
	// hold runs a statement in a transaction nobody ends: whoever needs what it locks waits.
	hold := func(c *sql.DB, statement string) (release func()) {
		t.Helper()
		tx, err := c.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(statement); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		return func() { _ = tx.Rollback() }
	}
	blocked := func(on *sql.DB, what string) {
		t.Helper()
		waitUntil(t, 20*time.Second, what+" to wait", func() bool {
			var n int
			if err := on.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n > 0
		})
	}
	admin := connection("postgres", pgtest.AdminPassword)
	admin.SetMaxOpenConns(3)

	// The way it goes: two sessions apart, each the profile; the end of one leaves the other.
	one, two := open("one"), open("two")
	first, second := connection(one.User, string(one.Material)), connection(two.User, string(two.Material))
	for c, want := range map[*sql.DB]string{first: one.User, second: two.User} {
		var who string
		if err := c.QueryRow(`SELECT session_user || '|' || current_user || '|' || (SELECT id FROM orders)`).Scan(&who); err != nil || who != want+"|app_rw|7" {
			t.Fatalf("%q, %v", who, err)
		}
	}
	// Its holder takes a password of their own, and leaves something behind.
	for _, s := range []string{`RESET ROLE`, `SET ROLE NONE`, `ALTER ROLE ` + one.User + ` PASSWORD 'taken-by-its-holder'`, `CREATE TABLE left_behind (id int)`} {
		if _, err := first.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	end("one")
	if n, state := onTarget(), kept(); n != "1" || state != "active" {
		t.Fatalf("after the end of the first: %s on the target, %q written down", n, state)
	}
	for _, password := range []string{string(one.Material), "taken-by-its-holder"} {
		if err := connection(one.User, password).Ping(); err == nil {
			t.Fatal("the account of a session that is over opens the database")
		}
	}
	if _, err := second.Exec(`SELECT 1`); err != nil {
		t.Fatalf("the other session was cut: %v", err)
	}
	end("two")
	gone("two sessions")

	// Killed while the target makes the role: nothing of it stays.
	release := hold(admin, `LOCK TABLE pg_catalog.pg_auth_members IN SHARE MODE`)
	asked := scope("three")
	go func() { _, _, _ = call(proxy, http.MethodPost, at(vaultPort)+"/vault/v1/fetch-credential", asked) }()
	blocked(admin, "the creation")
	kill(vault)
	release()
	if state := kept(); state != "creating" {
		t.Fatalf("killed during a creation: %q written down", state)
	}
	soon()
	vault = startVault()
	gone("killed during a creation")

	// Killed once it exists, before anybody was told.
	release = hold(admin, `LOCK TABLE pg_catalog.pg_auth_members IN SHARE MODE`)
	asked = scope("four")
	go func() { _, _, _ = call(proxy, http.MethodPost, at(vaultPort)+"/vault/v1/fetch-credential", asked) }()
	blocked(admin, "the creation")
	freeze := hold(db, `LOCK TABLE vault_session_accounts IN SHARE ROW EXCLUSIVE MODE`)
	release()
	waitUntil(t, 20*time.Second, "the role to exist", func() bool { return onTarget() == "1" })
	kill(vault)
	freeze()
	soon()
	vault = startVault()
	gone("killed after a creation")

	// Killed in the middle of a removal: its sessions are cut, what it owns is still its own.
	five := open("five")
	fifth := connection(five.User, string(five.Material))
	for _, s := range []string{`SET ROLE NONE`, `CREATE TABLE of_five (id int)`} {
		if _, err := fifth.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	release = hold(admin, `SELECT * FROM of_five`)
	go func() {
		_, _, _ = call(broker, http.MethodPost, at(vaultPort)+"/vault/v1/rotate-after-use", map[string]any{"accountId": account, "sessionId": "five"})
	}()
	blocked(admin, "the removal")
	kill(vault)
	if err := connection(five.User, string(five.Material)).Ping(); err == nil {
		t.Fatal("a removal that was interrupted lets its holder in")
	}
	release()
	soon()
	vault = startVault()
	gone("killed during a removal")

	// Killed once it is gone, before that was written down.
	six := open("six")
	sixth := connection(six.User, string(six.Material))
	for _, s := range []string{`SET ROLE NONE`, `CREATE TABLE of_six (id int)`} {
		if _, err := sixth.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	release = hold(admin, `SELECT * FROM of_six`)
	go func() {
		_, _, _ = call(broker, http.MethodPost, at(vaultPort)+"/vault/v1/rotate-after-use", map[string]any{"accountId": account, "sessionId": "six"})
	}()
	blocked(admin, "the removal")
	freeze = hold(db, `LOCK TABLE vault_session_accounts IN SHARE ROW EXCLUSIVE MODE`)
	release()
	waitUntil(t, 20*time.Second, "the role to go", func() bool { return onTarget() == "0" })
	kill(vault)
	freeze()
	if state := kept(); state != "removing" {
		t.Fatalf("killed after a removal: %q written down", state)
	}
	soon()
	vault = startVault()
	gone("killed after a removal")

	// The target is out of reach at the end, then back; and nobody tells the end at all.
	open("seven")
	network.set(true)
	end("seven")
	if state := kept(); state != "removing" || onTarget() != "1" {
		t.Fatalf("out of reach: %q written down", state)
	}
	network.set(false)
	gone("out of reach, then back") // by itself, at the next attempt
	open("eight")
	soon()
	gone("an end nobody told")

	// No audit: nothing is made, and what was goes all the same; its event follows.
	open("nine")
	asked = scope("ten")
	kill(audit)
	do(proxy, http.MethodPost, "fetch-credential", asked, http.StatusServiceUnavailable)
	if n := onTarget(); n != "1" {
		t.Fatalf("made without a trace: %s on the target", n)
	}
	end("nine")
	if n, state := onTarget(), kept(); n != "0" || state != "removed" {
		t.Fatalf("without the audit: %s on the target, %q written down", n, state)
	}
	soon()
	audit = startAudit()
	gone("without the audit")

	// An account like ours that this Vault did not make: said, never removed, and nothing is made beside it.
	stranger := "ob_" + strings.Repeat("0", 32)
	target.Psql(t, `CREATE ROLE `+stranger+` LOGIN; GRANT `+stranger+` TO maker WITH ADMIN OPTION`)
	if out := do(proxy, http.MethodPost, "fetch-credential", scope("eleven"), http.StatusConflict); !strings.Contains(out, "session_account_failed") || strings.Contains(out, stranger) {
		t.Error(out)
	}
	if n, state := onTarget(), kept(); n != "1" || state != "" {
		t.Errorf("%s on the target, %q written down", n, state)
	}

	// What the trail says of each: asked for by alice, then gone, linked to the session.
	rows, err := db.Query(`SELECT action, success, details->>'session', count(DISTINCT details->>'role'), min(actor_id) FROM audit_events
		WHERE resource_id = $1 AND action LIKE 'vault.database\_account\_%' GROUP BY 1, 2, 3 ORDER BY 3, 1`, account)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	removed, requested := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var action, session string
		var actor sql.NullString
		var success bool
		var n int
		if err := rows.Scan(&action, &success, &session, &n, &actor); err != nil {
			t.Fatal(err)
		}
		switch action {
		case "vault.database_account_requested":
			requested[session] = actor.String == "alice" && n == 1
		case "vault.database_account_removed":
			removed[session] = success && actor.String == "" && n == 1
		}
	}
	for _, session := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine"} {
		if !requested[session] || !removed[session] {
			t.Errorf("session %s: requested %v, removed %v", session, requested[session], removed[session])
		}
	}
	if requested["ten"] || removed["eleven"] {
		t.Error("the trail speaks of an account that never was")
	}

	// The passwords are nowhere but where they were delivered.
	dump := exec.Command(filepath.Join(filepath.Dir(target.Client()), "pg_dump"), "--data-only", dsn)
	content, err := dump.Output()
	if err != nil {
		t.Fatalf("pg_dump: %v", err)
	}
	places := map[string]string{"the target": target.Log(t), "the database of the Vault and of the audit": string(content), "the audit": audit.out.String()}
	for i, l := range logs {
		places[fmt.Sprintf("the log of Vault %d", i)] = l.String()
	}
	for where, text := range places {
		if where != "the target" && strings.Contains(text, creatorSecret) { // this test wrote it there itself
			t.Errorf("the password of the creator is in %s", where)
		}
		if slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(text, s) }) {
			t.Errorf("the password of a session is in %s", where)
		}
	}

	// How much an opening waits for its account.
	target.Psql(t, `DROP ROLE `+stranger)
	var took []time.Duration
	for i := range 20 {
		began := time.Now()
		open(fmt.Sprint("timed", i))
		took = append(took, time.Since(began))
	}
	for i := range 20 {
		end(fmt.Sprint("timed", i))
	}
	slices.Sort(took)
	t.Logf("an opening with its account: median %s, slowest of %d %s", took[len(took)/2], len(took), took[len(took)-1])
	gone("all of them")
}
