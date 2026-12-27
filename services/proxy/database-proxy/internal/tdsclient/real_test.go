package tdsclient

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
)

var servers []*mssqltest.Server

func TestMain(m *testing.M) { os.Exit(mssqltest.Main(m, &servers)) }

var wide = Limits{Rows: 100, Bytes: 1 << 20, CellBytes: 4096}

func each(t *testing.T, run func(t *testing.T, s *mssqltest.Server)) { mssqltest.Each(t, servers, run) }

func config(t testing.TB, s *mssqltest.Server, user string) Config {
	t.Helper()
	tls, err := tlspin.ServerConfig(s.Fingerprint, s.Roots, mssqltest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Address: s.Addr, User: user, Database: mssqltest.Database, TLS: tls, Dial: (&net.Dialer{}).DialContext}
}

func open(t testing.TB, s *mssqltest.Server, user string) *Conn {
	t.Helper()
	c, err := Open(context.Background(), config(t, s, user), []byte(mssqltest.Secret))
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
		t.Fatalf("%s: %v", statement, err)
	}
	return r
}

func one(t testing.TB, c *Conn, expression string) Cell {
	t.Helper()
	r := run(t, c, "SELECT "+expression)
	if len(r.Rows) != 1 || len(r.Rows[0]) != 1 {
		t.Fatalf("%s: %+v", expression, r)
	}
	return r.Rows[0][0]
}

func code(err error) string {
	var server *ServerError
	if errors.As(err, &server) {
		return server.Code
	}
	return ""
}

// Every type a column can have, written as SQL Server reads it back.
func TestReal_EveryTypeIsWrittenAsItIsReadBack(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		for _, v := range [][3]string{ // type, what is asked, what is shown
			{"tinyint", "255", "255"}, {"smallint", "-32768", "-32768"}, {"int", "-2147483648", "-2147483648"}, {"bigint", "-9223372036854775808", "-9223372036854775808"},
			{"bit", "1", "1"}, {"bit", "0", "0"},
			{"decimal(38,0)", "-99999999999999999999999999999999999999", "-99999999999999999999999999999999999999"}, {"decimal(38,38)", "0.00000000000000000000000000000000000001", "0.00000000000000000000000000000000000001"},
			{"numeric(5,2)", "-0.05", "-0.05"}, {"decimal(9,3)", "123456.789", "123456.789"}, {"decimal(19,4)", "0", "0.0000"},
			{"money", "-922337203685477.5808", "-922337203685477.5808"}, {"money", "42949672.96", "42949672.9600"}, {"smallmoney", "-0.0001", "-0.0001"},
			{"real", "1.5E10", "1.5e+10"}, {"float", "0.1", "0.1"}, {"float", "-1.7976931348623157E308", "-1.7976931348623157e+308"},
			{"date", "'0001-01-01'", "0001-01-01"}, {"date", "'9999-12-31'", "9999-12-31"}, {"date", "'2024-02-29'", "2024-02-29"},
			{"time(0)", "'23:59:59'", "23:59:59"}, {"time(3)", "'01:02:03.004'", "01:02:03.004"}, {"time(7)", "'23:59:59.9999999'", "23:59:59.9999999"},
			{"datetime", "'1753-01-01T00:00:00.003'", "1753-01-01T00:00:00.003"}, {"datetime", "'9999-12-31T23:59:59.997'", "9999-12-31T23:59:59.997"}, {"datetime", "'2026-12-26T10:11:12.127'", "2026-12-26T10:11:12.127"},
			{"smalldatetime", "'2079-06-06T23:59:00'", "2079-06-06T23:59:00"},
			{"datetime2(0)", "'2026-12-26T10:11:12'", "2026-12-26T10:11:12"}, {"datetime2(7)", "'0001-01-01T00:00:00.0000001'", "0001-01-01T00:00:00.0000001"},
			{"datetimeoffset(7)", "'2026-12-26T01:30:00.1234567+05:30'", "2026-12-26T01:30:00.1234567+05:30"}, {"datetimeoffset(0)", "'2026-12-26T01:30:00-09:00'", "2026-12-26T01:30:00-09:00"},
			{"uniqueidentifier", "'01234567-89AB-CDEF-0123-456789ABCDEF'", "01234567-89AB-CDEF-0123-456789ABCDEF"},
			{"binary(3)", "0x00ff10", "0x00ff10"}, {"varbinary(10)", "0x", "0x"}, {"varbinary(max)", "0xdeadbeef", "0xdeadbeef"}, {"image", "0xdeadbeef", "0xdeadbeef"},
			{"char(3)", "'a'", "a  "}, {"varchar(10)", "'é€'", "é€"}, {"varchar(max)", "'é€'", "é€"}, {"text", "'é€'", "é€"}, {"varchar(10)", "''", ""},
			{"nchar(3)", "N'é'", "é  "}, {"nvarchar(20)", "N'𝄞 é日本'", "𝄞 é日本"}, {"nvarchar(max)", "N'𝄞 é日本'", "𝄞 é日本"}, {"ntext", "N'𝄞 é日本'", "𝄞 é日本"},
			{"xml", "N'<a b=\"é\">日</a>'", `<a b="é">日</a>`},
		} {
			run(t, c, "DROP TABLE IF EXISTS v; CREATE TABLE v (v "+v[0]+" NULL)")
			run(t, c, "INSERT INTO v VALUES ("+v[1]+"), (NULL)")
			r := run(t, c, "SELECT v, NULL AS n FROM v")
			if len(r.Rows) != 2 || r.Rows[0][0].Null || r.Rows[0][0].Text != v[2] || r.Rows[0][0].Cut || !r.Rows[0][1].Null || !r.Rows[1][0].Null {
				t.Errorf("%s %s: %+v", v[0], v[1], r.Rows)
				continue
			}
			if name, _, _ := strings.Cut(v[0], "("); r.Columns[0].Type != name {
				t.Errorf("%s is said to be %s", v[0], r.Columns[0].Type)
			}
			if strings.Contains(v[0], "max") || v[0] == "text" || v[0] == "ntext" || v[0] == "image" || v[0] == "xml" {
				continue
			}
			// Under a language that reads dates another way, what is shown still names the row.
			literal := "N'" + v[2] + "'"
			if strings.HasPrefix(v[2], "0x") {
				literal = v[2]
			}
			run(t, c, "SET LANGUAGE French")
			if r := run(t, c, "SELECT COUNT(*) FROM v WHERE v = "+literal); r.Rows[0][0].Text != "1" && !strings.HasPrefix(v[0], "real") {
				t.Errorf("%s: %s does not name its row", v[0], literal)
			}
			run(t, c, "SET LANGUAGE us_english")
			r = run(t, c, "SELECT CONVERT(sql_variant, v) FROM v WHERE v IS NOT NULL")
			if r.Rows[0][0].Text != v[2] || r.Columns[0].Type != "sql_variant" {
				t.Errorf("%s in a sql_variant: %+v", v[0], r.Rows)
			}
		}
		r := run(t, c, "CREATE TABLE k (id int, r rowversion, h hierarchyid, g geography); INSERT INTO k (id, h, g) VALUES (1, '/1/', geography::Point(1, 2, 4326)); SELECT r, h, g FROM k")
		for i, name := range []string{"timestamp", "hierarchyid", "geography"} {
			if r.Columns[i].Type != name || !strings.HasPrefix(r.Rows[0][i].Text, "0x") {
				t.Errorf("%s: %+v %+v", name, r.Columns[i], r.Rows[0][i])
			}
		}
	})
}

// The code page of a varchar is a table of ours: it is compared with the server's, for each collation
// it has.
func TestReal_EveryCollation(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		r, err := c.Execute(context.Background(), "SELECT MIN(name) FROM fn_helpcollations() WHERE COLLATIONPROPERTY(name, 'CodePage') <> 0 GROUP BY COLLATIONPROPERTY(name, 'LCID'), COLLATIONPROPERTY(name, 'CodePage'), COLLATIONPROPERTY(name, 'Version'), IIF(name LIKE 'SQL[_]%', name, '')", Limits{Rows: 10000, Bytes: 4 << 20, CellBytes: 256})
		if err != nil || r.Truncated || len(r.Rows) < 150 {
			t.Fatalf("%+v %v", r, err)
		}
		var names []string
		for _, row := range r.Rows {
			names = append(names, row[0].Text)
		}
		var statement strings.Builder
		for from := 0; from < len(names); from += 40 {
			statement.Reset()
			part := names[from:min(from+40, len(names))]
			for i, name := range part {
				if i > 0 {
					statement.WriteString(" UNION ALL ")
				}
				// Letters of the page itself: what it cannot write comes back as "?".
				statement.WriteString("SELECT N'" + name + "' COLLATE DATABASE_DEFAULT AS n, CONVERT(sql_variant, CONVERT(varchar(60), N'aéßłőšžџжщђґωάğışאשعپںäāėỏฉคあ漢語说說한' COLLATE " + name + ")) AS a, CONVERT(nvarchar(60), CONVERT(varchar(60), N'aéßłőšžџжщђґωάğışאשعپںäāėỏฉคあ漢語说說한' COLLATE " + name + ")) COLLATE DATABASE_DEFAULT AS b")
			}
			r, err := c.Execute(context.Background(), statement.String(), Limits{Rows: 100, Bytes: 1 << 20, CellBytes: 4096})
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range r.Rows {
				if row[1].Text != row[2].Text {
					t.Errorf("%s: %s, and the server says %s", row[0].Text, row[1].Text, row[2].Text)
				}
			}
		}
		t.Logf("%d collations", len(names))
	})
}

func TestReal_Transactions(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		run(t, c, "BEGIN TRANSACTION")
		if !c.InTransaction() {
			t.Fatal("no transaction")
		}
		if r := run(t, c, "UPDATE t SET a = a + 10; INSERT INTO t VALUES (3)"); r.Affected != 3 || r.Columns != nil {
			t.Fatalf("%+v", r)
		}
		run(t, c, "ROLLBACK")
		if c.InTransaction() || s.Shop(t, "SELECT SUM(a) FROM t") != "3" {
			t.Fatal("it was not undone")
		}
		run(t, c, "BEGIN TRAN; DELETE FROM t WHERE a = 1; SET ROWCOUNT 1; CREATE TABLE #x (a int); USE master")
		if err := c.Reset(); err != nil || c.InTransaction() {
			t.Fatal(err)
		}
		if r := run(t, c, "SELECT DB_NAME(), OBJECT_ID('tempdb..#x'), COUNT(*), @@TRANCOUNT FROM t"); r.Rows[0][0].Text != "shop" || !r.Rows[0][1].Null || r.Rows[0][2].Text != "2" || r.Rows[0][3].Text != "0" {
			t.Fatalf("%+v", r.Rows)
		}
		if r := run(t, c, "SELECT * FROM t"); len(r.Rows) != 2 {
			t.Fatal("a setting outlives the reset")
		}
	})
}

func TestReal_WhatABatchAnswers(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		if !strings.HasPrefix(c.ServerVersion(), "Microsoft SQL Server "+map[string]string{mssqltest.Oldest: "15.", mssqltest.Latest: "17."}[s.Flavour]) {
			t.Error(c.ServerVersion())
		}
		// The first rows are shown; the others are said to exist.
		r := run(t, c, "PRINT N'said é'; UPDATE t SET a = a; SELECT a AS x, 'y' FROM t ORDER BY a; SELECT 3")
		if len(r.Rows) != 2 || r.Rows[1][0].Text != "2" || r.Columns[0].Name != "x" || !r.Truncated || r.Affected != 2 || len(r.Notices) != 1 || r.Notices[0] != "said é" {
			t.Fatalf("%+v", r)
		}
		// An error does not take back what ran before it.
		r, err := c.Execute(context.Background(), "INSERT INTO t VALUES (3);\nSELECT 1/0;\nINSERT INTO t VALUES (4)", wide)
		var server *ServerError
		if !errors.As(err, &server) || server.Code != "8134" || server.Line != 2 || server.Message == "" {
			t.Fatalf("%+v %v", r, err)
		}
		if got := s.Shop(t, "SELECT COUNT(*) FROM t"); got != "4" || c.Broken() {
			t.Fatal(got)
		}
		for statement, want := range map[string]string{"SELEC 1": "2812", "SELECT 1 FROM nowhere": "208", "SELECT": "102", "THROW 50001, 'mine', 1": "50001"} {
			if _, err := c.Execute(context.Background(), statement, wide); code(err) != want {
				t.Errorf("%s: %v", statement, err)
			}
		}
		// A long batch goes in several packets.
		long := "SELECT '" + strings.Repeat("é", 100000) + "'"
		if got := one(t, c, long[7:]); len(got.Text) > wide.CellBytes || !got.Cut {
			t.Fatalf("%d bytes", len(got.Text))
		}
		// The target hangs up, and says why.
		if _, err := c.Execute(context.Background(), "SELECT 1; RAISERROR('x', 16, 1); KILL 1", wide); code(err) == "" || c.Broken() {
			t.Error(err)
		}
	})
}

func TestReal_LongValuesAreCut(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		few := Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 7}
		for expression, want := range map[string]string{
			"REPLICATE(CONVERT(nvarchar(max), N'é'), 1000000)":                        "ééé",
			"REPLICATE(N'𝄞', 100)":                                                    "𝄞",
			"REPLICATE(CONVERT(varchar(max), 'ab'), 1000000)":                         "abababa",
			"REPLICATE('é', 100)":                                                     "ééé",
			"REPLICATE(N'漢' COLLATE Japanese_CI_AS, 100)":                             "漢漢",
			"CONVERT(varchar(100), REPLICATE(N'漢' COLLATE Japanese_CI_AS, 40))":       "漢漢",
			"CONVERT(varbinary(max), REPLICATE(CONVERT(varchar(max), 'a'), 1000000))": "0x616161",
			"CONVERT(sql_variant, REPLICATE('a', 100))":                               "aaaaaaa",
			"CONVERT(xml, N'<abcdefghijk/>')":                                         "<abcdef",
		} {
			r, err := c.Execute(context.Background(), "SELECT "+expression+", 1", few)
			if err != nil {
				t.Fatalf("%s: %v", expression, err)
			}
			if r.Rows[0][0].Text != want || !r.Rows[0][0].Cut || r.Rows[0][1].Text != "1" {
				t.Errorf("%s: %+v", expression, r.Rows[0])
			}
		}
		for _, exact := range []string{"'aaaaaaa'", "N'aaaaaaa'", "CONVERT(nvarchar(max), N'aaaaaaa')", "0x616161"} {
			r, err := c.Execute(context.Background(), "SELECT "+exact, few)
			if err != nil || r.Rows[0][0].Cut {
				t.Errorf("%s: %+v %v", exact, r, err)
			}
		}
	})
}

const endless = "WITH n AS (SELECT 1 AS n UNION ALL SELECT n + 1 FROM n) SELECT n, REPLICATE('x', 1000) FROM n OPTION (MAXRECURSION 0)"

func TestReal_AResultIsBounded(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "reader")
		for name, limits := range map[string]Limits{"rows": {Rows: 5, Bytes: 1 << 20, CellBytes: 10, StopWhenFull: true}, "bytes": {Rows: 1000, Bytes: 100, CellBytes: 10, StopWhenFull: true}} {
			began := time.Now()
			r, err := c.Execute(context.Background(), endless, limits)
			if err != nil || !r.Truncated || len(r.Rows) == 0 || len(r.Rows) > 5 || r.Affected != int64(len(r.Rows)) || time.Since(began) > 5*time.Second {
				t.Fatalf("%s: %+v %v after %s", name, r, err, time.Since(began))
			}
			if got := one(t, c, "42"); got.Text != "42" {
				t.Fatalf("%s: the next batch reads %+v", name, got)
			}
		}
		// As many as there are is not cut.
		if r, err := c.Execute(context.Background(), "SELECT a FROM t", Limits{Rows: 2, Bytes: 1000, CellBytes: 10, StopWhenFull: true}); err != nil || r.Truncated || len(r.Rows) != 2 {
			t.Fatalf("%+v %v", r, err)
		}
		// Of a batch that may write, everything runs.
		w := open(t, s, "app")
		if r, err := w.Execute(context.Background(), "SELECT TOP 5000 1 FROM sys.all_columns; INSERT INTO t VALUES (9)", Limits{Rows: 1, Bytes: 1000, CellBytes: 10}); err != nil || !r.Truncated {
			t.Fatalf("%+v %v", r, err)
		}
		if s.Shop(t, "SELECT COUNT(*) FROM t WHERE a = 9") != "1" {
			t.Error("the end of the batch did not run")
		}
	})
}

func TestReal_AStoppedBatch(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		for _, statement := range []string{"WAITFOR DELAY '00:00:20'", endless, "UPDATE t SET a = 100; WAITFOR DELAY '00:00:20'; DELETE FROM t"} {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			began := time.Now()
			_, err := c.Execute(ctx, statement, wide)
			cancel()
			if !errors.Is(err, ErrCancelled) || time.Since(began) > 4*time.Second || c.Broken() {
				t.Fatalf("%s: %v after %s", statement, err, time.Since(began))
			}
			if got := one(t, c, "42"); got.Text != "42" {
				t.Fatalf("the next batch reads %+v", got)
			}
		}
		if got := s.Shop(t, "SELECT COUNT(*) FROM t WHERE a = 100"); got != "2" {
			t.Errorf("%s: what ran before the stop stays", got)
		}
		// Stopped as the answer comes, whichever is first: the connection still serves.
		for i := range 60 {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i*40)*time.Microsecond)
			_, err := c.Execute(ctx, "SELECT TOP 200 name FROM sys.all_columns", wide)
			cancel()
			if err != nil && !errors.Is(err, ErrCancelled) && !errors.Is(err, ErrStatement) {
				t.Fatal(err)
			}
			if got := one(t, c, "42"); got.Text != "42" {
				t.Fatalf("the next batch reads %+v", got)
			}
		}
	})
}

func TestReal_WhoIsRefused(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		try := func(change func(*Config), secret string) error {
			cfg := config(t, s, "app")
			if change != nil {
				change(&cfg)
			}
			c, err := Open(context.Background(), cfg, []byte(secret))
			if err == nil {
				c.Close()
			}
			return err
		}
		s.Admin(t, "CREATE DATABASE closed\nGO")
		defer s.Admin(t, "DROP DATABASE closed")
		for name, err := range map[string]error{
			"a wrong password":           try(nil, "wrong"),
			"an unknown account":         try(func(c *Config) { c.User = "nobody" }, mssqltest.Secret),
			"an unknown database":        try(func(c *Config) { c.Database = "nowhere" }, mssqltest.Secret),
			"a database it may not open": try(func(c *Config) { c.Database = "closed" }, mssqltest.Secret),
		} {
			if !errors.Is(err, ErrAuthFailed) {
				t.Errorf("%s: %v", name, err)
			}
		}
		tls, err := tlspin.ServerConfig(strings.Repeat("ab", 32), s.Roots, mssqltest.ServerName)
		if err != nil {
			t.Fatal(err)
		}
		if err := try(func(c *Config) { c.TLS = tls }, mssqltest.Secret); !errors.Is(err, ErrTLSVerification) {
			t.Errorf("another certificate: %v", err)
		}
	})
}
