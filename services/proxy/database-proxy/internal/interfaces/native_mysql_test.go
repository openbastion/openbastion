package interfaces

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench/mytest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

var mysqlServers []*mytest.Server

// newMySQLRig is a proxy for native clients of a real server, where the account "app" has a table: a
// read_only one may only read, as the bastion checks when it opens it.
func newMySQLRig(t *testing.T, s *mytest.Server, mode string) *nativeRig {
	t.Helper()
	rights := "SELECT"
	if mode == "read_write" {
		rights = "ALL"
	}
	s.Admin(t, fmt.Sprintf(`DROP DATABASE IF EXISTS db; CREATE DATABASE db CHARACTER SET utf8mb4; DROP USER IF EXISTS app; CREATE USER app IDENTIFIED BY 'app-secret'; GRANT %s ON db.* TO app;
		CREATE TABLE db.t (id INT PRIMARY KEY, name VARCHAR(100)); INSERT INTO db.t VALUES (1, 'canary-of-the-data'), (2, 'café');`, rights))
	p := &nativePlatform{platform: &platform{}, user: "app", mode: mode, other: &proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr,
		TargetUser: "app", TargetDatabase: "db", TLSCertificateSHA256: s.Fingerprint, TargetDomain: mytest.ServerName}}
	return startNativeRig(t, "mysql", &engine.MySQL{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}, p)
}

// mysql runs the server's own client, as a person does.
func (r *nativeRig) mysql(s *mytest.Server, user, ticket, script string, options ...string) string {
	r.t.Helper()
	_, port, _ := net.SplitHostPort(r.addr)
	own := []string{"--host=127.0.0.1", "--port=" + port, "--user=" + user, "--ssl-ca=" + r.authority, "--batch", "--force", "--default-character-set=utf8mb4"}
	if s.Flavour == mytest.MySQL {
		own = append(own, "--ssl-mode=VERIFY_CA")
	}
	cmd := s.Client(append(own, options...)...)
	cmd.Env = append(cmd.Env, "MYSQL_PWD="+ticket)
	cmd.Stdin = strings.NewReader(script)
	timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

// my is a client that says exactly what a test wants it to.
type my struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Reader
	seq  byte // of the last packet, in either direction
}

const (
	myCapabilities = 1<<0 | 1<<2 | 1<<3 | 1<<9 | 1<<11 | 1<<13 | 1<<15 | 1<<17 | 1<<19
	myMethod       = "caching_sha2_password"
)

func myPacket(seq byte, body string) []byte {
	return append([]byte{byte(len(body)), byte(len(body) >> 8), byte(len(body) >> 16), seq}, body...)
}

func myOpening(capabilities uint32) string {
	return string(binary.LittleEndian.AppendUint32(nil, capabilities)) + "\x00\x00\x00\x01\x2d" + strings.Repeat("\x00", 23)
}

func (r *nativeRig) myConnect() *my {
	r.t.Helper()
	conn, err := net.Dial("tcp", r.addr)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	return &my{t: r.t, conn: conn, in: bufio.NewReader(conn), seq: 0xff}
}

// myLogin goes as far as what answers the ticket.
func (r *nativeRig) myLogin(capabilities uint32, user, database, method, ticket string) (*my, string) {
	c := r.myConnect()
	contains(r.t, "the greeting", c.packet(), "openbastion")
	c.write(myPacket(1, myOpening(capabilities)))
	conn := tls.Client(c.conn, &tls.Config{InsecureSkipVerify: true})
	c.conn, c.in = conn, bufio.NewReader(conn)
	login := myOpening(capabilities) + user + "\x00\x04abcd"
	if database != "" {
		login += database + "\x00"
	}
	c.write(myPacket(2, login+method+"\x00"))
	got := c.packet()
	if method != myMethod {
		if !strings.HasPrefix(got, "\xfe"+myMethod+"\x00") || len(got) != len(myMethod)+23 {
			r.t.Fatalf("not asked for another method: %q", got)
		}
		c.write(myPacket(c.seq+1, "abcd"))
		got = c.packet()
	}
	if got != "\x01\x04" {
		r.t.Fatalf("not asked for the ticket: %q", got)
	}
	c.write(myPacket(c.seq+1, ticket+"\x00"))
	return c, c.packet()
}

func (r *nativeRig) myOpen(session string) *my {
	r.t.Helper()
	c, got := r.myLogin(myCapabilities, "app", "db", myMethod, r.ticket(session))
	if got != "\x00\x00\x00\x02\x00\x00\x00" {
		r.t.Fatalf("not open: %q", got)
	}
	return c
}

func (c *my) write(data []byte) {
	c.t.Helper()
	c.seq = data[3]
	if _, err := c.conn.Write(data); err != nil {
		c.t.Fatal(err)
	}
}

// packet reads one, which a client takes in its turn only; 1 is for what ends a connection that waits.
func (c *my) packet() string {
	c.t.Helper()
	var header [4]byte
	if _, err := io.ReadFull(c.in, header[:]); err != nil {
		return "EOF"
	}
	body := make([]byte, int(header[0])|int(header[1])<<8|int(header[2])<<16)
	if _, err := io.ReadFull(c.in, body); err != nil {
		return "EOF"
	}
	if header[3] != c.seq+1 && header[3] != 1 {
		c.t.Errorf("packet %d after %d: %q", header[3], c.seq, body[:min(len(body), 200)])
	}
	c.seq = header[3]
	return string(body)
}

func (c *my) say(kind byte, body string) { c.t.Helper(); c.write(myPacket(0, string(kind)+body)) }

// answer reads a whole one: an error or OK as it is, rows as their packets, then the state of the end.
func (c *my) answer() string {
	first := c.packet()
	if first == "EOF" || first[0] == 0xff || first[0] == 0 {
		return first
	}
	for range int(first[0]) + 1 {
		c.packet()
	}
	var out []string
	for {
		row := c.packet()
		out = append(out, row)
		if row == "EOF" || row[0] == 0xff || row[0] == 0xfe && len(row) < 9 {
			return strings.Join(out, "|")
		}
	}
}

func (c *my) query(text string) string { c.t.Helper(); c.say(3, text); return c.answer() }

// prepare gives the number of a statement, or the error.
func (c *my) prepare(text string) (id, failed string) {
	c.t.Helper()
	c.say(0x16, text)
	first := c.packet()
	if first[0] != 0 {
		return "", first
	}
	for _, count := range []byte{first[7], first[5]} {
		for i := 0; count > 0 && i < int(count)+1; i++ {
			c.packet()
		}
	}
	return first[1:5], ""
}

func (c *my) execute(id, values string) string {
	c.t.Helper()
	c.say(0x17, id+"\x01\x01\x00\x00\x00"+values) // it asks for a cursor
	return c.answer()
}

func eachMySQL(t *testing.T, run func(t *testing.T, s *mytest.Server)) {
	mytest.Each(t, mysqlServers, run)
}

func TestNativeMySQL_TheClientReadsAndNothingItRunsIsUnrecorded(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_only")
		ticket := r.ticket("s1")
		out := r.mysql(s, "app", ticket, "SELECT name FROM t ORDER BY id;\nuse db\nSET @a = 7;\nSELECT @a + 1;\nSELECT 'é' AS e;\nSHOW TABLES;\nSELECT broken;\nstatus\n", "db")
		contains(t, "the client", out, "canary-of-the-data\ncafé", "\n8\n", "\né\n", "Tables_in_db\nt", "ERROR 1054 (42S22)", "openbastion")
		contains(t, "recorded", r.entries(), "SELECT name FROM t ORDER BY id | outcome ok", "USE `db` | outcome ok | SET @a = 7 | outcome ok | SELECT @a + 1 | outcome ok", "SELECT broken | outcome error")
		contains(t, "audited", r.audited(), "opened mysql read_only native")
		if strings.Contains(r.entries(), "canary") || strings.Contains(r.entries()+r.audited(), ticket) {
			t.Fatalf("recorded: %s", r.entries())
		}
		for name, got := range map[string]string{
			"the ticket again": r.mysql(s, "app", ticket, "SELECT 1;"), "the target's secret": r.mysql(s, "app", "app-secret", "SELECT 1;"), "no password": r.mysql(s, "app", "", "SELECT 1;"),
		} {
			if strings.HasPrefix(got, "1") || !strings.Contains(got, "ERROR") {
				t.Errorf("%s: %s", name, got)
			}
		}
		contains(t, "another user", r.mysql(s, "root", r.ticket("s1"), "SELECT 1;"), "another user")
		contains(t, "another database", r.mysql(s, "app", r.ticket("s1"), "SELECT 1;", "mysql"), "another database")
		contains(t, "audited", r.audited(), "identity")
		strict := "--ssl-mode=VERIFY_IDENTITY"
		if s.Flavour == mytest.MariaDB {
			strict = "--ssl-verify-server-cert"
		}
		if got := r.mysql(s, "app", r.ticket("s1"), "SELECT 'let in';", strict); strings.Contains(got, "let in") || !strings.Contains(got, "ERROR 2026") {
			t.Errorf("asked to, the client does not check the name: %s", got) // it is at 127.0.0.1, and the certificate says otherwise
		}
		contains(t, "no database", r.mysql(s, "app", r.ticket("s1"), "SELECT id FROM t LIMIT 1;"), "id\n1")
	})
}

func TestNativeMySQL_ReadOnlyWritesNothing(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_only")
		s.Admin(t, "GRANT INSERT, UPDATE, DELETE, CREATE TEMPORARY TABLES ON db.* TO app") // checked when it opens
		if out := r.mysql(s, "app", r.ticket("s0"), "SELECT 1;"); !strings.Contains(out, "account_too_powerful") {
			t.Fatalf("an account that writes: %s", out)
		}
		s.Admin(t, "REVOKE INSERT, UPDATE, DELETE, CREATE TEMPORARY TABLES ON db.* FROM app")
		change := "SET PASSWORD = 'changed-by-app'"
		if s.Flavour == mytest.MariaDB {
			change = "SET PASSWORD = PASSWORD('changed-by-app')"
		}
		writes := "INSERT INTO db.t VALUES (9, 'x')"
		for i, series := range [][]string{
			{writes}, {"BEGIN", writes, "COMMIT"}, {"COMMIT", writes}, {"SET autocommit = 0", writes, "COMMIT"}, {"SET SESSION TRANSACTION READ WRITE", writes},
			{"SET TRANSACTION READ WRITE", writes}, {"START TRANSACTION READ WRITE", writes, "COMMIT"}, {"SET completion_type = 'CHAIN'", "SET SESSION TRANSACTION READ WRITE", "COMMIT", writes},
			{change}, {"BEGIN NOT ATOMIC COMMIT; " + writes + "; END"}, {"/* SELECT */ BEGIN NOT ATOMIC COMMIT; " + writes + "; END"}, {"SET STATEMENT max_statement_time=9 FOR BEGIN NOT ATOMIC COMMIT; " + writes + "; END"},
			{"BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; " + writes + "; END"},
			{"SET sql_mode = 'ORACLE'", "BEGIN COMMIT; " + writes + "; END"}, {"PREPARE p FROM '" + writes + "'", "EXECUTE p"}, {"EXECUTE IMMEDIATE 'BEGIN NOT ATOMIC COMMIT; " + writes + "; END'"},
			{"CREATE TABLE db.made (a INT)"}, {"SELECT 1; " + writes}, {"LOAD DATA LOCAL INFILE '/etc/hostname' INTO TABLE db.t"}, {"SELECT 1 INTO @a", writes},
		} {
			// Each on a connection of its own, for what a series sets would hide what the next one writes.
			for _, prepared := range []bool{false, true} {
				c := r.myOpenGranted(s, fmt.Sprintf("s%d-%t", i, prepared))
				run := c.query
				if prepared {
					run = c.once
				}
				for at, statement := range series {
					last := run(statement)
					if strings.Contains(last, "command denied") {
						t.Fatalf("%q: the target refuses, which proves nothing of the proxy: %q", series, last)
					}
					if statement != "COMMIT" && at == len(series)-1 && last[0] != 0xff {
						t.Errorf("%q, prepared %t: %q", series, prepared, last)
					}
					if last == "EOF" {
						break
					}
				}
				_ = c.conn.Close()
			}
			if got := s.Admin(t, "SELECT COUNT(*) FROM db.t; SHOW TABLES FROM db"); got != "2\nt" {
				t.Fatalf("%q wrote: %s", series, got)
			}
		}
		if out := r.mysqlSecretStill(s); out != "1" {
			t.Fatalf("the account changed its own password: %s", out)
		}
		c := r.myOpenGranted(s, "s1")
		c.query("SELECT id FROM t")
		if got := s.Admin(t, "SELECT COUNT(*) FROM information_schema.INNODB_TRX"); got != "0" {
			t.Errorf("the transaction of a statement outlives it: %s", got)
		}
		// What it says of its own session holds from one statement to the next.
		contains(t, "a variable", c.query("SET @kept = 'kept'")+c.query("SELECT @kept"), "\x04kept|\xfe\x00\x00\x02\x00")
		contains(t, "a transaction of its own", c.query("BEGIN")+c.query("SELECT id FROM t WHERE id = 1")+c.query("COMMIT"), "\x011|\xfe\x00\x00\x02\x00")
	})
}

// myOpenGranted opens a client, whose account then gets more rights than it may be opened with: the proxy
// alone keeps it from writing.
func (r *nativeRig) myOpenGranted(s *mytest.Server, session string) *my {
	s.Admin(r.t, "GRANT SELECT ON db.* TO app; REVOKE ALL ON db.* FROM app; GRANT SELECT ON db.* TO app")
	c := r.myOpen(session)
	s.Admin(r.t, "GRANT ALL ON db.* TO app; FLUSH PRIVILEGES")
	c.query("USE db") // a connection learns of its rights on a database as it chooses it
	return c
}

// once runs a statement that it prepares.
func (c *my) once(text string) string {
	c.t.Helper()
	id, failed := c.prepare(text)
	if failed != "" {
		return failed
	}
	return c.execute(id, "")
}

// mysqlSecretStill logs in to the target itself with the secret it had.
func (r *nativeRig) mysqlSecretStill(s *mytest.Server) string {
	_, port, _ := net.SplitHostPort(s.Addr)
	cmd := s.Client("--host=127.0.0.1", "--port="+port, "--user=app", "--batch", "--skip-column-names", "--execute=SELECT 1")
	cmd.Env = append(cmd.Env, "MYSQL_PWD=app-secret")
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func TestNativeMySQL_WhatAClientMayDoWithAnAccountThatWrites(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_write")
		out := r.mysql(s, "app", r.ticket("s1"), "BEGIN;\nINSERT INTO t VALUES (3, 'gone');\nROLLBACK;\nBEGIN;\nINSERT INTO t VALUES (4, 'four');\nCOMMIT;\nINSERT IGNORE INTO t VALUES (4, 'again');\nSHOW WARNINGS;\nDELETE FROM t WHERE id = 2;\nSELECT ROW_COUNT() AS gone;\n", "db")
		contains(t, "the client", out, "Duplicate entry '4'", "gone\n1")
		if got := s.Admin(t, "SELECT GROUP_CONCAT(id ORDER BY id) FROM db.t"); got != "1,4" {
			t.Fatalf("%s", got)
		}
		c := r.myOpen("s1")
		contains(t, "ping", c.sayFor(0x0e, ""), "\x00\x00\x00\x02\x00\x00\x00")
		contains(t, "BEGIN", c.query("BEGIN"), "\x00\x00\x00\x03\x00")
		contains(t, "ping in a transaction", c.sayFor(0x0e, ""), "\x00\x00\x00\x03\x00\x00\x00")

		// A prepared statement: a number and a text, with a part of it sent apart, then none.
		id, failed := c.prepare("INSERT INTO t VALUES (?, ?)")
		if failed != "" {
			t.Fatal(failed)
		}
		c.say(0x18, id+"\x01\x00long ")
		c.say(0x18, id+"\x01\x00data")
		contains(t, "execute", c.execute(id, "\x00\x01\x03\x00\xfd\x00\x05\x00\x00\x00"), "\x00\x01\x00\x03\x00")
		contains(t, "reset of a statement", c.sayFor(0x1a, id), "\x00\x00\x00")
		contains(t, "again, other values", c.execute(id, "\x00\x01\x03\x00\xfd\x00\x06\x00\x00\x00\x05short"), "\x00\x01\x00\x03\x00")
		read, _ := c.prepare("SELECT name FROM t WHERE id >= 5 ORDER BY id")
		contains(t, "rows", c.execute(read, ""), "\x09long data", "\x05short")
		c.say(0x19, id)
		before := r.entries()
		contains(t, "a closed one", c.execute(id, ""), "\xff\xdb\x04#HY000")
		if r.entries() != before {
			t.Error("a statement that is closed was recorded again")
		}
		if _, failed := c.prepare("SELECT FROM"); !strings.HasPrefix(failed, "\xff\x28\x04#42000") {
			t.Errorf("a broken one: %q", failed)
		}
		contains(t, "recorded", r.entries(), "INSERT INTO t VALUES (?, ?) | outcome ok | INSERT INTO t VALUES (?, ?) | outcome ok | SELECT name FROM t WHERE id >= 5 ORDER BY id | outcome ok")
		if strings.Contains(r.entries(), "long data") || strings.Contains(r.entries(), "SELECT FROM") {
			t.Errorf("recorded: %s", r.entries())
		}

		// Preparing runs nothing: there would be no record of it.
		s.Admin(t, "SET GLOBAL log_bin_trust_function_creators = 1; USE db;\nDELIMITER //\nCREATE FUNCTION f() RETURNS INT MODIFIES SQL DATA BEGIN INSERT INTO t VALUES (88, 'by a function'); RETURN 1; END//\n")
		for _, text := range []string{"SELECT f()", "SELECT * FROM t WHERE id = f()", "DO f()", "DELETE FROM t", "SELECT 1 LIMIT 1"} {
			c.prepare(text)
		}
		if got := c.query("SELECT COUNT(*) FROM t"); !strings.HasPrefix(got, "\x014|") {
			t.Errorf("preparing ran something: %q", got)
		}

		// A connection that is lent again: what was not committed is gone, and the record says so.
		contains(t, "reset", c.sayFor(0x1f, ""), "\x00\x00\x00\x02\x00\x00\x00")
		contains(t, "recorded", r.entries(), "SELECT COUNT(*) FROM t | outcome ok | ROLLBACK | outcome ok")
		contains(t, "a statement of before", c.execute(read, ""), "\xff\xdb\x04#HY000")
		if got := s.Admin(t, "SELECT COUNT(*) FROM db.t"); got != "2" {
			t.Errorf("what was not committed is there: %s", got)
		}
		c.query("SET autocommit = 0")
		contains(t, "ping, when nothing is committed alone", c.sayFor(0x0e, ""), "\x00\x00\x00\x00\x00\x00\x00")
		c.query("SET autocommit = 1")
		contains(t, "a database by a command", c.sayFor(0x02, "db"), "\x00\x00\x00\x02\x00")
		c.sayFor(0x02, "d`b")
		contains(t, "recorded", r.entries(), "USE `db` | outcome ok | USE `d``b` | outcome error")
		contains(t, "one statement in a message", c.sayFor(0x1b, "\x01\x00"), "\xfe\x00\x00\x02\x00")
		for name, got := range map[string]string{"several statements": c.sayFor(0x1b, "\x00\x00"), "another account": c.sayFor(0x11, "root\x00\x00db\x00"), "its fields": c.sayFor(0x04, "t\x00"),
			"a kill": c.sayFor(0x0c, "\x01\x00\x00\x00"), "a copy of its log": c.sayFor(0x12, "\x00\x00\x00\x00"), "its shutdown": c.sayFor(0x08, "")} {
			if !strings.HasPrefix(got, "\xff\x17\x04#08S01") {
				t.Errorf("%s: %q", name, got)
			}
		}
		contains(t, "two statements", c.query("SELECT 1; SELECT 2"), "\xff\x28\x04#42000")
		contains(t, "a file of the client", c.query("LOAD DATA LOCAL INFILE '/etc/hostname' INTO TABLE t"), "\xff")
		contains(t, "nothing", c.query(" \n"), "\xff\x29\x04#42000Query was empty")

		// It counts the rows an UPDATE found, when a driver wants it to.
		contains(t, "changed", c.query("UPDATE t SET id = id"), "\x00\x00\x00")
		found, got := r.myLogin(myCapabilities|1<<1, "app", "db", "mysql_native_password", r.ticket("s1"))
		contains(t, "another method", got, "\x00\x00\x00\x02\x00\x00\x00")
		contains(t, "found", found.query("UPDATE t SET id = id"), "\x00\x02\x00")
		c.say(1, "")
		if got := c.packet(); got != "EOF" {
			t.Errorf("after it left: %q", got)
		}
		found.query("BEGIN")
		found.query("KILL CONNECTION_ID()")
		contains(t, "a target that closed", found.packet(), "the database closed it")
	})
}

func (c *my) sayFor(kind byte, body string) string {
	c.t.Helper()
	c.say(kind, body)
	return c.packet()
}

// Under GBK, the two last bytes of what follows are one character, and the quote that UTF-8 closes there
// stays open.
func TestNativeMySQL_WhatRunsIsWhatWasRecorded(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_write")
		c := r.myOpen("s1")
		tricky := "SELECT 'é\\', 'read as written', ' -- \\''"
		want := c.query(tricky)
		for _, set := range []string{"SET NAMES gbk", "SET NAMES big5", "SET character_set_client = sjis"} {
			c.query(set)
			c.query("SET character_set_results = utf8mb4")
			if got := c.query(tricky); got != want {
				t.Errorf("after %s: %q, and before %q", set, got, want)
			}
		}
		c.query("SET NAMES utf8mb4")
		id, _ := c.prepare("SELECT 'é\\', id FROM t WHERE id = 1 -- \\''")
		before := c.execute(id, "")
		c.query("SET NAMES gbk")
		c.query("SET character_set_results = utf8mb4")
		s.Admin(t, "ALTER TABLE db.t ADD COLUMN more INT") // the target reads the statement again
		if got := c.execute(id, ""); got != before {
			t.Errorf("read again: %q, and before %q", got, before)
		}
		contains(t, "what is not UTF-8", c.query("SELECT '\xe9'"), "\xff\x14\x05#HY000")
		if s.Received(t, "SELECT '\xe9'") || strings.Contains(r.entries(), "\xe9'") {
			t.Error("a text that cannot be recorded was sent")
		}
		// A client that speaks Latin 1 is answered in it.
		conn, got := r.myLatin("s1")
		contains(t, "latin1", got+conn.query("SELECT name FROM t WHERE id = 2"), "\x04caf\xe9")
		contains(t, "latin1, on a connection lent again", conn.sayFor(0x1f, "")+conn.query("SELECT name FROM t WHERE id = 2"), "\x04caf\xe9")
	})
}

func (r *nativeRig) myLatin(session string) (*my, string) {
	c := r.myConnect()
	c.packet()
	opening := strings.Replace(myOpening(myCapabilities), "\x01\x2d", "\x01\x08", 1)
	c.write(myPacket(1, opening))
	conn := tls.Client(c.conn, &tls.Config{InsecureSkipVerify: true})
	c.conn, c.in = conn, bufio.NewReader(conn)
	c.write(myPacket(2, opening+"app\x00\x00db\x00"+myMethod+"\x00"))
	c.packet()
	c.write(myPacket(4, r.ticket(session)+"\x00"))
	return c, c.packet()
}

func TestNativeMySQL_NothingButATicketInTLSOpens(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_only")
		ticket := r.ticket("s1")
		clear := r.myConnect()
		greeting := clear.packet()
		clear.write(myPacket(1, myOpening(myCapabilities&^uint32(1<<11))+"app\x00\x04abcddb\x00"+myMethod+"\x00"))
		contains(t, "in clear", clear.packet()+clear.packet(), "TLS is required", "EOF")
		if capabilities := uint32(binary.LittleEndian.Uint16([]byte(greeting[strings.IndexByte(greeting, 0)+14:]))); capabilities&(1<<7) != 0 {
			t.Error("files of the client are asked for")
		}
		if _, got := r.myLogin(myCapabilities, "app", "db", myMethod, ticket); got[0] != 0 {
			t.Errorf("the ticket was looked at: %q", got)
		}
		_, got := r.myLogin(myCapabilities, "app", "db", myMethod, ticket)
		contains(t, "a ticket that was used", got, "\xff\x15\x04#28000", "already used")

		for name, raw := range map[string][]byte{
			"a login that is cut": myPacket(2, "abc"), "one without a user": myPacket(2, myOpening(myCapabilities)+"app"), "a long one": {0, 0, 1, 2}, "an old one": myPacket(2, myOpening(myCapabilities&^uint32(1<<9))+"app\x00\x00"),
			"a length that lies": myPacket(2, myOpening(myCapabilities)+"app\x00\xffab"), "out of its turn": myPacket(7, myOpening(myCapabilities)+"app\x00\x00db\x00"+myMethod+"\x00"),
		} {
			c := r.myConnect()
			c.packet()
			c.write(myPacket(1, myOpening(myCapabilities)))
			conn := tls.Client(c.conn, &tls.Config{InsecureSkipVerify: true})
			c.conn, c.in = conn, bufio.NewReader(conn)
			c.write(raw)
			c.seq = 2 // the server counts what it heard, not what the packet says
			if got := c.packet(); !strings.HasPrefix(got, "\xff\x13\x04") || c.packet() != "EOF" {
				t.Errorf("%s: %q", name, got)
			}
		}
		token, err := r.pending.Register(domain.PendingSession{SessionID: "s2", ActorID: "alice", Protocol: "redis", Native: true, ScopeToken: []byte("scope"), ExpiresAt: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		_, got = r.myLogin(myCapabilities, "app", "db", myMethod, token)
		contains(t, "another engine's ticket", got, "\xff\x15\x04#28000")
		r.p.other.TLSCertificateSHA256 = strings.Repeat("ab", 32)
		_, got = r.myLogin(myCapabilities, "app", "db", myMethod, r.ticket("s3"))
		contains(t, "another certificate", got, "pin_mismatch")
	})
}

func TestNativeMySQL_WithoutARecorderNothingRunsAndNothingIsShown(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_write")
		c, other := r.myOpen("s1"), r.myOpen("s1")
		id, _ := c.prepare("INSERT INTO t VALUES (77, 'must-not-reach')")
		r.p.set(true)
		contains(t, "without a recorder", c.execute(id, ""), "can no longer be recorded")
		contains(t, "the other connection of the session", other.packet(), "can no longer be recorded")
		if s.Admin(t, "SELECT COUNT(*) FROM db.t WHERE id = 77") != "0" {
			t.Fatal("a statement nobody recorded reached the target")
		}
		r.p.set(false)
		c = r.myOpen("s2")
		c.say(3, "SELECT name, SLEEP(1) FROM t WHERE id = 1")
		waitFor(t, "the statement to be recorded", func() bool { return strings.HasSuffix(r.entries(), "WHERE id = 1") })
		r.p.set(true)
		if got := c.packet(); strings.Contains(got, "canary") || !strings.Contains(got, "can no longer be recorded") {
			t.Fatalf("%q", got)
		}
	})
}

func TestNativeMySQL_TheEndOfTheSessionOrOfTheClientStopsWhatRuns(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_write")
		running := func() bool {
			return s.Admin(t, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER = 'app' AND INFO LIKE '%SLEEP(20)%'") != "0"
		}
		c := r.myOpen("s1")
		c.say(3, "SELECT SLEEP(20), 'revoked'")
		waitFor(t, "the statement to run", running)
		started, rec := time.Now(), httptest.NewRecorder()
		r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"s1","ttl_seconds":300}`)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections_cut":1`) || time.Since(started) > 2*time.Second {
			t.Fatalf("%d %s after %s", rec.Code, rec.Body, time.Since(started))
		}
		waitFor(t, "it to stop", func() bool { return !running() })
		left := r.myOpen("s2")
		left.say(3, "SELECT SLEEP(20), 'left'")
		waitFor(t, "the statement to run", running)
		_ = left.conn.Close()
		waitFor(t, "it to stop", func() bool { return !running() })
		waitFor(t, "the connections to close", func() bool {
			return s.Admin(t, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER = 'app'") == "0"
		})
	})
}

func TestNativeMySQL_ItsBounds(t *testing.T) {
	eachMySQL(t, func(t *testing.T, s *mytest.Server) {
		r := newMySQLRig(t, s, "read_write")
		c := r.myOpen("s1")
		c.query("CREATE TABLE large (id INT AUTO_INCREMENT PRIMARY KEY, a LONGTEXT)")
		c.query("INSERT INTO large (a) VALUES (REPEAT('a', 1000000))")
		for range 5 {
			c.query("INSERT INTO large (a) SELECT a FROM large LIMIT 8")
		}
		contains(t, "a large result", c.query("SELECT a FROM large"), "larger than what the bastion returns")
		started := time.Now()
		contains(t, "one that goes on", c.query("(SELECT a, 0 FROM large LIMIT 20) UNION ALL (SELECT 'end', SLEEP(20))"), "larger than what the bastion returns")
		if entries := r.entries(); time.Since(started) > 10*time.Second || !strings.HasSuffix(entries, "outcome cancelled") {
			t.Errorf("it was not stopped, after %s", time.Since(started))
		}
		if s.Flavour == mytest.MySQL { // the other makes none, by default
			contains(t, "a value that is large alone", c.query("SELECT REPEAT('a', 17000000)"), "larger than what the bastion returns")
		}
		if got := c.query("SELECT a FROM large LIMIT 5"); len(got) < 5000000 {
			t.Errorf("a result within the bounds: %d bytes", len(got))
		}
		contains(t, "it goes on", c.query("SELECT 'still here'"), "still here")
		before := r.entries()
		contains(t, "a long statement", c.query("SELECT '"+strings.Repeat("a", 256<<10)+"', 'too-long'"), "longer than what the bastion records")
		_, failed := c.prepare("SELECT '" + strings.Repeat("a", 256<<10) + "', 'too-long'")
		contains(t, "a long one, prepared", failed, "longer than what the bastion records")
		if r.entries() != before || s.Received(t, "too-long") {
			t.Error("a statement that cannot be recorded was sent")
		}
		long := strings.Repeat("a", 200<<10)
		var first string
		for i := range 25 {
			var id string
			if id, failed = c.prepare("SELECT '" + long + "'"); failed != "" && i < 19 {
				t.Fatalf("statement %d: %s", i, failed)
			}
			if i == 0 {
				first = id
			}
		}
		contains(t, "statements without end", failed, "\xff\xb5\x05#42000")
		c.say(0x19, first)
		if _, failed = c.prepare("SELECT '" + long + "'"); failed != "" {
			t.Errorf("one was closed, and there is no room for another: %q", failed)
		}
		c.sayFor(0x1f, "") // a connection lent again has none left
		for i := range 19 {
			if _, failed = c.prepare("SELECT '" + long + "'"); failed != "" {
				t.Fatalf("a connection lent again, statement %d: %s", i, failed)
			}
		}
		c.sayFor(0x1f, "")
		for i := range 1001 {
			if _, failed = c.prepare("SELECT 1"); failed != "" && i < 1000 {
				t.Fatalf("small statement %d: %s", i, failed)
			}
		}
		contains(t, "small statements without end", failed, "\xff\xb5\x05#42000")
		c.sayFor(0x1f, "")
		if _, failed = c.prepare("SELECT 1"); failed != "" {
			t.Errorf("a connection lent again: %q", failed)
		}
		r.settings.MemoryWait = 50 * time.Millisecond
		release, err := r.memory.Acquire(context.Background(), 60<<20)
		if err != nil {
			t.Fatal(err)
		}
		before = r.entries()
		contains(t, "no memory", c.query("SELECT 'without memory'"), "no memory left")
		if r.entries() != before {
			t.Error("a statement that did not run was recorded")
		}
		release()
		contains(t, "it goes on", c.query("SELECT 'still here'"), "still here")
		for range domain.MaxSessionStatements {
			r.budgets.Spend("s1", 0)
		}
		contains(t, "too many", c.query("SELECT 1"), "as many commands as it may")
		c.write([]byte{0x80, 0x84, 0x1e, 0})
		if got := c.packet(); !strings.Contains(got, "malformed") || c.packet() != "EOF" {
			t.Errorf("a command without bound: %q", got)
		}
		for name, raw := range map[string][]byte{"out of its turn": myPacket(1, "\x0e"), "an empty one": {0, 0, 0, 0}, "an execution that is cut": myPacket(0, "\x17\x01\x00"), "one without its flags": myPacket(0, "\x17\x01\x00\x00\x00")} {
			c := r.myOpen("s4")
			c.write(raw)
			if got := c.packet(); !strings.Contains(got, "malformed") {
				t.Errorf("%s: %q", name, got)
			}
		}

		r.settings.MaxTimeout = 300 * time.Millisecond
		slow := r.myOpen("s3")
		contains(t, "a statement that lasts", slow.query("UPDATE t SET name = 'late' WHERE SLEEP(5) = 0"), "\xff\x25\x05#70100")
		contains(t, "recorded", r.entries(), "WHERE SLEEP(5) = 0 | outcome cancelled")
		contains(t, "it goes on", slow.query("SELECT 'still here'"), "still here")
		r.settings.MaxTimeout = time.Minute
		r.settings.IdleTransaction = 300 * time.Millisecond
		for _, opening := range []string{"BEGIN", "SET autocommit = 0"} {
			idle := r.myOpen("s2")
			idle.query(opening)
			idle.query("INSERT INTO t VALUES (50, 'left')")
			idle.query("SELECT broken")
			contains(t, "a transaction left open", idle.packet(), "left open too long")
		}
		contains(t, "recorded", r.entries(), "SELECT broken | outcome error | ROLLBACK | outcome ok")
	})
}
