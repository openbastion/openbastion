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
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
)

var sqlServers []*mssqltest.Server

func eachSQLServer(t *testing.T, run func(t *testing.T, s *mssqltest.Server)) {
	mssqltest.Each(t, sqlServers, run)
}

// newSQLServerRig is a proxy for native clients of a real server: "reader" in read_only, "app" otherwise.
func newSQLServerRig(t *testing.T, s *mssqltest.Server, mode string, change ...func(*NativeServer)) *nativeRig {
	t.Helper()
	user := map[string]string{engine.ReadOnly: "reader", engine.ReadWrite: "app"}[mode]
	s.Shop(t, "CREATE TABLE people (name nvarchar(40))\nINSERT INTO people VALUES (N'canary-of-the-data'), (N'café')")
	p := &nativePlatform{platform: &platform{}, user: user, mode: mode, other: &proxycore.Fetched{Type: "password", Material: []byte(mssqltest.Secret), TargetHost: s.Addr,
		TargetUser: user, TargetDatabase: mssqltest.Database, TLSCertificateSHA256: s.Fingerprint, TargetDomain: mssqltest.ServerName}}
	var mu sync.Mutex
	var last net.Conn
	r := startNativeRig(t, "sqlserver", &engine.SQLServer{Roots: s.Roots, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, address)
		mu.Lock()
		defer mu.Unlock()
		last = c
		return c, err
	}}, p, change...)
	r.hangUp = func() {
		mu.Lock()
		defer mu.Unlock()
		_ = last.Close()
	}
	return r
}

// sqlcmd runs the client of Microsoft, as a person does.
func (r *nativeRig) sqlcmd(s *mssqltest.Server, user, ticket, script string, options ...string) string {
	r.t.Helper()
	return r.sqlcmdAt(s, mssqltest.ServerName, user, ticket, script, options...)
}

func (r *nativeRig) sqlcmdAt(s *mssqltest.Server, host, user, ticket, script string, options ...string) string {
	r.t.Helper()
	_, port, _ := net.SplitHostPort(r.addr)
	cmd := s.Client(r.t, r.authority, append([]string{"-S", "tcp:" + host + "," + port, "-U", user, "-W", "-h", "-1", "-s", "|", "-f", "65001", "-l", "10"}, options...)...)
	cmd.Env = append(os.Environ(), "SQLCMDPASSWORD="+ticket)
	cmd.Stdin = strings.NewReader(script)
	timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// ms is a client that says exactly what a test wants it to.
type ms struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Reader
}

func msPacket(kind, status byte, body []byte) []byte {
	b := []byte{kind, status, 0, 0, 0, 0, 1, 0}
	binary.BigEndian.PutUint16(b[2:], uint16(8+len(body)))
	return append(b, body...)
}

func msText(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func msPrelogin(encryption byte) []byte {
	return msPacket(18, 1, []byte{0, 0, 11, 0, 6, 1, 0, 17, 0, 1, 255, 18, 0, 0, 0, 0, 0, encryption})
}

// msDial is a client before its login, in TLS.
func (r *nativeRig) msDial() *ms {
	r.t.Helper()
	raw, err := net.Dial("tcp", r.addr)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = raw.Close() })
	_ = raw.SetDeadline(time.Now().Add(40 * time.Second))
	c := &ms{t: r.t, conn: raw, in: bufio.NewReader(raw)}
	c.write(msPrelogin(1))
	c.message()
	through := &tdsclient.Tunnel{Conn: raw}
	conn := tls.Client(through, &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12})
	if err := conn.Handshake(); err != nil {
		r.t.Fatal(err)
	}
	through.Open()
	c.conn, c.in = conn, bufio.NewReader(conn)
	return c
}

// msLogin is a login of a user, whose fields are changed as a test wants them.
func msLogin(user, ticket, database string, change func(b []byte) []byte) []byte {
	b := make([]byte, 94)
	le := binary.LittleEndian
	le.PutUint32(b[4:], 0x74000004)
	b[24], b[25] = 0xe0, 2
	secret := msText(ticket)
	for i, c := range secret {
		secret[i] = (c<<4 | c>>4) ^ 0xa5
	}
	for at, field := range map[int][]byte{36: nil, 40: msText(user), 44: secret, 68: msText(database)} {
		le.PutUint16(b[at:], uint16(len(b)))
		le.PutUint16(b[at+2:], uint16(len(field)/2))
		b = append(b, field...)
	}
	if change != nil {
		b = change(b)
	}
	le.PutUint32(b, uint32(len(b)))
	return b
}

func (r *nativeRig) msTry(user, ticket, database string, change func(b []byte) []byte) (*ms, string) {
	r.t.Helper()
	c := r.msDial()
	c.write(msPacket(16, 1, msLogin(user, ticket, database, change)))
	return c, c.message()
}

func (r *nativeRig) msOpen(session string) *ms {
	r.t.Helper()
	c, got := r.msTry(r.p.user, r.ticket(session), "shop", nil)
	if !strings.Contains(got, "\xad") || !strings.Contains(got, "Microsoft SQL Server") || strings.Count(got, "\x044096") != 2 {
		r.t.Fatalf("not let in: %q", got)
	}
	return c
}

func (c *ms) write(data []byte) {
	c.t.Helper()
	if _, err := c.conn.Write(data); err != nil {
		c.t.Fatal(err)
	}
}

// message is the next one, without its zeros: its texts are then easy to look for.
func (c *ms) message() string {
	c.t.Helper()
	var all []byte
	for {
		header := make([]byte, 8)
		if _, err := io.ReadFull(c.in, header); err != nil {
			return "EOF"
		}
		body := make([]byte, int(binary.BigEndian.Uint16(header[2:]))-8)
		if _, err := io.ReadFull(c.in, body); err != nil {
			return "EOF"
		}
		if all = append(all, body...); header[1]&1 != 0 {
			return strings.ReplaceAll(string(all), "\x00", "")
		}
	}
}

// headers name a transaction that nobody has: the proxy does not look at it.
var msHeaders = []byte{22, 0, 0, 0, 18, 0, 0, 0, 2, 0, 9, 9, 9, 9, 9, 9, 9, 9, 1, 0, 0, 0}

func (c *ms) say(kind, status byte, body []byte) {
	c.t.Helper()
	body = append(append([]byte(nil), msHeaders...), body...)
	for ; len(body) > 4000; body = body[4000:] {
		c.write(msPacket(kind, status, body[:4000]))
		status = 0
	}
	c.write(msPacket(kind, status|1, body))
}

func (c *ms) batch(text string) string { c.t.Helper(); c.say(1, 0, msText(text)); return c.message() }

func (c *ms) call(calls ...[]byte) string {
	c.t.Helper()
	var body []byte
	for i, call := range calls {
		if i > 0 {
			body = append(body, 0xff)
		}
		body = append(body, call...)
	}
	c.say(3, 0, body)
	return c.message()
}

// one call of a procedure of the protocol, by its number, or of any by its name.
func msCall(procedure any, parameters ...[]byte) []byte {
	var b []byte
	switch p := procedure.(type) {
	case int:
		b = []byte{0xff, 0xff, byte(p), 0}
	case string:
		b = append(binary.LittleEndian.AppendUint16(nil, uint16(len(msText(p))/2)), msText(p)...)
	}
	b = append(b, 0, 0)
	for _, p := range parameters {
		b = append(b, p...)
	}
	return b
}

func msNamed(name string, status byte, rest ...byte) []byte {
	return append(append(append([]byte{byte(len(name))}, msText(name)...), status), rest...)
}

func msString(name, s string) []byte {
	p := msText(s)
	if len(p) > 8000 {
		b := msNamed(name, 0, 0xe7, 0xff, 0xff, 9, 4, 0xd0, 0, 0x34)
		b = binary.LittleEndian.AppendUint64(b, uint64(len(p)))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(p)))
		return append(append(b, p...), 0, 0, 0, 0)
	}
	b := msNamed(name, 0, 0xe7, 0x40, 0x1f, 9, 4, 0xd0, 0, 0x34)
	return append(binary.LittleEndian.AppendUint16(b, uint16(len(p))), p...)
}

func msInt(name string, n uint32) []byte {
	return binary.LittleEndian.AppendUint32(msNamed(name, 0, 0x26, 4, 4), n)
}

func msOut(name string) []byte { return msNamed(name, 1, 0x26, 4, 0) }

const (
	msExecuteSQL = 10
	msPrepare    = 11
	msExecute    = 12
	msPrepExec   = 13
	msUnprepare  = 15
)

// msStop is a request to stop.
var msStop = msPacket(6, 1, nil)

func TestNativeSQLServer_TheClientReadsAndNothingItRunsIsUnrecorded(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_only")
		ticket := r.ticket("s1")
		out := r.sqlcmd(s, "reader", ticket, "SELECT name FROM people ORDER BY name DESC\nGO\nUSE master\nGO\nSELECT DB_NAME(), N'é'\nGO\nSELECT broken\nGO\n", "-N", "-d", "shop")
		contains(t, "the client", out, "canary-of-the-data\ncafé", "Changed database context to 'master'", "master|é", "Msg 207, Level 16")
		contains(t, "recorded", r.entries(), "SELECT name FROM people ORDER BY name DESC\n | outcome ok", "USE master\n | outcome ok", "SELECT broken\n | outcome error")
		contains(t, "audited", r.audited(), "opened sqlserver read_only native")
		if strings.Contains(r.entries(), "canary") || strings.Contains(r.entries()+r.audited(), ticket) {
			t.Fatalf("recorded: %s", r.entries())
		}
		for name, got := range map[string]string{
			"the ticket again": r.sqlcmd(s, "reader", ticket, "SELECT 'let in'\nGO\n"), "the target's secret": r.sqlcmd(s, "reader", mssqltest.Secret, "SELECT 'let in'\nGO\n"),
		} {
			contains(t, name, got, "already used")
		}
		contains(t, "another user", r.sqlcmd(s, "sa", r.ticket("s1"), "SELECT 1\nGO\n"), "another user")
		contains(t, "another database", r.sqlcmd(s, "reader", r.ticket("s1"), "SELECT 1\nGO\n", "-d", "master"), "another database")
		contains(t, "audited", r.audited(), "identity")
		if got := r.sqlcmdAt(s, "127.0.0.1", "reader", r.ticket("s1"), "SELECT 'let in'\nGO\n"); strings.Contains(got, "let in") || !strings.Contains(got, "certificate") {
			t.Errorf("the client does not check the name: %s", got)
		}
		// TDS 8.0: TLS before anything else.
		contains(t, "strict", r.sqlcmd(s, "reader", r.ticket("s1"), "SELECT N'strict'\nGO\n", "-Ns"), "strict\n")
	})
}

func TestNativeSQLServer_ReadOnlyKeepsNothingButItsSettings(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_only")
		s.Shop(t, "GRANT INSERT ON t TO reader")
		if _, got := r.msTry("reader", r.ticket("s1"), "shop", nil); !strings.Contains(got, "account_too_powerful") {
			t.Fatalf("an account that writes: %q", got)
		}
		s.Shop(t, "REVOKE INSERT ON t TO reader")
		c := r.msOpen("s1")
		open := func() string {
			return s.Admin(t, "SELECT COUNT(*) FROM sys.dm_tran_session_transactions x JOIN sys.dm_exec_sessions s ON s.session_id = x.session_id WHERE s.login_name = 'reader'")
		}
		const holds = "SELECT a FROM t WITH (TABLOCKX, HOLDLOCK)"
		for _, series := range [][]string{
			{"BEGIN TRANSACTION; " + holds}, {"BEGIN TRANSACTION; " + holds + "; SET NOEXEC ON", "SET NOEXEC OFF"}, {"SET IMPLICIT_TRANSACTIONS ON", holds, "SET IMPLICIT_TRANSACTIONS OFF"},
			{"BEGIN TRAN", holds}, {"BEGIN TRANSACTION; " + holds + "; SELECT 1/0", "SET PARSEONLY ON", holds, "SET PARSEONLY OFF"},
		} {
			for _, statement := range series {
				if got := c.batch(statement); strings.Contains(got, "\xe3\x0b\x08") != (statement == "BEGIN TRAN") {
					t.Errorf("%s: what the client is told of its transaction: %q", statement, got)
				}
				if got := open(); got != "0" {
					t.Errorf("%s: a transaction outlives it", statement)
				}
			}
			s.Shop(t, "SET LOCK_TIMEOUT 1000; UPDATE t SET a = a")
		}
		contains(t, "settings", c.batch("SET LANGUAGE French")+c.batch("SELECT a INTO #kept FROM t")+c.batch("SELECT @@LANGUAGE, COUNT(*) FROM #kept"), "\xd1\x10Fran\xe7ais\x04\x02")
		// What a driver does of its own accord is answered, and nothing of it is sent nor recorded.
		before := r.entries()
		contains(t, "a commit", c.batch("COMMIT TRAN"), "\xe3\x0b\x09\x08")
		contains(t, "a rollback", c.batch(" rollback transaction ; "), "\xe3\x0b\x0a\x08")
		for name, body := range map[string][]byte{"begins": {5, 0, 2, 0}, "commits": {7, 0, 0, 0}, "rolls back, and begins again": {8, 0, 0, 1, 2, 0}} {
			c.say(14, 0, body)
			if got := c.message(); !strings.HasPrefix(got, "\xe3\x0b") || strings.Contains(got, "\xaa") {
				t.Errorf("%s: %q", name, got)
			}
		}
		if r.entries() != before || open() != "0" {
			t.Errorf("recorded: %s", strings.TrimPrefix(r.entries(), before))
		}
		contains(t, "it goes on", c.batch("SELECT 'still here'"), "still here")
	})
}

func TestNativeSQLServer_WhatAClientMayDoWithAnAccountThatWrites(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		out := r.sqlcmd(s, "app", r.ticket("s1"), "BEGIN TRANSACTION\nINSERT INTO t VALUES (3)\nGO\nROLLBACK\nGO\nBEGIN TRANSACTION\nGO\nINSERT INTO t VALUES (4)\nGO\nCOMMIT\nGO\nDELETE FROM t WHERE a = 2\nGO\n")
		contains(t, "the client", out, "(1 rows affected)")
		count := func() string { return s.Shop(t, "SELECT STRING_AGG(a, ',') WITHIN GROUP (ORDER BY a) FROM t") }
		if got := count(); got != "1,4" {
			t.Fatal(got)
		}
		c := r.msOpen("s1")
		c.say(14, 0, []byte{5, 0, 4, 4, 'm', 0, ']', 0})
		contains(t, "a transaction", c.message(), "\xe3\x0b\x08\x08")
		c.batch("INSERT INTO t VALUES (5)")
		c.say(14, 0, append([]byte{9, 0, 2}, msText("p")...))
		c.message()
		c.batch("INSERT INTO t VALUES (6)")
		c.say(14, 0, append(append([]byte{8, 0, 2}, msText("p")...), 0))
		c.message()
		contains(t, "it is still open", c.batch("SELECT CONCAT('open ', @@TRANCOUNT)"), "open 1")
		c.say(14, 0, []byte{7, 0, 0, 0})
		contains(t, "its end", c.message(), "\xe3\x0b\x09")
		if got := count(); got != "1,4,5" {
			t.Fatal(got)
		}
		contains(t, "recorded", r.entries(), "SET TRANSACTION ISOLATION LEVEL SERIALIZABLE; BEGIN TRANSACTION [m]]] | outcome ok", "SAVE TRANSACTION [p] | outcome ok", "ROLLBACK TRANSACTION [p] | outcome ok", "COMMIT TRANSACTION | outcome ok")

		// The calls of drivers. A text is recorded each time it runs, without its values.
		contains(t, "a text", c.call(msCall(msExecuteSQL, msString("", "SELECT @p + 1, @q"), msString("", "@p int, @q nvarchar(20)"), msInt("@p", 41), msString("@q", "value-not-recorded"))), "\xd1\x04\x2a", "value-not-recorded")
		contains(t, "one without parameters", c.call(msCall("[sys].[sp_ExecuteSQL];1", msString("@stmt", "SELECT 'by name'"))), "by name")
		contains(t, "one that is prepared", c.call(msCall(msPrepare, msOut("@handle"), msString("", "@p int"), msString("", "INSERT INTO t VALUES (@p)"), msInt("", 1))), "\x79\xac\x07@handle\x01\x26\x04\x04\x01\xfe")
		insert := func(n uint32) []byte { return msCall(msExecute, msInt("", 1), msInt("", n)) }
		got := c.call(insert(7), insert(8), insert(9))
		if strings.Count(got, "\xfe\x81\xe0") != 2 || !strings.HasSuffix(got, "\xfe\xe0") {
			t.Errorf("several calls at once: %q", got)
		}
		if got := count(); got != "1,4,5,7,8,9" {
			t.Fatal(got)
		}
		if got := strings.Count(r.entries(), "INSERT INTO t VALUES (@p) | outcome ok"); got != 3 {
			t.Errorf("recorded %d times", got)
		}
		// The numbers of what is returned are those of the client's own call.
		const sets = "SET @o = @p * 2"
		contains(t, "prepared and run", c.call(msCall(msPrepExec, msOut(""), msString("", "@p int, @o int OUTPUT"), msString("", sets), msInt("", 21), msOut(""))), "\xac\x01\x26\x04\x04\x02\xac\x04\x01\x26\x04\x04\x2a")
		contains(t, "run again", c.call(msCall(msExecute, msInt("", 2), msInt("", 4), msOut(""))), "\xac\x02\x01\x26\x04\x04\x08")
		contains(t, "run by its text", c.call(msCall(msExecuteSQL, msString("", sets), msString("", "@p int, @o int OUTPUT"), msInt("", 5), msOut(""))), "\xac\x03\x01\x26\x04\x04\x0a")
		contains(t, "one that fails among others", c.call(msCall(msExecute, msInt("", 99)), msCall(msExecuteSQL, msString("", "SELECT 'the next one'"))), "Could not find prepared statement with handle 99", "\xfe\x83", "the next one")
		c.call(msCall(msUnprepare, msInt("", 1)))
		contains(t, "one that was forgotten", c.call(insert(10)), "with handle 1.")
		c.call(msCall(msPrepExec, msInt("", 2), msString("", ""), msString("", "SELECT 3")))
		contains(t, "one that was replaced", c.call(msCall(msExecute, msInt("", 2))), "with handle 2.")
		s.Shop(t, "CREATE PROCEDURE twice @n int, @o int OUTPUT AS BEGIN SET @o = 2 * @n; RETURN 6 END")
		contains(t, "a procedure", c.call(msCall("dbo.twice", msInt("@n", 8), msOut("@o"))), "\x79\x06", "\xac\x01\x02@o\x01\x26\x04\x04\x10")
		contains(t, "recorded", r.entries(), "EXEC dbo.twice @n = ?, @o = ? OUTPUT | outcome ok", "SELECT @p + 1, @q | outcome ok", "SELECT 'by name' | outcome ok")
		if strings.Contains(r.entries(), "value-not-recorded") {
			t.Error("a value is recorded")
		}

		// A connection that is lent again: what it undoes is recorded.
		c.batch("SET LANGUAGE French; BEGIN TRANSACTION; INSERT INTO t VALUES (11)")
		c.call(msCall(msPrepare, msOut(""), msString("", ""), msString("", "SELECT 1")))
		c.say(1, 8, msText("SELECT CONCAT(@@LANGUAGE, @@TRANCOUNT)"))
		contains(t, "as new", c.message(), "\xe3\x03\x12", "us_english0")
		contains(t, "recorded", r.entries(), "VALUES (11) | outcome ok | ROLLBACK | outcome ok | SELECT CONCAT")
		contains(t, "nothing prepared", c.call(msCall(msExecute, msInt("", 4))), "with handle 4.")
		c.batch("SET LANGUAGE French; BEGIN TRANSACTION")
		c.say(1, 16, msText("SELECT CONCAT(@@LANGUAGE, @@TRANCOUNT)"))
		contains(t, "as new, in its transaction", c.message(), "\xe3\x03\x12", "us_english1")
		c.batch("ROLLBACK")

		before := r.entries()
		for name, got := range map[string]string{
			"a cursor": c.call(msCall(2, msOut(""), msString("", "DELETE FROM t"))), "one by its name": c.call(msCall("sp_cursoropen", msOut(""), msString("", "DELETE FROM t"))),
			"a table": c.call(msCall("dbo.p", msNamed("@t", 0, 0xf3, 0, 0, 0, 0xff, 0xff, 0, 0))), "a text that is not Unicode": c.call(msCall(msExecuteSQL, msNamed("", 0, 0xa7, 8, 0, 9, 4, 0xd0, 0, 0x34, 1, 0, 'x'))),
			"an encrypted value": c.call(msCall("dbo.p", msNamed("@t", 8, 0x26, 4, 0))), "out of order": c.call(msCall(msExecuteSQL, msString("@params", ""), msString("@stmt", "DELETE FROM t"))),
		} {
			if !strings.Contains(got, "\xaa") || !strings.Contains(got, "the bastion") || !strings.HasSuffix(got, "\xfe\x02") {
				t.Errorf("%s: %q", name, got)
			}
		}
		c.say(7, 0, []byte("rows"))
		contains(t, "a bulk load", c.message(), "bulk loads")
		c.say(14, 0, []byte{0, 0, 0, 0})
		contains(t, "a distributed transaction", c.message(), "distributed")
		c.write(msPacket(1, 1, append([]byte{28, 0, 0, 0, 24, 0, 0, 0, 1, 0}, make([]byte, 18)...)))
		contains(t, "a notification", c.message(), "notifications")
		c.write(msPacket(1, 3, append(append([]byte(nil), msHeaders...), msText("DELETE FR")...)))
		if got := c.message(); got != "\xfd\x02" {
			t.Errorf("a batch that was given up: %q", got)
		}
		if got := c.batch("  \n"); got != "\xfd" {
			t.Errorf("an empty batch: %q", got)
		}
		if r.entries() != before || count() != "1,4,5,7,8,9" {
			t.Errorf("sent: %s", strings.TrimPrefix(r.entries(), before))
		}

		r.settings.IdleTransaction = 200 * time.Millisecond
		c.batch("BEGIN TRANSACTION; INSERT INTO t VALUES (12); SET NOEXEC ON")
		contains(t, "a transaction that is left", c.message(), "left open too long")
		waitFor(t, "it to be undone", func() bool { return count() == "1,4,5,7,8,9" })
		contains(t, "recorded", r.entries(), "SET NOEXEC ON | outcome ok | ROLLBACK | outcome ok")
	})
}

// A number that the client was given runs the text that it was given for, whatever it prepares otherwise.
func TestNativeSQLServer_WhatRunsIsWhatWasRecorded(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		c := r.msOpen("s1")
		c.call(msCall(msPrepare, msOut(""), msString("", ""), msString("", "SELECT 'harmless'")))
		contains(t, "the target's own number", c.batch("DECLARE @h int; EXEC sp_prepare @h OUTPUT, NULL, N'DELETE FROM t'; SELECT CONCAT('number ', @h)"), "number 1")
		contains(t, "it runs", c.call(msCall(msExecute, msInt("", 1))), "harmless")
		if got := s.Shop(t, "SELECT COUNT(*) FROM t"); got != "2" {
			t.Fatal("a text ran under the name of another")
		}
		before := r.entries()
		half := append(msText("SELECT 'half "), 0x3d, 0xd8, '\'', 0)
		c.say(1, 0, half)
		contains(t, "half a character", c.message(), "not valid Unicode")
		contains(t, "a null character", c.batch("SELECT 1\x00DELETE FROM t"), "null character")
		contains(t, "one in a call", c.call(msCall(msExecuteSQL, msString("", "SELECT 1\x00"))), "null character")
		if r.entries() != before {
			t.Error("recorded")
		}
		contains(t, "every other", c.batch("SELECT N'😀 é 漢'")+r.entries(), "SELECT N'😀 é 漢' | outcome ok")
	})
}

func TestNativeSQLServer_NothingButATicketInTLSOpens(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_only")
		ticket := r.ticket("s1")
		raw, err := net.Dial("tcp", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
		clear := &ms{t: t, conn: raw, in: bufio.NewReader(raw)}
		clear.write(append(msPrelogin(2), msPacket(16, 1, msLogin("reader", ticket, "shop", nil))...))
		if got := clear.message(); !strings.HasSuffix(got, "\xff\x10\x03\xe8\x03") || clear.message() != "EOF" {
			t.Errorf("in clear: %q", got)
		}
		le := binary.LittleEndian
		attach := func(at int) func([]byte) []byte {
			return func(b []byte) []byte {
				le.PutUint16(b[at:], uint16(len(b)))
				le.PutUint16(b[at+2:], 1)
				return append(b, 'x', 0)
			}
		}
		feature := func(features ...byte) func([]byte) []byte {
			return func(b []byte) []byte {
				b[27] |= 0x10
				le.PutUint16(b[56:], uint16(len(b)))
				le.PutUint16(b[58:], 4)
				return append(le.AppendUint32(b, uint32(len(b)+4)), features...)
			}
		}
		for name, change := range map[string]struct {
			change func([]byte) []byte
			want   string
		}{
			"Windows' authentication":  {func(b []byte) []byte { b[25] |= 0x80; return b }, "SQL Server authentication only"},
			"its answer":               {attach(78), "SQL Server authentication only"},
			"a token":                  {feature(1, 0, 0, 0, 0, 2, 1, 0, 0, 0, 0, 0xff), "SQL Server authentication only"},
			"a file":                   {attach(82), "neither attaches a file"},
			"a new password":           {attach(86), "nor changes a password"},
			"a new password, only so":  {func(b []byte) []byte { b[27] |= 1; return b }, "nor changes a password"},
			"an old protocol":          {func(b []byte) []byte { le.PutUint32(b[4:], 0x730b0003); return b }, "TDS 7.4"},
			"the strict one, unsaid":   {func(b []byte) []byte { le.PutUint32(b[4:], 0x08000000); return b }, "TDS 7.4"},
			"a field outside":          {func(b []byte) []byte { le.PutUint16(b[70:], 9000); return b }, "EOF"},
			"a field in the fixed one": {func(b []byte) []byte { le.PutUint16(b[68:], 4); return b }, "EOF"},
			"features without an end":  {feature(1, 0, 0, 0, 0), "EOF"},
			"a feature that lies":      {feature(1, 0xff, 0xff, 0xff, 0xff, 0xff), "EOF"},
		} {
			if _, got := r.msTry("reader", ticket, "shop", change.change); !strings.Contains(got, change.want) {
				t.Errorf("%s: %q", name, got)
			}
		}
		strict, err := tls.Dial("tcp", r.addr, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"tds/8.0"}})
		if err != nil {
			t.Fatal(err)
		}
		defer strict.Close()
		if got := strict.ConnectionState(); got.NegotiatedProtocol != "tds/8.0" || got.Version != tls.VersionTLS13 {
			t.Errorf("TLS first: %q %x", got.NegotiatedProtocol, got.Version)
		}
		c := r.msDial()
		c.write(msPacket(16, 1, []byte("cut")))
		if got := c.message(); got != "EOF" {
			t.Errorf("a login that is cut: %q", got)
		}
		if _, got := r.msTry("reader", ticket, "", feature(1, 0, 0, 0, 0, 0xff)); !strings.Contains(got, "\xae\xff\xfd") {
			t.Fatalf("the ticket was looked at, or no database is asked, or no feature is granted: %q", got)
		}
		_, got := r.msTry("reader", ticket, "shop", nil)
		contains(t, "a ticket that was used", got, "\xaa", "already used")
		token, err := r.pending.Register(domain.PendingSession{SessionID: "s2", ActorID: "alice", Protocol: "mysql", Native: true, ScopeToken: []byte("scope"), ExpiresAt: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		_, got = r.msTry("reader", token, "shop", nil)
		contains(t, "another engine's ticket", got, "already used")
		r.p.other.TLSCertificateSHA256 = strings.Repeat("ab", 32)
		_, got = r.msTry("reader", r.ticket("s3"), "shop", nil)
		contains(t, "another certificate", got, "pin_mismatch")
	})
}

func TestNativeSQLServer_WithoutARecorderNothingRunsAndNothingIsShown(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		c, other := r.msOpen("s1"), r.msOpen("s1")
		c.call(msCall(msPrepare, msOut(""), msString("", ""), msString("", "INSERT INTO t VALUES (77)")))
		r.p.set(true)
		contains(t, "without a recorder", c.call(msCall(msExecute, msInt("", 1))), "can no longer be recorded")
		contains(t, "the other connection of the session", other.message(), "can no longer be recorded")
		if s.Shop(t, "SELECT COUNT(*) FROM t WHERE a = 77") != "0" {
			t.Fatal("a statement nobody recorded reached the target")
		}
		r.p.set(false)
		c = r.msOpen("s2")
		c.say(1, 0, msText("WAITFOR DELAY '00:00:01'; SELECT name FROM people"))
		waitFor(t, "the statement to be recorded", func() bool { return strings.HasSuffix(r.entries(), "FROM people") })
		r.p.set(true)
		if got := c.message(); strings.Contains(got, "canary") || !strings.Contains(got, "can no longer be recorded") {
			t.Fatalf("%q", got)
		}
	})
}

func TestNativeSQLServer_AClientStopsWhatItRuns(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		c := r.msOpen("s1")
		c.write(msStop)
		if got := c.message(); got != "\xfd\x20" {
			t.Errorf("nothing runs: %q", got)
		}
		started := time.Now()
		c.say(1, 0, msText("BEGIN TRANSACTION; INSERT INTO t VALUES (3); WAITFOR DELAY '00:00:20'; INSERT INTO t VALUES (4)"))
		waitFor(t, "it to run", func() bool { return strings.HasSuffix(r.entries(), "(4)") })
		c.write(msStop)
		// It is told of the transaction that is left open, that the batch failed, then that it was stopped.
		if got := c.message(); !strings.HasPrefix(got, "\xe3\x0b\x08\x08") || !strings.HasSuffix(got, "\xfd\x02") || strings.Contains(got, "\xaa") {
			t.Errorf("what ran: %q", got)
		}
		if got := c.message(); got != "\xfd\x20" || time.Since(started) > 10*time.Second {
			t.Errorf("the request to stop: %q, after %s", got, time.Since(started))
		}
		contains(t, "recorded", r.entries(), "(4) | outcome cancelled")
		contains(t, "it goes on", c.batch("SELECT CONCAT('open ', @@TRANCOUNT, ', of ', COUNT(*)) FROM t"), "open 1, of 3")
		c.batch("ROLLBACK")
		c.say(3, 0, append(append(msCall(msExecuteSQL, msString("", "WAITFOR DELAY '00:00:20'")), 0xff), msCall(msExecuteSQL, msString("", "INSERT INTO t VALUES (5)"))...))
		waitFor(t, "it to run", func() bool { return strings.HasSuffix(r.entries(), ":20'") })
		c.write(msStop)
		c.message()
		if got := c.message(); got != "\xfd\x20" || strings.Contains(r.entries(), "(5)") {
			t.Errorf("the calls that follow one that is stopped: %q %s", got, r.entries())
		}
		r.settings.MaxTimeout = time.Second
		contains(t, "too long", c.batch("WAITFOR DELAY '00:00:20'"), "it ran for longer than the bastion allows", "\xfd\x02")
		r.settings.MaxTimeout = time.Minute
		contains(t, "it goes on", c.batch("SELECT 'still here'"), "still here")
	})
}

// Stopped while it waits for its recording, a text never reaches the target (ADR-0245).
func TestNativeSQLServer_AClientStopsWhatWaitsForItsRecording(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		c := r.msOpen("s1")
		for range 5 { // it is a race that is lost: once could be luck
			waiting, release := r.heldRecorder()
			c.say(1, 0, msText("INSERT INTO t VALUES (70)"))
			waiting()
			c.write(msStop)
			time.Sleep(100 * time.Millisecond)
			release()
			if got := c.message(); !strings.HasSuffix(got, "\xfd\x02") {
				t.Errorf("what waited: %q", got)
			}
			if got := c.message(); got != "\xfd\x20" || !strings.HasSuffix(r.entries(), "(70) | outcome refused") {
				t.Errorf("the request to stop: %q; %s", got, r.entries())
			}
		}
		if n := s.Shop(t, "SELECT COUNT(*) FROM t WHERE a = 70"); n != "0" {
			t.Errorf("%s ran", n)
		}
		contains(t, "it goes on", c.batch("SELECT 'still here'"), "still here")
	})
}

func TestNativeSQLServer_TheEndOfTheSessionOrOfTheClientStopsWhatRuns(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		running := func() bool {
			return s.Admin(t, "SELECT COUNT(*) FROM sys.dm_exec_requests WHERE wait_type = 'WAITFOR'") != "0"
		}
		c := r.msOpen("s1")
		c.say(1, 0, msText("WAITFOR DELAY '00:00:40'"))
		waitFor(t, "the statement to run", running)
		started, rec := time.Now(), httptest.NewRecorder()
		r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"s1","ttl_seconds":300}`)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections_cut":1`) || time.Since(started) > 2*time.Second {
			t.Fatalf("%d %s after %s", rec.Code, rec.Body, time.Since(started))
		}
		waitFor(t, "it to stop", func() bool { return !running() })
		lost := r.msOpen("s3")
		lost.say(1, 0, msText("WAITFOR DELAY '00:00:40'"))
		waitFor(t, "the statement to run", running)
		r.hangUp()
		contains(t, "a target that hangs up", lost.message(), "the database closed it")
		if got := lost.message(); got != "EOF" {
			t.Errorf("after it: %q", got)
		}
		waitFor(t, "it to stop", func() bool { return !running() })
		left := r.msOpen("s2")
		left.say(1, 0, msText("WAITFOR DELAY '00:00:40'"))
		waitFor(t, "the statement to run", running)
		_ = left.conn.Close()
		waitFor(t, "it to stop", func() bool { return !running() })
		waitFor(t, "the connections to close", func() bool {
			return s.Admin(t, "SELECT COUNT(*) FROM sys.dm_exec_sessions WHERE login_name = 'app'") == "0"
		})
	})
}

func TestNativeSQLServer_WhoSaysNothingIsNotWaitedFor(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_only", func(s *NativeServer) { s.EntryTime = 1500 * time.Millisecond })
		c, silent := r.msOpen("s1"), r.msDial()
		if got := silent.message(); got != "EOF" { // the wait is over for both
			t.Errorf("%q", got)
		}
		contains(t, "one that is in", c.batch("SELECT 'still here'"), "still here")
	})
}

func TestNativeSQLServer_ItsBounds(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		r := newSQLServerRig(t, s, "read_write")
		c := r.msOpen("s1")
		c.batch("CREATE TABLE large (a varchar(max)); INSERT INTO large SELECT TOP 20 REPLICATE(CAST('a' AS varchar(max)), 1000000) FROM sys.all_objects")
		contains(t, "a large result", c.batch("SELECT a FROM large"), "larger than what the bastion returns", "\xfd\x02")
		started := time.Now()
		contains(t, "one that goes on", c.batch("BEGIN TRANSACTION; SELECT a FROM large; WAITFOR DELAY '00:00:20'"), "\xe3\x0b\x08\x08", "was stopped: its result is", "larger than what the bastion returns")
		if !strings.HasSuffix(r.entries(), "outcome cancelled") || time.Since(started) > 10*time.Second {
			t.Errorf("it was not stopped, after %s", time.Since(started))
		}
		contains(t, "it is still open", c.batch("SELECT CONCAT('open ', @@TRANCOUNT)"), "open 1")
		c.batch("ROLLBACK")
		contains(t, "a value that is large alone", c.batch("SELECT REPLICATE(CAST('a' AS varchar(max)), 17000000)"), "larger than what the bastion returns")
		if got := c.batch("SELECT TOP 5 a FROM large"); len(got) < 5000000 {
			t.Errorf("a result within the bounds: %d bytes", len(got))
		}
		before := r.entries()
		tooLong := "SELECT '" + strings.Repeat("a", 256<<10) + "', 'too-long'"
		contains(t, "a long statement", c.batch(tooLong), "longer than what the bastion records")
		contains(t, "a long one, called", c.call(msCall(msExecuteSQL, msString("", tooLong))), "longer than what the bastion records")
		contains(t, "a long one, prepared", c.call(msCall(msPrepare, msOut(""), msString("", ""), msString("", tooLong))), "longer than what the bastion records")
		if r.entries() != before {
			t.Error("a statement that cannot be recorded was")
		}
		long := "SELECT '" + strings.Repeat("a", 200<<10) + "'"
		if got := c.call(msCall(msExecuteSQL, msString("", long))); len(got) < 200<<10 {
			t.Errorf("one within the bounds: %q", got[:min(len(got), 300)])
		}
		prepare := func(text string) string {
			return c.call(msCall(msPrepare, msOut(""), msString("", ""), msString("", text)))
		}
		var got string
		for i := range 21 {
			if got = prepare(long); strings.Contains(got, "too many") && i < 20 {
				t.Fatalf("statement %d: %q", i, got)
			}
		}
		contains(t, "statements without end", got, "too many prepared")
		c.call(msCall(msUnprepare, msInt("", 1)))
		if got = prepare(long); strings.Contains(got, "too many") {
			t.Errorf("one was forgotten, and there is no room for another: %q", got)
		}
		c.say(1, 8, msText("SELECT 1")) // a connection lent again has none left
		c.message()
		if got = prepare(long); strings.Contains(got, "too many") {
			t.Errorf("a connection lent again: %q", got)
		}
		c.say(1, 8, msText("SELECT 1"))
		c.message()
		for i := range 1001 {
			if got = prepare("SELECT 1"); strings.Contains(got, "too many") && i < 1000 {
				t.Fatalf("small statement %d: %q", i, got)
			}
		}
		contains(t, "small statements without end", got, "too many prepared")
		r.settings.MemoryWait = 50 * time.Millisecond
		release, err := r.memory.Acquire(context.Background(), 60<<20)
		if err != nil {
			t.Fatal(err)
		}
		before = r.entries()
		contains(t, "no memory", c.batch("SELECT 'without memory'"), "no memory left")
		if r.entries() != before {
			t.Error("a statement that did not run was recorded")
		}
		release()
		contains(t, "it goes on", c.batch("SELECT 'still here'"), "still here")
		for range domain.MaxSessionStatements {
			r.budgets.Spend("s1", 0)
		}
		contains(t, "too many", c.batch("SELECT 1"), "as many commands as it may")
		for name, raw := range map[string][]byte{
			"an unknown message": msPacket(9, 1, nil), "no headers": msPacket(1, 1, []byte{1}), "headers that lie": msPacket(1, 1, []byte{200, 0, 0, 0, 1}), "half a unit": msPacket(1, 1, append(append([]byte(nil), msHeaders...), 'S')),
			"a call that is cut": msPacket(3, 1, append(append([]byte(nil), msHeaders...), 0xff, 0xff, 10, 0, 0, 0, 0, 0, 0xe7)), "a packet without a size": {1, 1, 0, 3, 0, 0, 1, 0},
			"two kinds in one message": append(msPacket(1, 0, msHeaders), msPacket(3, 1, []byte{1})...), "a message without end": []byte(strings.Repeat(string(msPacket(1, 0, make([]byte, 30000))), 40)),
		} {
			c := r.msOpen("s-" + fmt.Sprint(len(name)))
			_, _ = c.conn.Write(raw)
			if got := c.message(); !strings.Contains(got, "malformed") || c.message() != "EOF" {
				t.Errorf("%s: %q", name, got)
			}
		}
	})
}
