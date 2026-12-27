package engine

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench/mytest"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

var server *pgtest.Server

type withPostgreSQL struct{ m *testing.M }

func (w withPostgreSQL) Run() int { return pgtest.Main(w.m, &server) }

func TestMain(m *testing.M) {
	os.Exit(mytest.Main(withSQLServer{withMongoDB{withRedis{withPostgreSQL{m}}}}, &mysqlServers))
}

var limits = Limits{Rows: 100, Bytes: 1 << 20, CellBytes: 1 << 10}

type vault struct{ fetched proxycore.Fetched }

func (v vault) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	return v.fetched, nil
}

func credential(t testing.TB, change func(*proxycore.Fetched)) *proxycore.Credential {
	t.Helper()
	s := pgtest.Require(t, server)
	fetched := proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr, TargetUser: "app", TargetDatabase: "postgres", DatabaseMode: ReadOnly,
		TLSCertificateSHA256: s.Fingerprint, TargetDomain: pgtest.ServerName}
	if change != nil {
		change(&fetched)
	}
	cred, err := proxycore.NewCredentialFetcher(vault{fetched}, "database-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	return cred
}

func postgres(t testing.TB) *PostgreSQL {
	return &PostgreSQL{Roots: pgtest.Require(t, server).Roots, Dial: (&net.Dialer{}).DialContext}
}

func connect(t testing.TB, change func(*proxycore.Fetched)) Connection {
	t.Helper()
	c, err := postgres(t).Open(context.Background(), credential(t, change))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func writes(f *proxycore.Fetched) { f.DatabaseMode = ReadWrite }

func failureCode(err error) string {
	var f *proxycore.ScreenFailure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

// account makes the role "app" and its table, afresh.
func account(t testing.TB, more string) {
	t.Helper()
	pgtest.Require(t, server).Psql(t, `
		DROP TABLE IF EXISTS public.t; DROP FUNCTION IF EXISTS public.writes();
		DO $$ BEGIN IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app') THEN EXECUTE 'DROP OWNED BY app CASCADE'; END IF; END $$;
		DROP ROLE IF EXISTS app; DROP ROLE IF EXISTS middle; DROP ROLE IF EXISTS boss;
		CREATE ROLE app LOGIN PASSWORD 'app-secret';
		CREATE TABLE public.t (a int);
		INSERT INTO public.t VALUES (1), (2);
		GRANT ALL ON public.t TO app;
		GRANT ALL ON SCHEMA public TO app;
		CREATE FUNCTION public.writes() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'DELETE FROM public.t RETURNING a';
	`+more)
}

func rows(t testing.TB) string {
	t.Helper()
	return server.Psql(t, "SELECT count(*) FROM public.t")
}

func TestPostgreSQL_ReadOnlyWritesNothingHoweverItIsAsked(t *testing.T) {
	account(t, "")
	c := connect(t, nil)
	if a := c.Execute(context.Background(), "SELECT count(*) FROM t", limits); a.State != StateOK || a.Rows[0][0].Text != "2" || a.Columns[0].Type != "bigint" {
		t.Fatalf("%+v", a)
	}
	for statement, want := range map[string]string{
		"DELETE FROM t": "25006",
		"WITH d AS (DELETE FROM t RETURNING a) SELECT * FROM d": "25006",
		"EXPLAIN ANALYZE DELETE FROM t":                         "25006",
		"SELECT writes()":                                       "25006",
		"DO $$ BEGIN DELETE FROM t; END $$":                     "25006",
		"DO $$ BEGIN COMMIT; DELETE FROM t; END $$":             "2D000",
		"TRUNCATE t":                      "25006",
		"CREATE TABLE u ()":               "25006",
		"SET TRANSACTION READ WRITE":      "25001",
		"SET transaction_read_only = off": "25001",
		"SELECT set_config('transaction_read_only', 'off', false)": "25001",
		"COPY t TO PROGRAM 'true'":                                 "42501",
		"COPY t FROM '/etc/passwd'":                                "42501",
		"SELECT pg_read_file('/etc/passwd')":                       "42501",
		"SELECT lo_import('/etc/passwd')":                          "42501",
		"SET ROLE postgres":                                        "42501",
		"SELECT 1; DELETE FROM t":                                  "42601",
	} {
		if a := c.Execute(context.Background(), statement, limits); a.State != StateError || a.Code != want {
			t.Errorf("%s: %s %s, want %s", statement, a.State, a.Code, want)
		}
		if c.Lost() || c.Transaction() != TransactionIdle {
			t.Fatalf("%s: lost %t, transaction %s", statement, c.Lost(), c.Transaction())
		}
	}
	// Leaving the transaction gives nothing: the next statement has its own.
	for _, statement := range []string{"COMMIT", "ROLLBACK", "COMMIT AND CHAIN", "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE", "SET default_transaction_read_only = off", "PREPARE w AS DELETE FROM t"} {
		c.Execute(context.Background(), statement, limits)
		for _, write := range []string{"DELETE FROM t", "EXECUTE w"} {
			if a := c.Execute(context.Background(), write, limits); a.State != StateError {
				t.Errorf("after %s, %s: %s", statement, write, a.State)
			}
		}
	}
	if got := rows(t); got != "2" {
		t.Fatalf("%s rows are left", got)
	}
}

func TestPostgreSQL_ReadOnlyRefusesAnAccountThatCanDoMore(t *testing.T) {
	for name, grant := range map[string]string{
		"a superuser":                        "ALTER ROLE app SUPERUSER;",
		"programs":                           "GRANT pg_execute_server_program TO app;",
		"files, read":                        "GRANT pg_read_server_files TO app;",
		"files, written":                     "GRANT pg_write_server_files TO app;",
		"through a role in between":          "CREATE ROLE middle; GRANT pg_execute_server_program TO middle; GRANT middle TO app;",
		"by a role it can only take":         "CREATE ROLE middle; GRANT pg_execute_server_program TO middle; GRANT middle TO app WITH INHERIT FALSE;",
		"a member of a superuser":            "CREATE ROLE boss SUPERUSER; GRANT boss TO app;",
		"a function granted to it by itself": "GRANT EXECUTE ON FUNCTION pg_read_file(text) TO app;",
		"a large object from a file":         "GRANT EXECUTE ON FUNCTION lo_import(text) TO app;",
	} {
		t.Run(name, func(t *testing.T) {
			account(t, grant)
			defer server.Psql(t, "REVOKE EXECUTE ON FUNCTION pg_read_file(text), lo_import(text) FROM app")
			if c, err := postgres(t).Open(context.Background(), credential(t, nil)); c != nil || failureCode(err) != CodeAccountTooWide {
				t.Fatalf("err = %v, want %s", err, CodeAccountTooWide)
			}
			connect(t, writes) // read_write does not judge the account
		})
	}
}

// A search path that hides the catalogue does not change what the check reads.
func TestPostgreSQL_TheCheckDoesNotFollowTheSearchPath(t *testing.T) {
	account(t, `GRANT pg_execute_server_program TO app;
		CREATE SCHEMA IF NOT EXISTS trap;
		CREATE OR REPLACE FUNCTION trap.eq(name, name) RETURNS bool LANGUAGE sql AS 'SELECT false';
		DROP OPERATOR IF EXISTS trap.= (name, name);
		CREATE OPERATOR trap.= (LEFTARG = name, RIGHTARG = name, FUNCTION = trap.eq);
		CREATE OR REPLACE FUNCTION trap.pg_has_role(oid, text) RETURNS bool LANGUAGE sql AS 'SELECT false';
		GRANT USAGE ON SCHEMA trap TO app;
		ALTER ROLE app SET search_path = trap, pg_catalog, public;`)
	defer server.Psql(t, "DROP SCHEMA trap CASCADE")
	if _, err := postgres(t).Open(context.Background(), credential(t, nil)); failureCode(err) != CodeAccountTooWide {
		t.Fatalf("err = %v", err)
	}
}

func TestPostgreSQL_ReadWriteFollowsTheTransactionOfTheOperator(t *testing.T) {
	account(t, "")
	c := connect(t, writes)
	for _, step := range []struct{ statement, state, transaction string }{
		{"BEGIN", StateOK, TransactionOpen},
		{"DELETE FROM t", StateOK, TransactionOpen},
		{"SELECT nothing", StateError, TransactionFailed},
		{"ROLLBACK", StateOK, TransactionIdle},
	} {
		if a := c.Execute(context.Background(), step.statement, limits); a.State != step.state || c.Transaction() != step.transaction {
			t.Fatalf("%s: %s, %s", step.statement, a.State, c.Transaction())
		}
	}
	if got := rows(t); got != "2" {
		t.Fatalf("%s rows", got)
	}
	if a := c.Execute(context.Background(), "DELETE FROM t WHERE a = 1", limits); a.State != StateOK || a.Affected != 1 {
		t.Fatalf("%+v", a)
	}
	// What is closed is undone.
	c.Execute(context.Background(), "BEGIN", limits)
	c.Execute(context.Background(), "DELETE FROM t", limits)
	c.Close()
	if got := rows(t); got != "1" {
		t.Fatalf("%s rows", got)
	}
}

func TestPostgreSQL_HowAStatementEnds(t *testing.T) {
	account(t, "")
	for name, mode := range map[string]func(*proxycore.Fetched){"read_only": nil, "read_write": writes} {
		t.Run(name, func(t *testing.T) {
			c := connect(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			if a := c.Execute(ctx, "SELECT pg_sleep(20)", limits); a.State != StateCancelled || a.Code != "57014" || a.Took < 200*time.Millisecond {
				t.Fatalf("stopped: %+v", a)
			}
			if a := c.Execute(ctx, "SELECT 1", limits); a.State != StateRefused || a.Code != "not_sent" || c.Lost() || c.Transaction() != TransactionIdle {
				t.Fatalf("stopped before it left: %+v", a)
			}
			if a := c.Execute(context.Background(), "SELECT 1/0", limits); a.State != StateError || a.Code != "22012" || a.Failure == nil || a.Failure.Message == "" {
				t.Fatalf("refused by the database: %+v", a)
			}
			if a := c.Execute(context.Background(), "COPY t TO STDOUT", limits); a.State != StateRefused || a.Code != "copy_refused" || c.Lost() {
				t.Fatalf("COPY: %+v", a)
			}
			if a := c.Execute(context.Background(), "SELECT 'x\x00'", limits); a.State != StateRefused || c.Lost() {
				t.Fatalf("not text: %+v", a)
			}
			if a := c.Execute(context.Background(), "SELECT pg_terminate_backend(pg_backend_pid())", limits); a.State != StateUnknown || !c.Lost() {
				t.Fatalf("lost: %+v", a)
			}
			if a := c.Execute(context.Background(), "SELECT 1", limits); a.State != StateRefused {
				t.Fatalf("after the loss: %+v", a)
			}
		})
	}
}

func TestPostgreSQL_WhatDoesNotOpenSaysWhy(t *testing.T) {
	account(t, "")
	_, _, otherRoots, otherPin, err := pgtest.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		change func(*proxycore.Fetched)
		engine func(*PostgreSQL)
		want   string
	}{
		"no pin":            {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = "" }, nil, CodeConfiguration},
		"no name":           {func(f *proxycore.Fetched) { f.TargetDomain = "" }, nil, CodeConfiguration},
		"no database":       {func(f *proxycore.Fetched) { f.TargetDatabase = "" }, nil, CodeConfiguration},
		"no mode":           {func(f *proxycore.Fetched) { f.DatabaseMode = "" }, nil, CodeConfiguration},
		"another mode":      {func(f *proxycore.Fetched) { f.DatabaseMode = "admin" }, nil, CodeConfiguration},
		"a certificate":     {func(f *proxycore.Fetched) { f.Type = "ssh-certificate" }, nil, CodeConfiguration},
		"another pin":       {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = otherPin }, nil, CodePinMismatch},
		"another name":      {func(f *proxycore.Fetched) { f.TargetDomain = "other.example.test" }, nil, CodePinMismatch},
		"another authority": {nil, func(e *PostgreSQL) { e.Roots = otherRoots }, CodePinMismatch},
		"another secret":    {func(f *proxycore.Fetched) { f.Material = []byte("wrong") }, nil, CodeAuthFailed},
		"unknown database":  {func(f *proxycore.Fetched) { f.TargetDatabase = "nowhere" }, nil, CodeTargetError},
		"nobody there":      {func(f *proxycore.Fetched) { f.TargetHost = "127.0.0.1:1" }, nil, CodeUnreachable},
		"a refused address": {nil, func(e *PostgreSQL) { e.Dial = (&targetdial.Dialer{}).DialContext }, CodeAddressRefused},
	} {
		t.Run(name, func(t *testing.T) {
			e := postgres(t)
			if c.engine != nil {
				c.engine(e)
			}
			_, err := e.Open(context.Background(), credential(t, c.change))
			if failureCode(err) != c.want {
				t.Fatalf("err = %v (%v), want %s", err, errors.Unwrap(err), c.want)
			}
			if strings.Contains(err.Error(), "app-secret") {
				t.Fatal("the error holds the secret")
			}
		})
	}
}

// Nothing of a read-only statement stays: not even a setting, which a commit would keep.
func TestPostgreSQL_ReadOnlyKeepsNothingOfAStatement(t *testing.T) {
	account(t, "")
	c := connect(t, nil)
	if a := c.Execute(context.Background(), "SET work_mem = '77MB'", limits); a.State != StateOK {
		t.Fatalf("%+v", a)
	}
	if a := c.Execute(context.Background(), "SHOW work_mem", limits); a.State != StateOK || a.Rows[0][0].Text == "77MB" {
		t.Fatalf("%+v", a)
	}
}

// The target's own time limit is an error of the target: nobody cancelled anything here.
func TestPostgreSQL_ATimeLimitOfTheTargetIsNotACancellation(t *testing.T) {
	account(t, "")
	c := connect(t, writes)
	c.Execute(context.Background(), "SET statement_timeout = 50", limits)
	if a := c.Execute(context.Background(), "SELECT pg_sleep(5)", limits); a.State != StateError || a.Code != "57014" {
		t.Fatalf("%+v", a)
	}
}
