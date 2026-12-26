package mysqlclient

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/mytest"
)

var servers []*mytest.Server

func TestMain(m *testing.M) { os.Exit(mytest.Main(m, &servers)) }

var wide = Limits{Rows: 1000, Bytes: 4 << 20, CellBytes: 64 << 10}

const secret = "sécret 'of \\ the test"

// each gives every server an account "app" that owns the database "db".
func each(t *testing.T, run func(t *testing.T, s *mytest.Server)) {
	mytest.Each(t, servers, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, `DROP DATABASE IF EXISTS db; CREATE DATABASE db CHARACTER SET utf8mb4; DROP USER IF EXISTS app;
			CREATE USER app IDENTIFIED BY 'sécret ''of \\ the test'; GRANT ALL ON db.* TO app;`)
		run(t, s)
	})
}

func config(t testing.TB, s *mytest.Server, user string) Config {
	t.Helper()
	pinned, err := tlspin.ServerConfig(s.Fingerprint, s.Roots, mytest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Address: s.Addr, User: user, Database: "db", TLS: pinned, Dial: (&net.Dialer{}).DialContext}
}

func open(t testing.TB, s *mytest.Server) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Open(ctx, config(t, s, "app"), []byte(secret))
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
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE v (big bigint unsigned, n decimal(30,20), none text, name varchar(20), bytes varbinary(8), at datetime(6), bits bit(4), e enum('a','b'), doc json, small tinyint, PRIMARY KEY (big))")
		if r := run(t, c, "INSERT INTO v VALUES (18446744073709551615, 0.10000000000000000001, NULL, 'é<b>', 0x00ff27, '2026-12-26 10:00:00.000001', b'101', 'b', '{\"a\": \"é\"}', -1)"); r.Affected != 1 {
			t.Fatalf("%+v", r)
		}
		r := run(t, c, "SELECT * FROM v")
		var got, types []string
		for i, cell := range r.Rows[0] {
			got = append(got, cell.Text)
			types = append(types, r.Columns[i].Type)
		}
		if want := `18446744073709551615|0.10000000000000000001||é<b>|0x00ff27|2026-12-26 10:00:00.000001|0x05|b|{"a": "é"}|-1`; strings.Join(got, "|") != want || !r.Rows[0][2].Null {
			t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
		}
		doc := map[string]string{mytest.MySQL: "json", mytest.MariaDB: "text"}[s.Flavour]
		if want := "bigint unsigned|decimal|text|varchar|varbinary|datetime|bit|enum|" + doc + "|tinyint"; strings.Join(types, "|") != want {
			t.Fatalf("got  %s\nwant %s", strings.Join(types, "|"), want)
		}
		if r.Affected != 1 || r.Truncated || c.InTransaction() || c.ServerVersion() == "" || strings.Contains(c.ServerVersion(), "MariaDB") != (s.Flavour == mytest.MariaDB) {
			t.Fatalf("%+v, version %q", r, c.ServerVersion())
		}
	})
}

func TestReal_OneStatementPerMessage(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		if _, err := c.Execute(context.Background(), "SELECT 1; CREATE TABLE second_statement (a int)", wide); code(err) != "1064" {
			t.Fatalf("err = %v, want 1064", err)
		}
		if r := run(t, c, "SHOW TABLES"); len(r.Rows) != 0 {
			t.Fatal("the second statement ran")
		}
	})
}

func TestReal_LimitsOfAResult(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE d (a int)")
		run(t, c, "INSERT INTO d VALUES (0),(1),(2),(3),(4),(5),(6),(7),(8),(9)")
		// 10^9 rows, had the target not been told to stop.
		r, err := c.Execute(context.Background(), "SELECT x.a, REPEAT('é', 100) FROM d x, d y, d z, d t, d u, d v, d w, d p, d q", Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 51})
		if err != nil || len(r.Rows) != 10 || !r.Truncated || r.Affected != 10 {
			t.Fatalf("%v, %+v", err, r)
		}
		if cell := r.Rows[0][1]; !cell.Cut || cell.Text != strings.Repeat("é", 25) {
			t.Fatalf("a cut cell: %+v", cell)
		}
		if r, err = c.Execute(context.Background(), "SELECT a FROM d", Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 51}); err != nil || len(r.Rows) != 10 || r.Truncated {
			t.Fatalf("a result that fits: %v, %+v", err, r)
		}
		if r, err = c.Execute(context.Background(), "SELECT x.a FROM d x, d y, d z LIMIT 500", Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 51}); err != nil || len(r.Rows) != 10 || !r.Truncated || r.Affected != 500 {
			t.Fatalf("a LIMIT of its own: %v, %+v", err, r)
		}
		r, err = c.Execute(context.Background(), "SELECT REPEAT('x', 1000) FROM d x, d y", Limits{Rows: 1000, Bytes: 10000, CellBytes: 2000})
		if err != nil || len(r.Rows) != 9 || !r.Truncated || r.Affected != 100 {
			t.Fatalf("%v, %d rows, %d affected", err, len(r.Rows), r.Affected)
		}
		if r, err = c.Execute(context.Background(), "SELECT CAST(REPEAT('x', 40) AS BINARY)", Limits{Rows: 1, Bytes: 1000, CellBytes: 20}); err != nil || r.Rows[0][0].Text != "0x"+strings.Repeat("78", 10) || !r.Rows[0][0].Cut {
			t.Fatalf("cut bytes: %v, %+v", err, r)
		}
		// A value over 16 MiB comes in several packets: it is read, and never held.
		s.Admin(t, "SET GLOBAL max_allowed_packet = 67108864")
		big := open(t, s)
		if r, err = big.Execute(context.Background(), "SELECT REPEAT('x', 40000000), 'after'", wide); err != nil || !r.Rows[0][0].Cut || len(r.Rows[0][0].Text) != 64<<10 || r.Rows[0][1].Text != "after" {
			t.Fatalf("a large value: %v", err)
		}
		run(t, big, "SELECT 1")
	})
}

func TestReal_NoFileOfTheProxyIsRead(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE lines_read (a text)")
		file := filepath.Join(t.TempDir(), "canary")
		if err := os.WriteFile(file, []byte("canary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(context.Background(), "LOAD DATA LOCAL INFILE '"+file+"' INTO TABLE lines_read", wide); code(err) == "" || c.Broken() {
			t.Fatalf("err = %v", err)
		}
		if r := run(t, c, "SELECT COUNT(*) FROM lines_read"); r.Rows[0][0].Text != "0" {
			t.Fatal("a file of the proxy was read")
		}
	})
}

func TestReal_Transactions(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE kept (a int PRIMARY KEY)")
		if r := run(t, c, "INSERT INTO kept VALUES (1), (2)"); r.Affected != 2 || !strings.HasPrefix(r.Tag, "Records: 2") {
			t.Fatalf("%+v", r)
		}
		run(t, c, "BEGIN")
		run(t, c, "DELETE FROM kept")
		if _, err := c.Execute(context.Background(), "SELECT nothing", wide); code(err) != "1054" || !c.InTransaction() {
			t.Fatalf("%v, open %t", err, c.InTransaction())
		}
		run(t, c, "ROLLBACK")
		if r := run(t, c, "SELECT COUNT(*) FROM kept"); r.Rows[0][0].Text != "2" || c.InTransaction() {
			t.Fatalf("%s rows", r.Rows[0][0].Text)
		}
		// A deadlock rolls the whole transaction back: the error alone does not say it.
		run(t, c, "BEGIN")
		run(t, c, "UPDATE kept SET a = 101 WHERE a = 1")
		other := open(t, s)
		run(t, other, "BEGIN")
		run(t, other, "INSERT INTO kept VALUES (10), (11), (12)")
		run(t, other, "UPDATE kept SET a = 102 WHERE a = 2")
		waiting := make(chan error, 1)
		go func() {
			_, err := other.Execute(context.Background(), "UPDATE kept SET a = 103 WHERE a = 1", wide)
			waiting <- err
		}()
		time.Sleep(300 * time.Millisecond)
		if _, err := c.Execute(context.Background(), "UPDATE kept SET a = 104 WHERE a = 2", wide); code(err) != "1213" || c.InTransaction() {
			t.Fatalf("a deadlock: %v, open %t", err, c.InTransaction())
		}
		if err := <-waiting; err != nil {
			t.Fatal(err)
		}
	})
}

func TestReal_ProceduresAndWarnings(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		s.Admin(t, "DELIMITER //\nCREATE PROCEDURE db.twice() BEGIN SELECT 1 AS a; SELECT 2 AS b, 3 AS c; END//")
		c := open(t, s)
		if r := run(t, c, "CALL twice()"); len(r.Rows) != 1 || r.Columns[0].Name != "a" || !r.Truncated {
			t.Fatalf("%+v", r)
		}
		if r := run(t, c, "SELECT CAST('x' AS SIGNED) AS z"); len(r.Rows) != 1 || len(r.Notices) != 1 || !strings.HasPrefix(r.Notices[0], "Warning 1292: ") {
			t.Fatalf("%+v", r)
		}
	})
}

const endless = "SELECT COUNT(*) FROM d x, d y, d z, d t, d u, d v, d w, d p, d q, d r WHERE x.a + y.a + z.a + t.a + u.a + v.a + w.a + p.a + q.a + r.a = 200"

func TestReal_AStoppedStatementStopsOnTheTarget(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE d (a int)")
		run(t, c, "INSERT INTO d VALUES (0),(1),(2),(3),(4),(5),(6),(7),(8),(9)")
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		started := time.Now()
		if _, err := c.Execute(ctx, endless, wide); code(err) != Interrupted {
			t.Fatalf("err = %v, want %s", err, Interrupted)
		}
		if took := time.Since(started); took > 3*time.Second {
			t.Fatalf("stopped after %s", took)
		}
		// A request to stop that comes as the statement ends does not fall on what follows.
		for i := range 40 {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i)*50*time.Microsecond)
			_, _ = c.Execute(ctx, "SELECT 1", wide)
			cancel()
			run(t, c, "SELECT 1")
		}
		if n := s.Admin(t, "SELECT COUNT(*) FROM information_schema.processlist WHERE info LIKE 'SELECT COUNT(*) FROM d x%'"); n != "0" {
			t.Fatalf("%s still run", n)
		}
	})
}

func TestReal_AnEndedConnectionIsAnUnknownOutcome(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		time.AfterFunc(300*time.Millisecond, func() { s.Admin(t, "KILL CONNECTION "+c.id) })
		if _, err := c.Execute(context.Background(), "SELECT SLEEP(20)", wide); !errors.Is(err, ErrConnectionLost) && code(err) == "" {
			t.Fatalf("err = %v", err)
		}
		if _, err := c.Execute(context.Background(), "SELECT 1", wide); !errors.Is(err, ErrClosed) || !c.Broken() {
			t.Fatalf("err = %v, broken %t", err, c.Broken())
		}
	})
}

// Under another character set, the target would not run the text that was recorded.
func TestReal_AStatementIsAlwaysReadAsItIsRecorded(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		for _, set := range []string{"SET NAMES latin1", "SET character_set_client = gbk", "SET character_set_client = sjis, character_set_results = latin1", "SET sql_select_limit = 0"} {
			run(t, c, set)
			if r := run(t, c, "SELECT 'é', HEX('é'), @@character_set_client"); len(r.Rows) != 1 || r.Rows[0][0].Text != "é" || r.Rows[0][1].Text != "C3A9" || r.Rows[0][2].Text != "utf8mb4" {
				t.Fatalf("after %s: %+v", set, r)
			}
		}
	})
}

func TestReal_ResetLeavesNothing(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		run(t, c, "CREATE TABLE k (a int)")
		for _, statement := range []string{"SET @x = 1", "SET SESSION sql_mode = 'ANSI_QUOTES'", "PREPARE p FROM 'SELECT 1'", "CREATE TEMPORARY TABLE tmp (a int)", "BEGIN", "INSERT INTO k VALUES (1)"} {
			run(t, c, statement)
		}
		if err := c.Reset(); err != nil || c.InTransaction() {
			t.Fatal(err)
		}
		if r := run(t, c, "SELECT @x, @@sql_mode, DATABASE(), (SELECT COUNT(*) FROM k)"); !r.Rows[0][0].Null || r.Rows[0][1].Text == "ANSI_QUOTES" || r.Rows[0][2].Text != "db" || r.Rows[0][3].Text != "0" {
			t.Fatalf("%+v", r.Rows)
		}
		for _, statement := range []string{"EXECUTE p", "SELECT * FROM tmp"} {
			if _, err := c.Execute(context.Background(), statement, wide); code(err) == "" {
				t.Errorf("%s: %v", statement, err)
			}
		}
	})
}

func TestReal_TheWaysToLogIn(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		native, other := "WITH mysql_native_password BY 'pw'", "WITH sha256_password BY 'pw'"
		if s.Flavour == mytest.MariaDB {
			native, other = "VIA mysql_native_password USING PASSWORD('pw')", "VIA unix_socket"
		}
		s.Admin(t, "DROP USER IF EXISTS native, other; CREATE USER native IDENTIFIED "+native+"; CREATE USER other IDENTIFIED "+other+"; GRANT ALL ON db.* TO native; GRANT ALL ON db.* TO other; FLUSH PRIVILEGES")
		dial := func(user, password string) error {
			c, err := Open(context.Background(), config(t, s, user), []byte(password))
			if err == nil {
				c.Close()
			}
			return err
		}
		// The first login finds no digest in the server's memory, the second does.
		for range 2 {
			if err := dial("app", secret); err != nil {
				t.Fatal(err)
			}
		}
		if err := dial("native", "pw"); err != nil {
			t.Fatal(err)
		}
		for _, user := range []string{"app", "native", "nobody"} {
			// MySQL answers for an account that does not exist as if it had any of its methods.
			if err := dial(user, "wrong"); !errors.Is(err, ErrAuthFailed) && !(user == "nobody" && errors.Is(err, ErrAuthMethod)) {
				t.Errorf("%s: %v, want ErrAuthFailed", user, err)
			}
		}
		if err := dial("other", "pw"); err == nil || s.Flavour == mytest.MySQL && !errors.Is(err, ErrAuthMethod) {
			t.Errorf("another method: %v", err)
		}
	})
}

// The environment and the files of the process change nothing (ADR-0237 §17).
func TestReal_TheEnvironmentIsNotRead(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".my.cnf"), []byte("[client]\nhost=192.0.2.1\nuser=other\nssl=0\ninit-command='SET @from_file=1'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"HOME": home, "MYSQL_HOME": home, "MYSQL_HOST": "192.0.2.1", "MYSQL_TCP_PORT": "1", "MYSQL_PWD": "wrong", "MYSQL_UNIX_PORT": "/nowhere", "USER": "other"} {
			t.Setenv(name, value)
		}
		c := open(t, s)
		r := run(t, c, "SELECT CURRENT_USER(), @from_file")
		if r.Rows[0][0].Text != "app@%" || !r.Rows[0][1].Null {
			t.Fatalf("%+v", r.Rows)
		}
		if r := run(t, c, "SHOW SESSION STATUS LIKE 'Ssl_cipher'"); r.Rows[0][1].Text == "" {
			t.Fatal("not in TLS")
		}
	})
}

// The connection that stops a statement goes where the first one went, whatever the name says by then.
func TestReal_BothConnectionsReachOneServer(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		cfg := config(t, s, "app")
		var asked []string
		cfg.Address, cfg.Dial = "db.example:3306", func(ctx context.Context, network, address string) (net.Conn, error) {
			asked = append(asked, address)
			return (&net.Dialer{}).DialContext(ctx, network, s.Addr)
		}
		c, err := Open(context.Background(), cfg, []byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if want := []string{"db.example:3306", s.Addr}; !slices.Equal(asked, want) {
			t.Fatalf("asked %v, want %v", asked, want)
		}
	})
}

// What a target takes as one statement, and what returns rows: the target says it.
func TestReal_TheTargetSaysWhatReturnsRows(t *testing.T) {
	each(t, func(t *testing.T, s *mytest.Server) {
		c := open(t, s)
		if blocks, err := c.RunsBlocks(); err != nil || blocks != (s.Flavour == mytest.MariaDB) {
			t.Fatalf("blocks %t, %v", blocks, err)
		}
		run(t, c, "CREATE TABLE r (a int)")
		if _, err := c.ExecuteRead(context.Background(), "INSERT INTO r VALUES (1)", wide); !errors.Is(err, ErrNotARead) {
			t.Fatalf("err = %v", err)
		}
		if r, err := c.ExecuteRead(context.Background(), "SELECT COUNT(*) FROM r", wide); err != nil || r.Rows[0][0].Text != "0" {
			t.Fatalf("%+v, %v", r, err)
		}
	})
}
