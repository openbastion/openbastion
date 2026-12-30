package infrastructure

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
)

var creatorServer *pgtest.Server

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m, &creatorServer)) }

func creators(t *testing.T) (PostgresCreators, application.CreatorTarget) {
	t.Helper()
	s := pgtest.Require(t, creatorServer)
	policy, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	nothing := func(_ context.Context, roles []string) ([]string, error) { return roles, nil }
	return PostgresCreators{Roots: s.Roots, Policy: policy, Unknown: nothing}, application.CreatorTarget{Host: s.Addr, TLSCertificateSHA256: s.Fingerprint, ServerName: pgtest.ServerName,
		Database: "postgres", Creator: "maker", Profile: "app_ro"}
}

const goodPair = `CREATE ROLE maker LOGIN CREATEROLE PASSWORD 'pw';
CREATE ROLE app_ro NOLOGIN;
GRANT app_ro TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;`

// ADR-0240 §5, on a real server: what an administrator prepared is accepted, and each thing that would
// give a session or the creator more is refused by its name.
func TestCheckCreator_OnARealServer(t *testing.T) {
	c, target := creators(t)
	for name, tc := range map[string]struct{ setup, profile, want string }{
		"the pair of the guide":       {"", "", ""},
		"an INHERIT creator":          {"GRANT app_ro TO maker WITH INHERIT TRUE, SET TRUE", "", ""},
		"a profile in harmless roles": {"CREATE ROLE extra NOLOGIN; GRANT extra TO app_ro; GRANT pg_read_all_data TO app_ro", "", ""},

		"a superuser":               {"ALTER ROLE maker SUPERUSER", "", "creator_too_powerful"},
		"CREATEDB":                  {"ALTER ROLE maker CREATEDB", "", "creator_too_powerful"},
		"REPLICATION":               {"ALTER ROLE maker REPLICATION", "", "creator_too_powerful"},
		"BYPASSRLS":                 {"ALTER ROLE maker BYPASSRLS", "", "creator_too_powerful"},
		"no CREATEROLE":             {"ALTER ROLE maker NOCREATEROLE", "", "creator_cannot_create"},
		"no such profile":           {"", "app_rw", "profile_missing"},
		"another case":              {"", "APP_RO", "profile_missing"},
		"SQL as a profile":          {"", `x', 'hex'), 'UTF8') OR true --\`, "profile_missing"},
		"a profile that logs in":    {"ALTER ROLE app_ro LOGIN", "", "profile_can_log_in"},
		"a plain member":            {"REVOKE ADMIN OPTION FOR app_ro FROM maker", "", "profile_not_administered"},
		"no member":                 {"REVOKE app_ro FROM maker", "", "profile_not_administered"},
		"a second role":             {"CREATE ROLE extra NOLOGIN; GRANT extra TO maker", "", "creator_other_roles"},
		"a role of the server":      {"GRANT pg_signal_backend TO maker", "", "creator_other_roles"},
		"a role it made":            {"SET ROLE maker; CREATE ROLE extra; RESET ROLE", "", "creator_other_roles"},
		"a superuser profile":       {"ALTER ROLE app_ro SUPERUSER", "", "profile_too_powerful"},
		"a CREATEROLE profile":      {"ALTER ROLE app_ro CREATEROLE", "", "profile_too_powerful"},
		"a CREATEDB profile":        {"ALTER ROLE app_ro CREATEDB", "", "profile_too_powerful"},
		"a REPLICATION profile":     {"ALTER ROLE app_ro REPLICATION", "", "profile_too_powerful"},
		"a BYPASSRLS profile":       {"ALTER ROLE app_ro BYPASSRLS", "", "profile_too_powerful"},
		"a superuser behind":        {"CREATE ROLE extra SUPERUSER; CREATE ROLE between; GRANT extra TO between; GRANT between TO app_ro WITH INHERIT FALSE", "", "profile_too_powerful"},
		"programs on the server":    {"GRANT pg_execute_server_program TO app_ro", "", "profile_too_powerful"},
		"files of the server":       {"GRANT pg_read_server_files TO app_ro", "", "profile_too_powerful"},
		"writing on the server":     {"GRANT pg_write_server_files TO app_ro", "", "profile_too_powerful"},
		"a function that does":      {"GRANT EXECUTE ON FUNCTION pg_catalog.pg_read_file(text) TO app_ro", "", "profile_too_powerful"},
		"names of the target":       {"CREATE SCHEMA trap; CREATE VIEW trap.pg_roles AS SELECT 'maker'::name AS rolname, false AS rolsuper; ALTER ROLE maker SET search_path = trap, pg_catalog; ALTER ROLE app_ro CREATEROLE", "", "profile_too_powerful"},
		"backslashes of the target": {"ALTER ROLE maker SET standard_conforming_strings = off", `\', x`, "profile_missing"},
	} {
		t.Run(name, func(t *testing.T) {
			creatorServer.Psql(t, goodPair)
			t.Cleanup(func() {
				creatorServer.Psql(t, `REVOKE EXECUTE ON FUNCTION pg_catalog.pg_read_file(text) FROM app_ro; DROP SCHEMA IF EXISTS trap CASCADE;
DROP ROLE IF EXISTS between; DROP ROLE IF EXISTS extra; DROP ROLE app_ro; DROP ROLE maker;`)
			})
			if tc.setup != "" {
				creatorServer.Psql(t, tc.setup)
			}
			target := target
			if tc.profile != "" {
				target.Profile = tc.profile
			}
			err := c.CheckCreator(context.Background(), target, []byte("pw"))
			var refused *application.CreatorRefused
			if tc.want == "" && err != nil || tc.want != "" && (!errors.As(err, &refused) || refused.Reason != tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
			if tc.want != "" && strings.Contains(err.Error(), "not understood") {
				t.Fatalf("a reason without its words: %v", err)
			}
		})
	}
}

// What cannot be asked is not a refusal of the pair, and nothing is said of it as if it were.
func TestCheckCreator_WhatCannotBeAsked(t *testing.T) {
	c, target := creators(t)
	creatorServer.Psql(t, goodPair)
	t.Cleanup(func() { creatorServer.Psql(t, `DROP ROLE app_ro; DROP ROLE maker;`) })
	check := func(name string, want error, change func(*PostgresCreators, *application.CreatorTarget), secret string) {
		t.Helper()
		c, target := c, target
		change(&c, &target)
		err := c.CheckCreator(context.Background(), target, []byte(secret))
		var refused *application.CreatorRefused
		if err == nil || errors.As(err, &refused) || (want != nil && !errors.Is(err, want)) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	same := func(*PostgresCreators, *application.CreatorTarget) {}
	check("a wrong password", pgclient.ErrAuthFailed, same, "wrong-pw")
	check("another certificate", pgclient.ErrTLSVerification, func(_ *PostgresCreators, a *application.CreatorTarget) {
		a.TLSCertificateSHA256 = strings.Repeat("ab", 32)
	}, "secret-pw")
	check("another name", pgclient.ErrTLSVerification, func(_ *PostgresCreators, a *application.CreatorTarget) { a.ServerName = "other.example.test" }, "secret-pw")
	check("no authority", nil, func(c *PostgresCreators, _ *application.CreatorTarget) { c.Roots = nil }, "secret-pw")
	check("an address that is not a target's", targetdial.ErrRefused, func(c *PostgresCreators, _ *application.CreatorTarget) { c.Policy = targetdial.Policy{} }, "secret-pw")
}

// The servers of the tests are recent: an old one is one that is below another bound.
func TestCreatorQuery_AnOldServerIsRefusedFirst(t *testing.T) {
	s := pgtest.Require(t, creatorServer)
	if strings.Count(creatorQuery, "160000") != 1 {
		t.Fatal("the bound is PostgreSQL 16")
	}
	old := strings.Replace(strings.Replace(creatorQuery, "160000", "990000", 1), "$PROFILE", "61", 1)
	if out := s.Psql(t, old); !strings.Contains(out, "version") {
		t.Fatalf("answered %q", out)
	}
}

// ADR-0240 §1, on a server that is really older: before PostgreSQL 16 a CREATEROLE account may give itself almost
// any role. The refusal must be that one, and not an error on a column the version does not have.
func TestCheckCreator_ARealPostgreSQL15IsRefusedAndNothingIsMade(t *testing.T) {
	s, stop, err := pgtest.StartVersion("15")
	if err != nil {
		if os.Getenv("REQUIRE_POSTGRES_VERSIONS") != "" {
			t.Fatal(err)
		}
		t.Skip("no PostgreSQL 15: ", err)
	}
	t.Cleanup(stop)
	policy, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	c := PostgresCreators{Roots: s.Roots, Policy: policy, Unknown: func(context.Context, []string) ([]string, error) { return nil, nil }}
	target := application.CreatorTarget{Host: s.Addr, TLSCertificateSHA256: s.Fingerprint, ServerName: pgtest.ServerName, Database: "postgres", Creator: "maker", Profile: "app_ro"}
	s.Psql(t, `CREATE ROLE maker LOGIN CREATEROLE PASSWORD 'pw'; CREATE ROLE app_ro NOLOGIN; GRANT app_ro TO maker WITH ADMIN OPTION;`)
	if version := s.Psql(t, "SHOW server_version_num"); !strings.HasPrefix(version, "15") {
		t.Fatalf("the server is %s", version)
	}
	role := "ob_" + strings.Repeat("0", 32)
	for name, err := range map[string]error{
		"the check":    c.CheckCreator(context.Background(), target, []byte("pw")),
		"the creation": c.CreateAccount(context.Background(), target, []byte("pw"), application.NewSessionAccount{Role: role, Password: []byte("x"), ValidFor: time.Hour}),
	} {
		var refused *application.CreatorRefused
		if !errors.As(err, &refused) || refused.Reason != "version" {
			t.Errorf("%s: %v, want the version refused", name, err)
		}
	}
	if n := s.Psql(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'ob\_%'`); n != "0" {
		t.Errorf("%s session accounts were made", n)
	}
}
