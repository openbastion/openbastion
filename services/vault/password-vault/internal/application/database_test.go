package application_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

func databaseInput() application.OnboardInput {
	return application.OnboardInput{ID: "db", Name: "sales", Username: "reader", TargetHost: "10.0.0.7:5432",
		Protocol: domain.ProtocolPostgreSQL, Policy: domain.RotationManual, InitialSecret: []byte("pw"), DatabaseName: "Sales 2026"}
}

// ADR-0237: a database account names its database, starts read-only, and refuses what is not its own.
func TestOnboardDatabase_NamesOneDatabase_AndStartsReadOnly(t *testing.T) {
	svc, store, _, _ := pinnedService(t)
	ctx := context.Background()
	refused := func(name string, want error, change func(*application.OnboardInput)) {
		t.Helper()
		in := databaseInput()
		change(&in)
		if err := svc.OnboardPinned(ctx, adminRoles, in); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if _, err := store.Get(ctx, in.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: the refused account exists", name)
		}
	}
	refused("no database", domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) { in.DatabaseName = "" })
	refused("64 bytes", domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) { in.DatabaseName = strings.Repeat("é", 32) })
	refused("a zero byte", domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) { in.DatabaseName = "a\x00b" })
	refused("not UTF-8", domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) { in.DatabaseName = "\xff" })
	refused("a host key", application.ErrBadHostKey, func(in *application.OnboardInput) { in.HostKey = testHostKey })
	refused("a rotation", application.ErrUnsupportedProtocol, func(in *application.OnboardInput) { in.Policy = domain.RotationPostUse })
	refused("a database on RDP", application.ErrNotDatabase, func(in *application.OnboardInput) { in.Protocol = "rdp" })
	refused("another engine", application.ErrNotDatabase, func(in *application.OnboardInput) { in.Protocol = "oracle" })

	refused("65 characters on MySQL", domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) {
		in.Protocol, in.DatabaseName = domain.ProtocolMySQL, strings.Repeat("é", 65)
	})
	mysql := databaseInput()
	mysql.ID, mysql.Name, mysql.Protocol, mysql.DatabaseName = "my", "my", domain.ProtocolMySQL, strings.Repeat("é", 64)
	if err := svc.OnboardPinned(ctx, adminRoles, mysql); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, "my"); a.DatabaseMode != domain.DatabaseReadOnly || a.DatabaseName != mysql.DatabaseName {
		t.Fatalf("stored: %q %q", a.DatabaseName, a.DatabaseMode)
	}

	for _, name := range []string{"", "a b", "a.b", "a/b", `a\b`, `a"b`, "$a", "a*", "a<", "a>", "a:b", "a|b", "a?", "a\x00", "a\n", strings.Repeat("a", 64), "a\xff"} {
		refused("the MongoDB database "+name, domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) {
			in.Protocol, in.DatabaseName = domain.ProtocolMongoDB, name
		})
	}
	for _, name := range []string{"sales-2026_é", strings.Repeat("a", 63)} {
		mongo := databaseInput()
		mongo.ID, mongo.Name, mongo.Protocol, mongo.DatabaseName = "m"+name, "m"+name, domain.ProtocolMongoDB, name
		if err := svc.OnboardPinned(ctx, adminRoles, mongo); err != nil {
			t.Fatalf("the MongoDB database %s: %v", name, err)
		}
	}
	for _, name := range []string{"", "a\n", "a\xff", strings.Repeat("a", 129), strings.Repeat("𝄞", 65)} {
		refused("the SQL Server database "+name, domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) {
			in.Protocol, in.DatabaseName = domain.ProtocolSQLServer, name
		})
	}
	for i, name := range []string{"it's a [base]", strings.Repeat("é", 128), strings.Repeat("𝄞", 64)} {
		sqlserver := databaseInput()
		sqlserver.ID, sqlserver.Name, sqlserver.Protocol, sqlserver.DatabaseName = "s"+strconv.Itoa(i), "s"+strconv.Itoa(i), domain.ProtocolSQLServer, name
		if err := svc.OnboardPinned(ctx, adminRoles, sqlserver); err != nil {
			t.Fatalf("the SQL Server database %s: %v", name, err)
		}
	}
	// Redis numbers its databases.
	for _, name := range []string{"", "sales", "-1", "+1", "01", "00", " 1", "1\n", "1000000000", "٣"} {
		refused("the Redis database "+name, domain.ErrInvalidDatabaseName, func(in *application.OnboardInput) {
			in.Protocol, in.DatabaseName = domain.ProtocolRedis, name
		})
	}
	for _, name := range []string{"0", "15", "999999999"} {
		redis := databaseInput()
		redis.ID, redis.Name, redis.Protocol, redis.DatabaseName = "r"+name, "r"+name, domain.ProtocolRedis, name
		if err := svc.OnboardPinned(ctx, adminRoles, redis); err != nil {
			t.Fatalf("the Redis database %s: %v", name, err)
		}
	}

	in := databaseInput()
	in.DatabaseName = strings.Repeat("é", 31) + "x"
	if err := svc.OnboardPinned(ctx, adminRoles, in); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, "db"); a.DatabaseMode != domain.DatabaseReadOnly || a.DatabaseName != in.DatabaseName {
		t.Fatalf("stored: %q %q", a.DatabaseName, a.DatabaseMode)
	}
}

// The secret of a database goes to the Database Proxy alone, and only for a pinned server.
func TestDatabaseScope_OnlyForItsProxy_AndAPinnedServer(t *testing.T) {
	for _, protocol := range []string{domain.ProtocolPostgreSQL, domain.ProtocolMySQL, domain.ProtocolRedis, domain.ProtocolMongoDB, domain.ProtocolSQLServer} {
		t.Run(protocol, func(t *testing.T) { databaseScope(t, protocol) })
	}
}

func databaseScope(t *testing.T, protocol string) {
	svc, store, _, _ := pinnedService(t)
	ctx := context.Background()
	in := databaseInput()
	in.Protocol = protocol
	if protocol == domain.ProtocolRedis {
		in.DatabaseName = "2"
	}
	if protocol == domain.ProtocolMongoDB {
		in.DatabaseName = "sales"
	}
	if err := svc.OnboardPinned(ctx, adminRoles, in); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.AuthorizeScope(ctx, "s1", "db", "database-proxy", time.Minute); !errors.Is(err, application.ErrNoTLSPin) {
		t.Fatalf("a scope for a server nobody pinned: %v", err)
	}
	pin := strings.Repeat("ab", 32)
	if _, _, err := svc.SetTLSPin(ctx, "admin", adminRoles, "db", pin, "DB.internal"); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range []string{"ssh-proxy", "rdp-vnc-proxy", "session-broker", ""} {
		if _, _, err := svc.AuthorizeScope(ctx, "s1", "db", proxy, time.Minute); !errors.Is(err, application.ErrProxyProtocolMismatch) {
			t.Errorf("a scope for %q: %v", proxy, err)
		}
	}
	token, _, err := svc.AuthorizeScope(ctx, "s1", "db", "database-proxy", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.FetchCredential(ctx, token, "database-proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Material) != "pw" || got.DatabaseName != in.DatabaseName || got.DatabaseMode != domain.DatabaseReadOnly ||
		got.TargetHost != "10.0.0.7:5432" || got.TargetUser != "reader" || got.TLSCertificateSHA256 != pin || got.TargetDomain != "db.internal" {
		t.Fatalf("delivered: %+v", got)
	}
	// The pin goes away between the scope and its use.
	if token, _, err = svc.AuthorizeScope(ctx, "s2", "db", "database-proxy", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTLSPin(ctx, "db", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FetchCredential(ctx, token, "database-proxy", ""); !errors.Is(err, application.ErrNoTLSPin) {
		t.Fatalf("a secret for a server no longer pinned: %v", err)
	}
}

func TestSetDatabaseMode_IsAuthorizedAuditedFirst_AndForDatabasesOnly(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, databaseInput()); err != nil {
		t.Fatal(err)
	}
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	set := func(name string, want error, stays, account, mode string) {
		t.Helper()
		if err := svc.SetDatabaseMode(ctx, "ann", adminRoles, account, mode); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if a, _ := store.Get(ctx, "db"); a.DatabaseMode != stays {
			t.Errorf("%s: the mode is %s", name, a.DatabaseMode)
		}
	}
	const ro, rw = domain.DatabaseReadOnly, domain.DatabaseReadWrite
	set("an unknown mode", domain.ErrInvalidDatabaseMode, ro, "db", "admin")
	authz.allowed = false
	set("without the right", application.ErrAccessDenied, ro, "db", rw)
	if authz.lastResource != "vault:account-admin:db" || authz.lastAction != "vault:account:database-mode" {
		t.Errorf("asked %s %s", authz.lastResource, authz.lastAction)
	}
	audit.down = true
	set("a refusal nobody can write", application.ErrAuditUnavailable, ro, "db", rw)
	authz.allowed = true
	set("a change nobody can write", application.ErrAuditUnavailable, ro, "db", rw)
	audit.down = false
	set("an SSH account", application.ErrNotDatabase, ro, "shell", rw)
	set("the right", nil, rw, "db", rw)
	set("back", nil, ro, "db", ro)
	if err := store.Disable(ctx, "db"); err != nil {
		t.Fatal(err)
	}
	set("a disabled account", domain.ErrNotFound, ro, "db", rw)
	want := "ann|vault.database_mode_set|db|false ann|vault.database_mode_set|db|true ann|vault.database_mode_set|db|true"
	if got := strings.Join(audit.events, " "); got != want {
		t.Errorf("audit: %s", got)
	}
}
