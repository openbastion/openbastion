package integration_test

// ADR-0229 §12 on real processes, PostgreSQL and real directories — OpenLDAP and an Active Directory
// (Samba): what changes in the directory takes effect here with no new login, whichever of two
// replicas reads it; a directory that is paused, or searched in the wrong place, takes nothing away.

import (
	"bytes"
	"database/sql"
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

// resyncFlow is a directory, its accounts here, and two replicas that read them again.
type resyncFlow struct {
	db       *sql.DB
	id       string
	audit    *auditSpy
	replicas []*runningService
	start    func(port, userBase, groupBase string) *runningService
}

// startResync declares, as a directory of its own, the entry given (ID, USERBASE and GROUPBASE replaced).
func startResync(t *testing.T, name, entry, userBase, groupBase string, ports [2]string) *resyncFlow {
	t.Helper()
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
	bin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-"+name)
	f := &resyncFlow{db: db, id: fmt.Sprintf("%s-%d", name, time.Now().UnixNano()), audit: startAuditSpy(t, auditSinkURL())}
	key := testKMSKeyHex(t)
	f.start = func(port, users, groups string) *runningService {
		file := writeFile(t, t.TempDir(), "providers.json", `{"directories": [`+strings.NewReplacer("ID", f.id, "USERBASE", users, "GROUPBASE", groups).Replace(entry)+`]}`, 0o600)
		return startService(t, root, bin, port, "DATABASE_URL="+dsn, "TOKEN_SIGNING_KEY_HEX="+key, "SKIP_DEMO_SEED=1",
			"AUDIT_URL="+f.audit.baseURL, "IDENTITY_PROVIDERS_FILE="+file)
	}
	for _, port := range ports {
		f.replicas = append(f.replicas, f.start(port, userBase, groupBase))
	}
	return f
}

func (f *resyncFlow) login(t *testing.T, user, password string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"directory": f.id, "username": user, "password": password})
	resp, err := http.Post(f.replicas[0].baseURL+"/auth/v1/ldap/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	for _, k := range []string{"access_token", "accessToken"} {
		if token, _ := out[k].(string); token != "" {
			return resp.StatusCode, token
		}
	}
	return resp.StatusCode, ""
}

// check is what the last replica says of token: the status and the roles.
func (f *resyncFlow) check(t *testing.T, token string) (int, string) {
	t.Helper()
	status, out := postJSONTo(t, f.replicas[len(f.replicas)-1].baseURL+"/auth/v1/verify", map[string]string{"token": token})
	return status, fmt.Sprint(out["roles"])
}

// pass makes a pass due and waits for its end. applied: it applied what it read.
func (f *resyncFlow) pass(t *testing.T, applied bool) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE directory_resyncs SET next_at = now() - interval '1 second', alert = 'pending' WHERE identity_provider = $1`, f.id); err != nil {
		t.Fatal(err)
	}
	// A pass that applied everything ends the alert, one that did not says why.
	waitUntil(t, 40*time.Second, "a pass over the directory", func() bool {
		var alert string
		if err := f.db.QueryRow(`SELECT alert FROM directory_resyncs WHERE identity_provider = $1`, f.id).Scan(&alert); err != nil {
			t.Fatal(err)
		}
		return alert != "pending" && (alert == "") == applied
	})
}

func TestDirectoryResync_OpenLDAP(t *testing.T) {
	root := repoRoot(t)
	pw := map[string]string{"svc": "Svc-Bastion-pass 1", "alice": "Alice-Pass 0123", "bob": "Bob-Pass-0123", "carol": "Carol-Pass-0123", "twin": "Twin-Pass-0123", "admin": "Admin-Pass-0123"}
	seed := t.TempDir()
	writeDirectoryPKI(t, seed)
	data := openLDAPData
	for k, v := range pw {
		data = strings.ReplaceAll(data, "{{"+k+"}}", v)
	}
	const staff = 12
	group := "\ndn: cn=staff,ou=groups,dc=example,dc=test\nobjectClass: groupOfNames\ncn: staff\n"
	for i := range staff {
		data += fmt.Sprintf("\ndn: uid=staff%02d,ou=people,dc=example,dc=test\nobjectClass: inetOrgPerson\nuid: staff%02d\ncn: Staff\nsn: S\nuserPassword: Staff-Pass-0123\n", i, i)
		group += fmt.Sprintf("member: uid=staff%02d,ou=people,dc=example,dc=test\n", i)
	}
	writeFile(t, seed, "data.ldif", data+group, 0o644)
	writeFile(t, seed, "admin-password", pw["admin"], 0o644)
	container, addr := startDirectory(t, root, "openldap", seed, "389")
	waitUntil(t, 60*time.Second, "slapd to start", func() bool { return strings.Contains(directoryLogs(container), "slapd starting") })
	modify := func(ldif string) {
		t.Helper()
		cmd := exec.Command("docker", "exec", "-i", "-e", "LDAPTLS_CACERT=/etc/ldap/certs/ca.pem", container,
			"ldapmodify", "-x", "-ZZ", "-H", "ldap://127.0.0.1", "-D", "cn=admin,dc=example,dc=test", "-w", pw["admin"])
		cmd.Stdin = strings.NewReader(ldif)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ldapmodify: %v\n%s", err, out)
		}
	}

	conf := t.TempDir()
	const people, groups = "ou=people,dc=example,dc=test", "ou=groups,dc=example,dc=test"
	f := startResync(t, "openldap", fmt.Sprintf(`{"id": "ID", "label": "OpenLDAP", "url": "ldap://%s", "ca_file": %q, "schema": "rfc", "bind_dn": "cn=svc-bastion,ou=service,dc=example,dc=test", "bind_password_file": %q, "user_base_dn": "USERBASE", "group_base_dn": "GROUPBASE", "role_map_file": %q}`,
		addr, filepath.Join(seed, "ca.pem"), writeFile(t, conf, "bind", pw["svc"], 0o600),
		writeFile(t, conf, "roles.json", `{"cn=bastion-admins,ou=groups,dc=example,dc=test": ["platform-admin"], "cn=dbas,ou=groups,dc=example,dc=test": ["dba"], "cn=staff,ou=groups,dc=example,dc=test": ["ops"]}`, 0o600)),
		people, groups, [2]string{"20351", "20352"})

	tokens := map[string]string{}
	in := func(user, password string) {
		t.Helper()
		status, token := f.login(t, user, password)
		if status != http.StatusOK || token == "" {
			t.Fatalf("%s: %d", user, status)
		}
		tokens[user] = token
	}
	in("alice", pw["alice"])
	in("bob", pw["bob"])
	for i := range staff {
		in(fmt.Sprintf("staff%02d", i), "Staff-Pass-0123")
	}
	expect := func(user string, status int, roles string) {
		t.Helper()
		if s, r := f.check(t, tokens[user]); s != status || (status == http.StatusOK && r != roles) {
			t.Fatalf("%s: %d %s, want %d %s", user, s, r, status, roles)
		}
	}
	f.pass(t, true)
	expect("alice", 200, "[platform-admin]")
	expect("bob", 200, "[dba]")

	// Out of its group; another group gained at the same time; and an entry that is gone.
	modify("dn: cn=bastion-admins,ou=groups,dc=example,dc=test\nchangetype: modify\ndelete: member\nmember: uid=alice,ou=people,dc=example,dc=test\n-\nadd: member\nmember: uid=bob,ou=people,dc=example,dc=test\n")
	modify("dn: uid=staff00,ou=people,dc=example,dc=test\nchangetype: delete\n")
	f.pass(t, true)
	expect("alice", 401, "")
	expect("staff00", 401, "")
	expect("staff01", 200, "[ops]")
	expect("bob", 200, "[dba]") // the new role waits for a login
	in("bob", pw["bob"])
	expect("bob", 200, "[dba platform-admin]")
	if s, _ := f.login(t, "alice", pw["alice"]); s != http.StatusForbidden {
		t.Fatalf("alice logs in with no group: %d", s)
	}
	name := func(reason string) (names []string) {
		t.Helper()
		f.audit.mu.Lock()
		defer f.audit.mu.Unlock()
		for _, e := range f.audit.events {
			if e.Action == "auth.user_directory_revoked" && e.Details["reason"] == reason && e.Details["identity_provider"] == f.id {
				names = append(names, e.ResourceID+" "+e.Details["roles_removed"])
			}
		}
		return names
	}
	waitUntil(t, 20*time.Second, "the revocations in the audit", func() bool {
		return len(name("no_mapped_group")) == 1 && len(name("absent_or_disabled")) == 1
	})
	if n := name("no_mapped_group"); !strings.HasSuffix(n[0], " platform-admin") {
		t.Fatalf("%q", n)
	}

	// Paused: a failure is not a departure.
	if out, err := exec.Command("docker", "pause", container).CombinedOutput(); err != nil {
		t.Fatalf("docker pause: %v %s", err, out)
	}
	func() {
		defer func() { _ = exec.Command("docker", "unpause", container).Run() }()
		f.pass(t, false)
	}()
	expect("bob", 200, "[dba platform-admin]")
	if !f.audit.has("auth.directory_resync_failed", f.id, false) {
		t.Fatal("a silent directory is not said")
	}
	f.pass(t, true)

	// A search base that exists and holds none of them: every account looks gone, none is cut. One
	// that does not exist: the directory answers, and says nothing of anybody.
	for i, c := range []struct{ users, groups, reason string }{
		{"ou=service,dc=example,dc=test", groups, "mass_revocation"},
		{people, "ou=nowhere,dc=example,dc=test", "directory_unavailable"},
	} {
		for _, r := range f.replicas {
			_ = r.cmd.Process.Kill()
			_, _ = r.cmd.Process.Wait()
		}
		f.replicas = []*runningService{f.start([]string{"20353", "20356"}[i], c.users, c.groups)}
		f.pass(t, false)
		expect("bob", 200, "[dba platform-admin]")
		expect("staff01", 200, "[ops]")
		f.audit.mu.Lock()
		last := f.audit.events[len(f.audit.events)-1]
		f.audit.mu.Unlock()
		if last.Action != "auth.directory_resync_failed" || last.ResourceID != f.id || last.Details["reason"] != c.reason {
			t.Fatalf("%+v\n%s", last, f.replicas[0].out.String())
		}
	}
	for _, secret := range pw {
		if strings.Contains(f.replicas[0].out.String(), secret) {
			t.Fatal("a password is in the log")
		}
	}
}

// An Active Directory account is found again by its objectGUID; disabled there, or out of the group
// that nests in the mapped one, it is out here.
func TestDirectoryResync_ActiveDirectory(t *testing.T) {
	root := repoRoot(t)
	pw := map[string]string{"admin": "Adm1n-Pass-0123!", "svc": "Svc-Bastion-0123!", "user": "Alice-Pass-0123!"}
	seed := t.TempDir()
	writeDirectoryPKI(t, seed)
	writeFile(t, seed, "admin-password", pw["admin"], 0o644)
	writeFile(t, seed, "setup.sh", fmt.Sprintf(`set -e
samba-tool user create svc-bastion '%s' >/dev/null
samba-tool group add bastion-admins >/dev/null
samba-tool group add bastion-ops >/dev/null
samba-tool group addmembers bastion-admins bastion-ops >/dev/null
for u in alice bob carol; do
  samba-tool user create $u '%s' >/dev/null
  samba-tool group addmembers bastion-ops $u >/dev/null
done
`, pw["svc"], pw["user"]), 0o644)
	container, addr := startDirectory(t, root, "samba", seed, "636")
	waitUntil(t, 180*time.Second, "the domain controller to be provisioned", func() bool {
		return strings.Contains(directoryLogs(container), "samba: ready to start")
	})
	samba := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", append([]string{"exec", container, "samba-tool"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("samba-tool %v: %v %s", args, err, out)
		}
	}
	conf := t.TempDir()
	f := startResync(t, "samba", fmt.Sprintf(`{"id": "ID", "label": "AD", "url": "ldaps://%s", "ca_file": %q, "schema": "ad", "bind_dn": "CN=svc-bastion,CN=Users,DC=example,DC=test", "bind_password_file": %q, "user_base_dn": "USERBASE", "group_base_dn": "GROUPBASE", "role_map_file": %q}`,
		addr, filepath.Join(seed, "ca.pem"), writeFile(t, conf, "bind", pw["svc"], 0o600),
		writeFile(t, conf, "roles.json", `{"CN=bastion-admins,CN=Users,DC=example,DC=test": ["dba"]}`, 0o600)),
		"CN=Users,DC=example,DC=test", "DC=example,DC=test", [2]string{"20354", "20355"})
	tokens := map[string]string{}
	for _, user := range []string{"alice", "bob", "carol"} {
		waitUntil(t, 60*time.Second, user+" to log in", func() bool {
			_, tokens[user] = f.login(t, user, pw["user"])
			return tokens[user] != ""
		})
	}
	f.pass(t, true)
	samba("user", "disable", "alice")
	samba("group", "removemembers", "bastion-ops", "bob")
	f.pass(t, true)
	for user, want := range map[string]int{"alice": 401, "bob": 401, "carol": 200} {
		if s, roles := f.check(t, tokens[user]); s != want || (want == 200 && roles != "[dba]") {
			t.Fatalf("%s: %d %s, want %d", user, s, roles, want)
		}
	}
}
