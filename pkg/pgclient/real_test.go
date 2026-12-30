package pgclient

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

var server *pgtest.Server

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m, &server)) }

var wide = Limits{Rows: 1000, Bytes: 4 << 20, CellBytes: 64 << 10}

func realConfig(t testing.TB, user string) Config {
	t.Helper()
	s := pgtest.Require(t, server)
	config, err := tlspin.ServerConfig(s.Fingerprint, s.Roots, pgtest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Address: s.Addr, User: user, Database: "postgres", ApplicationName: "openbastion", TLS: config, Dial: (&net.Dialer{}).DialContext}
}

func open(t testing.TB, user, password string) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Open(ctx, realConfig(t, user), []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func run(t testing.TB, c *Conn, statement string) *Result {
	t.Helper()
	r, err := c.Execute(context.Background(), statement, wide)
	if err != nil {
		var refused *ServerError
		if errors.As(err, &refused) {
			t.Fatalf("%s: %v: %s", statement, err, refused.Message)
		}
		t.Fatalf("%s: %v", statement, err)
	}
	return r
}

func code(err error) string {
	var refused *ServerError
	if errors.As(err, &refused) {
		return refused.Code
	}
	return ""
}

func TestReal_AResultIsReadAsText(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	r := run(t, c, `SELECT 9007199254740993::bigint AS big, 0.1000000000000000000001::numeric AS n, NULL::text AS none, 'é<b>' AS "Nom"`)
	if len(r.Rows) != 1 || r.Rows[0][0].Text != "9007199254740993" || r.Rows[0][1].Text != "0.1000000000000000000001" || !r.Rows[0][2].Null || r.Rows[0][3].Text != "é<b>" {
		t.Fatalf("rows = %+v", r.Rows)
	}
	if r.Columns[3].Name != "Nom" || r.Columns[0].Type != 20 || r.Affected != 1 || r.Truncated || c.Transaction() != TxIdle || c.ServerVersion() == "" {
		t.Fatalf("result = %+v, version %q", r, c.ServerVersion())
	}
	if r := run(t, c, "-- nothing"); len(r.Rows) != 0 || r.Tag != "" {
		t.Fatalf("an empty statement: %+v", r)
	}
	if r := run(t, c, "SELECT"); len(r.Columns) != 0 || len(r.Rows) != 1 {
		t.Fatalf("a row of nothing: %+v", r)
	}
}

func TestReal_OneStatementPerMessage(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	if _, err := c.Execute(context.Background(), "SELECT 1; CREATE TABLE second_statement()", wide); code(err) != "42601" {
		t.Fatalf("err = %v, want 42601", err)
	}
	if r := run(t, c, "SELECT to_regclass('second_statement')"); !r.Rows[0][0].Null {
		t.Fatal("the second statement ran")
	}
}

func TestReal_LimitsOfAResult(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	r, err := c.Execute(context.Background(), "SELECT g, repeat('é', 100) FROM generate_series(1, 100000000) g", Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 51})
	if err != nil || len(r.Rows) != 10 || !r.Truncated || r.Affected != 10 {
		t.Fatalf("%v, %d rows, truncated %t, %d affected", err, len(r.Rows), r.Truncated, r.Affected)
	}
	if cell := r.Rows[0][1]; !cell.Cut || cell.Text != strings.Repeat("é", 25) {
		t.Fatalf("a cut cell: %+v", cell)
	}
	if r, err = c.Execute(context.Background(), "SELECT g FROM generate_series(1, 10) g", Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 51}); err != nil || len(r.Rows) != 10 || r.Truncated {
		t.Fatalf("a result that fits: %v, %+v", err, r)
	}
	r, err = c.Execute(context.Background(), "SELECT repeat('x', 1000) FROM generate_series(1, 100)", Limits{Rows: 1000, Bytes: 10000, CellBytes: 2000})
	if err != nil || len(r.Rows) != 9 || !r.Truncated || r.Affected != 100 {
		t.Fatalf("%v, %d rows, truncated %t, %d affected", err, len(r.Rows), r.Truncated, r.Affected)
	}
	// A value of 200 MB is read, and never held.
	if r, err = c.Execute(context.Background(), "SELECT repeat('x', 200000000)", wide); err != nil || !r.Rows[0][0].Cut || len(r.Rows[0][0].Text) != 64<<10 {
		t.Fatalf("a large value: %v", err)
	}
	run(t, c, "SELECT 1")
}

func TestReal_CopyIsRefusedAndLeavesNothing(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	run(t, c, "CREATE TABLE copied (a int)")
	for _, statement := range []string{
		"COPY copied FROM STDIN",
		"/* hidden */ COPY copied TO STDOUT",
		"COPY (INSERT INTO copied VALUES (1), (2) RETURNING a) TO STDOUT",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := c.Execute(ctx, statement, wide)
		cancel()
		if !errors.Is(err, ErrCopyRefused) {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if r := run(t, c, "SELECT count(*) FROM copied"); r.Rows[0][0].Text != "0" {
		t.Fatalf("a refused COPY left %s rows", r.Rows[0][0].Text)
	}
	run(t, c, "BEGIN")
	if _, err := c.Execute(context.Background(), "COPY copied TO STDOUT", wide); !errors.Is(err, ErrCopyRefused) || c.Transaction() != TxFailed {
		t.Fatalf("in a transaction: %v, state %c", err, c.Transaction())
	}
	run(t, c, "ROLLBACK")
}

func TestReal_TransactionsAndWhatRunsOutsideOne(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	run(t, c, "CREATE TABLE kept (a int PRIMARY KEY DEFERRABLE INITIALLY DEFERRED)")
	if r := run(t, c, "INSERT INTO kept VALUES (1), (2)"); r.Affected != 2 || r.Tag != "INSERT 0 2" {
		t.Fatalf("%+v", r)
	}
	// A constraint checked at the commit fails after the statement ended.
	if _, err := c.Execute(context.Background(), "INSERT INTO kept VALUES (1)", wide); code(err) != "23505" {
		t.Fatalf("err = %v, want 23505", err)
	}
	run(t, c, "BEGIN")
	run(t, c, "DELETE FROM kept")
	if c.Transaction() != TxOpen {
		t.Fatalf("state %c", c.Transaction())
	}
	run(t, c, "ROLLBACK")
	if r := run(t, c, "SELECT count(*) FROM kept"); r.Rows[0][0].Text != "2" {
		t.Fatalf("%s rows", r.Rows[0][0].Text)
	}
	run(t, c, "VACUUM kept")
	run(t, c, "CREATE DATABASE made_by_the_test")
	if r := run(t, c, "DO $$ BEGIN RAISE NOTICE 'said %', 1; END $$"); len(r.Notices) != 1 || r.Notices[0] != "NOTICE: said 1" {
		t.Fatalf("notices = %q", r.Notices)
	}
}

func TestReal_AStoppedStatementStopsOnTheTarget(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := c.Execute(ctx, "SELECT pg_sleep(30)", wide); code(err) != "57014" {
		t.Fatalf("err = %v, want 57014", err)
	}
	if took := time.Since(started); took > 4*time.Second {
		t.Fatalf("stopped after %s", took)
	}
	for range 20 { // the request to stop does not fall on what follows
		run(t, c, "SELECT 1")
	}
}

func TestReal_AnEndedConnectionIsAnUnknownOutcome(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	if _, err := c.Execute(context.Background(), "SELECT pg_terminate_backend(pg_backend_pid())", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
		t.Fatalf("err = %v, broken %t", err, c.Broken())
	}
	if _, err := c.Execute(context.Background(), "SELECT 1", wide); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
}

func TestReal_AnotherEncodingEndsTheConnection(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	if _, err := c.Execute(context.Background(), "SET client_encoding = 'LATIN1'", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
		t.Fatalf("err = %v, broken %t: what runs would not be what is recorded", err, c.Broken())
	}
}

func TestReal_OnlySCRAMOpens(t *testing.T) {
	s := pgtest.Require(t, server)
	s.Psql(t, "CREATE ROLE legacy LOGIN PASSWORD 'legacy-canary'; CREATE ROLE trusted LOGIN PASSWORD 'trusted-canary'")
	for user, want := range map[string]error{"legacy": ErrAuthMethod, "trusted": ErrAuthMethod, "postgres": ErrAuthFailed, "nobody": ErrAuthFailed} {
		if _, err := Open(context.Background(), realConfig(t, user), []byte("legacy-canary")); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", user, err, want)
		}
	}
}

// The environment of the process changes nothing (ADR-0237 §17).
func TestReal_TheEnvironmentIsNotRead(t *testing.T) {
	for name, value := range map[string]string{"PGHOST": "192.0.2.1", "PGPORT": "1", "PGUSER": "legacy", "PGDATABASE": "other", "PGSSLMODE": "disable",
		"PGOPTIONS": "-c default_transaction_read_only=on", "PGSERVICE": "x", "PGSERVICEFILE": "/dev/null", "PGPASSFILE": "/dev/null", "PGSSLROOTCERT": "/dev/null", "PGAPPNAME": "x", "PGTARGETSESSIONATTRS": "standby"} {
		t.Setenv(name, value)
	}
	c := open(t, "postgres", pgtest.AdminPassword)
	r := run(t, c, "SELECT current_user, current_setting('default_transaction_read_only'), current_setting('application_name'), (SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid())")
	if got := r.Rows[0]; got[0].Text != "postgres" || got[1].Text != "off" || got[2].Text != "openbastion" || got[3].Text != "t" {
		t.Fatalf("%+v", got)
	}
}
