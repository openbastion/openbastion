package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/pkg/workbench/mytest"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

var mysqlServers []*mytest.Server

// eachMySQL runs a test on MySQL and on MariaDB, with an account "app" that may read the database "db".
func eachMySQL(t *testing.T, run func(t *testing.T, s *mytest.Server)) {
	mytest.Each(t, mysqlServers, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, `DROP DATABASE IF EXISTS db; CREATE DATABASE db CHARACTER SET utf8mb4;
			DROP USER IF EXISTS app; CREATE USER app IDENTIFIED BY 'app-secret'; GRANT SELECT, SHOW VIEW ON db.* TO app;
			CREATE TABLE db.t (a int); INSERT INTO db.t VALUES (1), (2);`)
		run(t, s)
	})
}

func mysqlCredential(t testing.TB, s *mytest.Server, change func(*proxycore.Fetched)) *proxycore.Credential {
	t.Helper()
	fetched := proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr, TargetUser: "app", TargetDatabase: "db", DatabaseMode: ReadOnly,
		TLSCertificateSHA256: s.Fingerprint, TargetDomain: mytest.ServerName}
	if change != nil {
		change(&fetched)
	}
	cred, err := proxycore.NewCredentialFetcher(vault{fetched}, "database-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	return cred
}

func openMySQL(t testing.TB, s *mytest.Server, change func(*proxycore.Fetched)) (Connection, error) {
	t.Helper()
	return (&MySQL{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}).Open(context.Background(), mysqlCredential(t, s, change))
}

func connectMySQL(t testing.TB, s *mytest.Server, change func(*proxycore.Fetched)) Connection {
	t.Helper()
	c, err := openMySQL(t, s, change)
	if err != nil {
		t.Fatalf("%v: %v", err, errors.Unwrap(err))
	}
	t.Cleanup(c.Close)
	return c
}

func mysqlRows(t testing.TB, s *mytest.Server) string {
	t.Helper()
	return s.Admin(t, "SELECT COUNT(*) FROM db.t")
}

func TestMySQL_ReadOnlyReads(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, "CREATE VIEW db.v AS SELECT a FROM db.t")
		c := connectMySQL(t, s, nil)
		if a := c.Execute(context.Background(), "SELECT COUNT(*) FROM t", limits); a.State != StateOK || a.Rows[0][0].Text != "2" || a.Columns[0].Type != "bigint" {
			t.Fatalf("%+v", a)
		}
		for _, statement := range []string{"WITH x AS (SELECT a FROM t) SELECT * FROM x", "(SELECT 1) UNION (SELECT 2)", "EXPLAIN SELECT * FROM t", "DESCRIBE t", "SHOW TABLES", "SHOW CREATE TABLE t", "SHOW CREATE VIEW v",
			"SHOW FULL COLUMNS FROM t", "SHOW INDEX FROM t", "SHOW VARIABLES LIKE 'version'", "SHOW STATUS LIKE 'Uptime'", "SHOW DATABASES", "SHOW GRANTS", "SHOW TABLE STATUS", "TABLE t", "VALUES ROW(1), ROW(2)", "VALUES (1), (2)"} {
			own := map[string]string{"TABLE t": mytest.MySQL, "VALUES ROW(1), ROW(2)": mytest.MySQL, "VALUES (1), (2)": mytest.MariaDB}[statement]
			if own != "" && own != s.Flavour {
				continue
			}
			if a := c.Execute(context.Background(), statement, limits); a.State != StateOK || len(a.Columns) == 0 {
				t.Errorf("%s: %s %s", statement, a.State, a.Code)
			}
		}
		if c.Lost() || c.Transaction() != TransactionIdle {
			t.Fatalf("lost %t, transaction %s", c.Lost(), c.Transaction())
		}
	})
}

func TestMySQL_ReadOnlyWritesNothingHoweverItIsAsked(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		outside := filepath.Join(s.Dir(), "written")
		s.Admin(t, `GRANT ALL ON db.* TO app;
DELIMITER //
			CREATE FUNCTION db.writes() RETURNS int DETERMINISTIC MODIFIES SQL DATA BEGIN DELETE FROM db.t; RETURN 1; END//
			CREATE PROCEDURE db.leaves() BEGIN COMMIT; SET SESSION TRANSACTION READ WRITE; DELETE FROM db.t; SELECT 1; END//
`)
		// The account may write here, and would not be opened in read_only: what is left to refuse is the
		// transaction, and what the target takes as one statement.
		c := connectMySQL(t, s, writes)
		m := c.(*mySQL)
		var err error
		if m.blocks, err = m.conn.RunsBlocks(); err != nil || m.blocks != (s.Flavour == mytest.MariaDB) {
			t.Fatalf("blocks %t, %v", m.blocks, err)
		}
		m.readOnly = true
		refused := map[string]string{ // the code of the target, or this proxy's own
			"SELECT writes()":                         "1792",
			"SELECT 1; DELETE FROM t":                 "1064",
			"SELECT LOAD_FILE('/etc/hosts')":          "",
			"SELECT * FROM mysql.user":                "1142",
			"SELECT 1 INTO OUTFILE '" + outside + "'": map[string]string{mytest.MySQL: "1227", mytest.MariaDB: "1045"}[s.Flavour],
		}
		outOfRead := []string{"DELETE FROM t", "INSERT INTO t VALUES (3)", "TRUNCATE t", "CREATE TABLE u (a int)", "DROP TABLE t", "CREATE TEMPORARY TABLE u (a int)",
			"SET PASSWORD = 'other'", "ALTER USER CURRENT_USER() IDENTIFIED BY 'other'"}
		// These run on MySQL, and give nothing: the next statement has its own transaction.
		leaving := []string{"COMMIT", "START TRANSACTION READ WRITE", "SET SESSION TRANSACTION READ WRITE", "SET @x = 1", "SET autocommit = 0", "SET completion_type = 1", "PREPARE w FROM 'DELETE FROM t'", "LOCK TABLES t WRITE",
			"HANDLER t OPEN", "USE mysql", "DO SLEEP(0)", "SELECT 1 INTO @x"}
		if s.Flavour == mytest.MariaDB {
			for _, statement := range append(append(outOfRead, leaving...),
				"CALL leaves()",
				"BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; DELETE FROM t; SELECT 1; END",
				"BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; SET PASSWORD = PASSWORD('other'); SELECT 1; END",
				"EXECUTE IMMEDIATE 'BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; DELETE FROM t; END'",
				"EXECUTE IMMEDIATE 'SELECT 1'",
				"IF 1 THEN COMMIT; SET SESSION TRANSACTION READ WRITE; DELETE FROM t; SELECT 1; END IF",
				"/*M!100000 BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; DELETE FROM t; SELECT 1; END */",
				"SET STATEMENT tx_read_only = 0 FOR DELETE FROM t",
			) {
				refused[statement] = codeNotARead
			}
			refused["DELETE FROM t RETURNING a"] = "1792"
			refused["SET STATEMENT tx_read_only = 0 FOR DELETE FROM t RETURNING a"] = "1792"
		} else {
			for _, statement := range outOfRead {
				refused[statement] = "1792"
			}
		}
		for statement, want := range refused {
			a := c.Execute(context.Background(), statement, limits)
			switch {
			case want == "":
				if a.State != StateOK || !a.Rows[0][0].Null {
					t.Errorf("%s: %+v", statement, a)
				}
			case want == codeNotARead && a.State == StateError && a.Code == "1792": // refused by the transaction as it is prepared
			case a.Code != want || (a.State == StateRefused) != (want == codeNotARead):
				t.Errorf("%s: %s %s, want %s", statement, a.State, a.Code, want)
			}
			if c.Lost() || c.Transaction() != TransactionIdle {
				t.Fatalf("%s: lost %t, transaction %s", statement, c.Lost(), c.Transaction())
			}
		}
		for _, statement := range leaving {
			c.Execute(context.Background(), statement, limits)
			for _, write := range []string{"DELETE FROM t", "SELECT writes()", "EXECUTE w", "SET PASSWORD = 'other'"} {
				if a := c.Execute(context.Background(), write, limits); a.State == StateOK {
					t.Errorf("after %s, %s ran", statement, write)
				}
			}
		}
		if got := mysqlRows(t, s); got != "2" {
			t.Fatalf("%s rows are left", got)
		}
		if _, err := os.Stat(outside); err == nil {
			t.Fatal("a file was written")
		}
		connectMySQL(t, s, writes) // the password is still the Vault's
	})
}

func TestMySQL_ReadOnlyRefusesAnAccountThatCanDoMore(t *testing.T) {
	grants := map[string]string{
		"files":                     "GRANT FILE ON *.* TO app",
		"tables made":               "GRANT CREATE ON db.* TO app",
		"rows written":              "GRANT INSERT ON db.t TO app",
		"one column written":        "GRANT SELECT (a), UPDATE (a) ON db.t TO app",
		"a database, wholly":        "GRANT ALL ON other.* TO app",
		"everything":                "GRANT ALL ON *.* TO app",
		"temporary tables":          "GRANT CREATE TEMPORARY TABLES ON db.* TO app",
		"locks":                     "GRANT LOCK TABLES ON db.* TO app",
		"routines":                  "GRANT EXECUTE ON db.* TO app",
		"rights to give":            "GRANT SELECT ON db.* TO app WITH GRANT OPTION",
		"a role":                    "DROP ROLE IF EXISTS middle; CREATE ROLE middle; GRANT FILE ON *.* TO middle; GRANT middle TO app",
		"the place of another":      "GRANT PROXY ON root@localhost TO app",
		"a name that looks like it": "GRANT INSERT ON `ON SELECT`.* TO app",
	}
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		for name, grant := range grants {
			t.Run(name, func(t *testing.T) {
				s.Admin(t, "DROP USER app; CREATE USER app IDENTIFIED BY 'app-secret'; GRANT SELECT ON db.* TO app; "+grant)
				if c, err := openMySQL(t, s, nil); c != nil || failureCode(err) != CodeAccountTooWide {
					t.Fatalf("err = %v, want %s", err, CodeAccountTooWide)
				}
				connectMySQL(t, s, writes) // read_write does not judge the account
			})
		}
		s.Admin(t, "DROP USER app; CREATE USER app IDENTIFIED BY 'app-secret' REQUIRE SSL WITH MAX_USER_CONNECTIONS 10; GRANT SELECT ON db.* TO app; GRANT SELECT (a) ON db.t TO app; GRANT SHOW DATABASES ON *.* TO app; GRANT SELECT ON `with GRANT OPTION``ON`.* TO app")
		connectMySQL(t, s, nil)
	})
}

// The rights are read whole, or the account is not opened: the one that writes may be the last.
func TestMySQL_ReadOnlyRefusesMoreRightsThanItReads(t *testing.T) {
	var script strings.Builder
	for i := range maxGrants {
		fmt.Fprintf(&script, "GRANT SELECT ON many%d.* TO app;", i)
	}
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, script.String())
		if c, err := openMySQL(t, s, nil); c != nil || failureCode(err) != CodeAccountTooWide {
			t.Fatalf("err = %v, want %s", err, CodeAccountTooWide)
		}
	})
}

// A statement stopped on the target by somebody else was not stopped by the operator.
func TestMySQL_StoppedByTheTargetIsAnError(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		c := connectMySQL(t, s, nil)
		s.Admin(t, "INSERT INTO db.t VALUES (3), (4), (5), (6), (7), (8), (9), (10)")
		const endless = "SELECT COUNT(*) FROM t a, t b, t c, t d, t e, t f, t g, t h, t i WHERE a.a + b.a + c.a + d.a + e.a + f.a + g.a + h.a + i.a = -1"
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ended := make(chan Answer, 1)
		go func() { ended <- c.Execute(ctx, endless, limits) }()
		id := ""
		for id == "" && ctx.Err() == nil {
			time.Sleep(50 * time.Millisecond)
			id = s.Admin(t, "SELECT id FROM information_schema.processlist WHERE info = '"+endless+"'")
		}
		s.Admin(t, "KILL QUERY "+id)
		if a := <-ended; a.State != StateError || a.Code != "1317" {
			t.Fatalf("%+v", a)
		}
	})
}

func TestOnlyReads(t *testing.T) {
	for grant, want := range map[string]bool{
		"GRANT USAGE ON *.* TO `app`@`%`":                                          true,
		"GRANT USAGE ON *.* TO `app`@`%` IDENTIFIED BY PASSWORD '*AB' REQUIRE SSL": true,
		"GRANT SELECT, SHOW VIEW ON `db`.* TO \"app\"@\"%\"":                       true,
		"GRANT SELECT (`a`, `b)`), SHOW VIEW ON `db`.`t` TO `app`@`%`":             true,
		"GRANT SELECT(`a`) ON `db`.`t` TO `app`@`%`":                               true,
		"":             false,
		"GRANT ":       false,
		"GRANT SELECT": false,
		"GRANT ALL PRIVILEGES ON *.* TO `app`@`%`":                 false,
		"GRANT `r`@`%` TO `app`@`%`":                               false,
		"GRANT `r ON x` TO `app`@`%`":                              false,
		"GRANT PROXY ON ``@`` TO `app`@`%`":                        false,
		"GRANT SELECT, FILE ON *.* TO `app`@`%`":                   false,
		"GRANT SELECT ON *.* TO `app`@`%` WITH GRANT OPTION":       false,
		"GRANT SELECT (`a` ON *.* TO `app`@`%`":                    false,
		"GRANT SELECT (`a`), INSERT (`a`) ON `d`.`t` TO `app`@`%`": false,
		"GRANT SELECT ON `d TO `app`@`%`":                          false,
		"GRANT SELECT ON *.* TO 'a\\' WITH GRANT OPTION":           false,
		"REVOKE SELECT ON `db`.* FROM `app`@`%`":                   false,
		"SET DEFAULT ROLE `r` FOR `app`@`%`":                       false,
		"grant select on *.* to app":                               false,
	} {
		if got := onlyReads(grant); got != want {
			t.Errorf("%s: %t, want %t", grant, got, want)
		}
	}
}

// Nothing of a read-only statement stays for the next one.
func TestMySQL_ReadOnlyKeepsNothingOfAStatement(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		c := connectMySQL(t, s, nil)
		if a := c.Execute(context.Background(), "SELECT @x := 5, GET_LOCK('held', 0)", limits); a.State != StateOK {
			t.Fatalf("%+v", a)
		}
		if a := c.Execute(context.Background(), "SELECT @x, IS_FREE_LOCK('held')", limits); a.State != StateOK || !a.Rows[0][0].Null || a.Rows[0][1].Text != "1" {
			t.Fatalf("%+v", a)
		}
	})
}

func TestMySQL_ReadWriteFollowsTheTransactionOfTheOperator(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, "GRANT ALL ON db.* TO app")
		c := connectMySQL(t, s, writes)
		for _, step := range []struct{ statement, state, transaction string }{
			{"BEGIN", StateOK, TransactionOpen},
			{"DELETE FROM t", StateOK, TransactionOpen},
			{"SELECT nothing", StateError, TransactionOpen},
			{"ROLLBACK", StateOK, TransactionIdle},
			{"BEGIN", StateOK, TransactionOpen},
			{"CREATE TABLE u (a int)", StateOK, TransactionIdle}, // it commits what was open
		} {
			if a := c.Execute(context.Background(), step.statement, limits); a.State != step.state || c.Transaction() != step.transaction {
				t.Fatalf("%s: %s, %s", step.statement, a.State, c.Transaction())
			}
		}
		if got := mysqlRows(t, s); got != "2" {
			t.Fatalf("%s rows", got)
		}
		if a := c.Execute(context.Background(), "DELETE FROM t WHERE a = 1", limits); a.State != StateOK || a.Affected != 1 {
			t.Fatalf("%+v", a)
		}
		// What is closed is undone.
		c.Execute(context.Background(), "BEGIN", limits)
		c.Execute(context.Background(), "DELETE FROM t", limits)
		c.Close()
		for range 50 { // the target rolls back once it sees the end
			if mysqlRows(t, s) == "1" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s rows", mysqlRows(t, s))
	})
}

func TestMySQL_HowAStatementEnds(t *testing.T) {
	const endless = "SELECT COUNT(*) FROM information_schema.columns a, information_schema.columns b, information_schema.columns c WHERE a.column_name = CONCAT(b.column_name, c.column_name)"
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		for name, mode := range map[string]func(*proxycore.Fetched){"read_only": nil, "read_write": writes} {
			t.Run(name, func(t *testing.T) {
				c := connectMySQL(t, s, mode)
				ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
				defer cancel()
				if a := c.Execute(ctx, endless, limits); a.State != StateCancelled || a.Code != "1317" || a.Took < 200*time.Millisecond {
					t.Fatalf("stopped: %+v", a)
				}
				if a := c.Execute(ctx, "SELECT 1", limits); a.State != StateRefused || a.Code != "not_sent" || c.Lost() || c.Transaction() != TransactionIdle {
					t.Fatalf("stopped before it left: %+v", a)
				}
				if a := c.Execute(context.Background(), "SELECT nothing", limits); a.State != StateError || a.Code != "1054" || a.Failure == nil || a.Failure.Message == "" {
					t.Fatalf("refused by the database: %+v", a)
				}
				if a := c.Execute(context.Background(), "SELECT 'x\x00'", limits); a.State != StateRefused || c.Lost() {
					t.Fatalf("not text: %+v", a)
				}
				id := c.Execute(context.Background(), "SELECT CONNECTION_ID()", limits).Rows[0][0].Text
				s.Admin(t, "KILL CONNECTION "+id)
				if a := c.Execute(context.Background(), "SELECT 1", limits); a.State == StateOK || !c.Lost() {
					t.Fatalf("lost: %+v", a)
				}
				if a := c.Execute(context.Background(), "SELECT 1", limits); a.State != StateRefused {
					t.Fatalf("after the loss: %+v", a)
				}
			})
		}
	})
}

func TestMySQL_WhatDoesNotOpenSaysWhy(t *testing.T) {
	_, _, otherRoots, otherPin, err := pgtest.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		for name, c := range map[string]struct {
			change func(*proxycore.Fetched)
			engine func(*MySQL)
			want   string
		}{
			"no pin":            {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = "" }, nil, CodeConfiguration},
			"no name":           {func(f *proxycore.Fetched) { f.TargetDomain = "" }, nil, CodeConfiguration},
			"no database":       {func(f *proxycore.Fetched) { f.TargetDatabase = "" }, nil, CodeConfiguration},
			"another mode":      {func(f *proxycore.Fetched) { f.DatabaseMode = "admin" }, nil, CodeConfiguration},
			"a certificate":     {func(f *proxycore.Fetched) { f.Type = "ssh-certificate" }, nil, CodeConfiguration},
			"another pin":       {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = otherPin }, nil, CodePinMismatch},
			"another name":      {func(f *proxycore.Fetched) { f.TargetDomain = "other.example.test" }, nil, CodePinMismatch},
			"another authority": {nil, func(e *MySQL) { e.Roots = otherRoots }, CodePinMismatch},
			"another secret":    {func(f *proxycore.Fetched) { f.Material = []byte("wrong") }, nil, CodeAuthFailed},
			"unknown database":  {func(f *proxycore.Fetched) { f.TargetDatabase = "nowhere" }, nil, CodeTargetError},
			"nobody there":      {func(f *proxycore.Fetched) { f.TargetHost = "127.0.0.1:1" }, nil, CodeUnreachable},
			"a refused address": {nil, func(e *MySQL) { e.Dial = (&targetdial.Dialer{}).DialContext }, CodeAddressRefused},
		} {
			e := &MySQL{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}
			if c.engine != nil {
				c.engine(e)
			}
			_, err := e.Open(context.Background(), mysqlCredential(t, s, c.change))
			if failureCode(err) != c.want {
				t.Errorf("%s: %v (%v), want %s", name, err, errors.Unwrap(err), c.want)
			}
			if err != nil && strings.Contains(err.Error(), "app-secret") {
				t.Errorf("%s: the error holds the secret", name)
			}
		}
	})
}

func TestMySQLExplore_ReadsTheStructure(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, "CREATE TABLE db.parent (`i``d` int, b int, PRIMARY KEY (b, `i``d`)); CREATE TABLE db.orders (id int unsigned AUTO_INCREMENT PRIMARY KEY, label varchar(20) NOT NULL DEFAULT 'x' COMMENT 'what it is', b int, p int, UNIQUE KEY pair (label(3), b), CONSTRAINT up FOREIGN KEY (b, p) REFERENCES db.parent (b, `i``d`)) COMMENT 'all of them';"+
			"CREATE TABLE db.Orders (upper_one int); CREATE VIEW db.recent AS SELECT 1 AS one")
		c := connectMySQL(t, s, nil)
		if got := read(t, c, workbench.ExploreSchemas, "", ""); !strings.HasPrefix(got, "db\n") || !strings.Contains(got, "information_schema") {
			t.Errorf("schemas: %s", got)
		}
		got := read(t, c, workbench.ExploreRelations, "db", "")
		for _, want := range []string{"Orders|table|0|-", "orders|table|0|all of them", "recent|view|-|-", "t|table|2|-"} {
			if !strings.Contains("\n"+got+"\n", "\n"+want+"\n") {
				t.Errorf("no %s in %s", want, got)
			}
		}
		text, number := "x", "int unsigned"
		if s.Flavour == mytest.MariaDB {
			text, number = "'x'", "int(10) unsigned"
		}
		if got := read(t, c, workbench.ExploreColumns, "db", "orders"); !strings.HasPrefix(got, "id|"+number+"|yes|-|auto_increment|-\nlabel|varchar(20)|yes|"+text+"|-|what it is\nb|int") {
			t.Errorf("columns: %s", got)
		}
		if got := read(t, c, workbench.ExploreColumns, "db", "Orders"); !strings.HasPrefix(got, "upper_one|") || strings.Contains(got, "\n") {
			t.Errorf("columns of another case: %s", got)
		}
		if got := read(t, c, workbench.ExploreIndexes, "db", "orders"); got != "PRIMARY|yes|yes|BTREE (id)\npair|no|yes|BTREE (label(3), b)\nup|no|no|BTREE (b, p)" {
			t.Errorf("indexes: %s", got)
		}
		if got := read(t, c, workbench.ExploreConstraints, "db", "orders"); !strings.HasPrefix(got, "PRIMARY|PRIMARY KEY (`id`)\npair|UNIQUE (`label`, `b`)") {
			t.Errorf("constraints: %s", got)
		}
		s.Admin(t, "GRANT ALL ON db.* TO app")
		w := connectMySQL(t, s, writes)
		if got := read(t, w, workbench.ExploreConstraints, "db", "orders"); !strings.HasSuffix(got, "\nup|FOREIGN KEY (`b`, `p`) REFERENCES `db`.`parent` (`b`, `i``d`)") {
			t.Errorf("constraints: %s", got)
		}
		if got := read(t, w, workbench.ExploreConstraints, "db", "parent"); got != "PRIMARY|PRIMARY KEY (`b`, `i``d`)" {
			t.Errorf("a primary key: %s", got)
		}
		if got := c.Explore(workbench.Request{What: "tables"}); got != "" {
			t.Errorf("an unknown read: %s", got)
		}
	})
}

// A name is a name, whatever it holds and whatever the target's settings are.
func TestMySQLExplore_ANameIsNeverRead(t *testing.T) {
	names := []string{`it's`, `back\slash`, `\'; SELECT 1; --`, `$relation`, `$schema`, "sp ace`q", `é"`}
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, "GRANT ALL ON db.* TO app")
		for _, name := range names {
			s.Admin(t, "CREATE TABLE db.`"+strings.ReplaceAll(name, "`", "``")+"` (only_column text)")
		}
		for _, mode := range []string{"", "NO_BACKSLASH_ESCAPES", "ANSI", "NO_BACKSLASH_ESCAPES,ANSI_QUOTES,PIPES_AS_CONCAT"} {
			c := connectMySQL(t, s, writes)
			if a := c.Execute(context.Background(), "SET sql_mode = '"+mode+"'", limits); a.State != StateOK {
				t.Fatalf("%+v", a)
			}
			for _, name := range names {
				if got := read(t, c, workbench.ExploreColumns, "db", name); !strings.HasPrefix(got, "only_column|text|no|") {
					t.Errorf("%s, %q: %q", mode, name, got)
				}
			}
			c.Close()
		}
	})
}

// What MariaDB is sent in read_only without returning rows.
func TestMySQL_WhatOnlySaysSomethingOfItsSession(t *testing.T) {
	for _, text := range []string{"BEGIN", "begin work;", " COMMIT ", "ROLLBACK", "START TRANSACTION", "start transaction read only", "START TRANSACTION WITH CONSISTENT SNAPSHOT", "USE db", "USE `a b`;",
		"SET NAMES utf8mb4", "SET autocommit=0", "SET @@session.sql_mode = 'ANSI'", "SET @a = 'STATEMENT'", "SET `sql_mode` = ''", "SET\nautocommit = 1,\n@b = 2", "SET SESSION TRANSACTION ISOLATION LEVEL READ COMMITTED"} {
		if !plain(text) {
			t.Errorf("refused: %q", text)
		}
	}
	for _, text := range []string{"", "BEGIN NOT ATOMIC SET @a = 1; END", "BEGIN SET @a = 1; END", "COMMIT AND CHAIN", "START TRANSACTION; COMMIT", "USE db; COMMIT", "USE `db` COMMIT", "SET STATEMENT a=1 FOR SELECT 1", "set statement a=1 FOR SELECT 1",
		"SET\nSTATEMENT a=1 FOR BEGIN NOT ATOMIC END", "SET \vSTATEMENT a=1 FOR SELECT 1", "SET /**/ STATEMENT a=1 FOR SELECT 1", "SET -- x\nSTATEMENT a=1 FOR SELECT 1", "SET # x\nSTATEMENT a=1 FOR SELECT 1", "/*!SET*/ @a = 1", "SET @a = 1 /*! */",
		"SETUP", "IF 1 THEN COMMIT; END IF", "x: LOOP END LOOP", "CALL p()", "DO 1", "EXECUTE p", "PREPARE p FROM 'x'", "KILL 1", "FLUSH TABLES", "INSERT INTO t VALUES (1)"} {
		if plain(text) {
			t.Errorf("let through: %q", text)
		}
	}
}
