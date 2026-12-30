package integration_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// ADR-0240 (a), across real processes: the Vault asks a real PostgreSQL what a creator may do, over the
// pinned TLS, before the account becomes one; then nobody opens a session with it, by any record.
func TestDatabaseIdentity_TheCreatorIsCheckedThenNeverGiven(t *testing.T) {
	rig := startWorkbenchRig(t, 20880, "", "")
	gateway, admin, alice := rig.gateway, rig.admin, rig.alice
	const secret = "canary-password-of-the-creator"
	rig.target.Psql(t, `CREATE ROLE app_ro NOLOGIN; GRANT SELECT ON public.customers TO app_ro;
		CREATE ROLE maker LOGIN CREATEROLE CREATEDB PASSWORD '`+secret+`'; GRANT app_ro TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;`)
	record := func(name string) string {
		t.Helper()
		id := name + rig.run
		gateway.must(admin, http.MethodPost, "/vault/accounts", map[string]any{"id": id, "name": id, "username": "maker", "targetHost": rig.target.Addr, "protocol": "postgresql",
			"databaseName": "postgres", "rotationPolicy": "manual", "initialSecret": []byte(secret)}, http.StatusCreated)
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+id+"/tls-pin", map[string]any{"tlsCertificateSha256": rig.target.Fingerprint, "targetDomain": pgtest.ServerName}, http.StatusOK)
		return id
	}
	creator, twin := record("acc_maker_"), record("acc_twin_")
	identity := func(token, account string, status int) string {
		t.Helper()
		return gateway.must(token, http.MethodPut, "/vault/accounts/"+account+"/database-identity", map[string]any{"databaseIdentity": "per_session", "databaseProfile": "app_ro"}, status)
	}
	// Before: the same record opens a session as itself.
	before := rig.session(twin)
	if got := gateway.open(alice, before).first; got["type"] != "ready" {
		t.Fatalf("%v", got)
	}

	identity(alice, creator, http.StatusForbidden)
	for account, want := range map[string]string{creator: "creator_too_powerful", rig.good: "creator_cannot_create", rig.stranger: "could not be asked"} {
		// The stranger is not the server of the pinned certificate: it never hears of the account.
		if out := identity(admin, account, http.StatusConflict); !strings.Contains(out, want) || strings.Contains(out, secret) {
			t.Errorf("%s: %s", account, out)
		}
	}
	rig.target.Psql(t, `ALTER ROLE maker NOCREATEDB`)
	identity(admin, creator, http.StatusOK)
	if out := gateway.must(admin, http.MethodGet, "/vault/accounts/"+creator, nil, http.StatusOK); !strings.Contains(out, `"databaseIdentity":"per_session"`) || !strings.Contains(out, `"databaseProfile":"app_ro"`) {
		t.Fatal(out)
	}

	// Another record of the same user is refused as soon as a session is asked for, and one asked for
	// before opens nothing. The creator opens, as somebody else (TestSessionAccounts_AcrossTheWholePlatform).
	rig.ask["targetAccountId"] = twin
	if out := gateway.must(alice, http.MethodPost, "/sessions", rig.ask, http.StatusConflict); !strings.Contains(out, "no session opens with it") {
		t.Errorf("its twin: %s", out)
	}
	if out := gateway.must(alice, http.MethodPost, "/sessions/"+before+"/connect", map[string]any{"transport": "workbench"}, http.StatusConflict); !strings.Contains(out, "no session opens with it") {
		t.Errorf("a session of before: %s", out)
	}
	if got := gateway.open(alice, rig.session(creator)); got.first["type"] != "ready" || !strings.HasPrefix(cell(got.run("SELECT session_user")), "ob_") {
		t.Errorf("the creator: %v", got.first)
	}
	if got := gateway.open(alice, rig.session(rig.good)).first; got["type"] != "ready" {
		t.Fatalf("another account of the server: %v", got)
	}

	var changed, refused, reasoned int
	if err := rig.db.QueryRow(`SELECT count(*) FILTER (WHERE success), count(*) FILTER (WHERE NOT success), count(*) FILTER (WHERE details->>'reason' = 'creator_too_powerful')
		FROM audit_events WHERE action = 'vault.database_identity_set' AND resource_id = $1`, creator).Scan(&changed, &refused, &reasoned); err != nil {
		t.Fatal(err)
	}
	if changed != 1 || refused != 2 || reasoned != 1 {
		t.Errorf("audited: %d changed, %d refused, %d with their reason", changed, refused, reasoned)
	}
	if strings.Contains(rig.vault.out.String(), secret) {
		t.Error("the secret of the creator is in the log of the Vault")
	}
}
