package interfaces

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient/pgwire"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
	"github.com/openbastion/openbastion/pkg/workbench/mytest"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
	"github.com/openbastion/openbastion/pkg/workbench/redistest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

var target *pgtest.Server

var redisServers []*redistest.Server

func TestMain(m *testing.M) { os.Exit(redistest.Main(withSQLServer{m}, &redisServers)) }

type withSQLServer struct{ m *testing.M }

func (w withSQLServer) Run() int { return mssqltest.Main(withMongoDB{w.m}, &sqlServers) }

type withMongoDB struct{ m *testing.M }

func (w withMongoDB) Run() int { return mongotest.Main(withMySQL{w.m}, &mongoServers) }

type withMySQL struct{ m *testing.M }

func (w withMySQL) Run() int { return mytest.Main(withPostgreSQL{w.m}, &mysqlServers) }

type withPostgreSQL struct{ m *testing.M }

func (w withPostgreSQL) Run() int { return pgtest.Main(w.m, &target) }

// nativePlatform is platform, whose Vault names a real server.
type nativePlatform struct {
	*platform
	user, mode, fingerprint string
	clientUser              string             // of an account made for the session
	other                   *proxycore.Fetched // an account of another engine
}

func (p *nativePlatform) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	if p.other != nil {
		fetched := *p.other
		fetched.Material, fetched.DatabaseMode = bytes.Clone(fetched.Material), p.mode
		return fetched, nil
	}
	return proxycore.Fetched{Type: "password", Material: []byte(canary), TargetHost: target.Addr, TargetUser: p.user, ClientUser: p.clientUser, TargetDatabase: "postgres", DatabaseMode: p.mode,
		TLSCertificateSHA256: p.fingerprint, TargetDomain: pgtest.ServerName}, nil
}

type nativeRig struct {
	t         *testing.T
	p         *nativePlatform
	protocol  string
	control   *HTTPServer
	addr      string
	authority string // a file
	hangUp    func() // ends the last connection to the target, for SQL Server
	settings  *application.Settings
	budgets   *domain.Budgets
	memory    *domain.Memory
	pending   *domain.TicketStore
}

// newNativeRig is a proxy for native clients of a real PostgreSQL, where the account may read and write
// a table of its own.
func newNativeRig(t *testing.T, mode string, change ...func(*NativeServer)) *nativeRig {
	t.Helper()
	pgtest.Require(t, target)
	user := fmt.Sprintf("app_%d", time.Now().UnixNano())
	target.Psql(t, fmt.Sprintf(`CREATE ROLE %[1]s LOGIN PASSWORD '%[2]s'; CREATE SCHEMA %[1]s AUTHORIZATION %[1]s; CREATE TABLE %[1]s.items (id int PRIMARY KEY DEFERRABLE INITIALLY DEFERRED, name text);
		ALTER TABLE %[1]s.items OWNER TO %[1]s; INSERT INTO %[1]s.items VALUES (1, 'one'), (2, 'two');`, user, canary))
	p := &nativePlatform{platform: &platform{}, user: user, mode: mode, fingerprint: target.Fingerprint}
	return startNativeRig(t, "postgresql", &engine.PostgreSQL{Roots: target.Roots, Dial: (&net.Dialer{}).DialContext}, p, change...)
}

// startNativeRig is a proxy for the native clients of one engine, and the account of p.
func startNativeRig(t *testing.T, protocol string, opener engine.Engine, p *nativePlatform, change ...func(*NativeServer)) *nativeRig {
	t.Helper()
	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(p, "database-proxy"), proxycore.NewTerminator(p))
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: p, Gate: p}
	limits, err := domain.NewConnectionLimiter(domain.DefaultConnectionLimits())
	if err != nil {
		t.Fatal(err)
	}
	pending, err := domain.NewTicketStore(16, nil)
	if err != nil {
		t.Fatal(err)
	}
	workbench := &application.Workbench{Settings: application.DefaultSettings(), Recorder: p, Memory: domain.NewMemory(64 << 20), Budgets: domain.NewBudgets(nil)}
	databases := &Databases{Listener: listener, Engines: map[string]engine.Engine{protocol: opener}, Limits: limits, Audit: p, Workbench: workbench}
	certificate, key, authority, _, _, err := pgtest.Issue()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil {
		t.Fatal(err)
	}
	clients, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	native := NewNativeServer(pending, databases, pair)
	for _, c := range change {
		c(native)
	}
	go func() { done <- native.Serve(ctx, protocol, clients) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
		databases.Stop(context.Background())
	})
	file := filepath.Join(t.TempDir(), "proxy-authority.pem")
	if err := os.WriteFile(file, authority, 0o600); err != nil {
		t.Fatal(err)
	}
	control := NewHTTPServer(pending, listener.Live, "db-proxy:8092", listener.Admit).WithDatabases(databases).WithNativeClients(map[string]string{protocol: "bastion.example.test:5433"})
	return &nativeRig{t: t, p: p, protocol: protocol, control: control, addr: clients.Addr().String(), authority: file, settings: &workbench.Settings, budgets: workbench.Budgets, memory: workbench.Memory, pending: pending}
}

// set stops the recorder, or starts it again.
func (p *nativePlatform) set(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
}

func (r *nativeRig) establish(session, protocol string, native bool) (int, string) {
	rec := httptest.NewRecorder()
	r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session",
		strings.NewReader(fmt.Sprintf(`{"session_id":%q,"actor_id":"alice","protocol":%q,"vault_scope_token":"scope","ttl_seconds":600,"native":%v}`, session, protocol, native))))
	return rec.Code, rec.Body.String()
}

func (r *nativeRig) ticket(session string) string {
	r.t.Helper()
	status, body := r.establish(session, r.protocol, true)
	var out establishSessionResponse
	if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil || out.ProxyEndpoint != "bastion.example.test:5433" {
		r.t.Fatalf("establish: %d %s", status, body)
	}
	return out.ConnectionTicket
}

func (r *nativeRig) entries() string { return r.p.seen(func() []string { return r.p.recorded }) }
func (r *nativeRig) audited() string { return r.p.seen(func() []string { return r.p.events }) }

// psql runs PostgreSQL's own client, as a person does.
func (r *nativeRig) psql(ticket, script string, options ...string) (string, error) {
	r.t.Helper()
	_, port, _ := net.SplitHostPort(r.addr)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, target.Client(), append([]string{"-X", "-A", "-t", fmt.Sprintf("host=%s hostaddr=127.0.0.1 port=%s user=%s dbname=postgres sslmode=verify-full sslrootcert=%s", pgtest.ServerName, port, r.p.user, r.authority)}, options...)...)
	cmd.Env = []string{"PGPASSWORD=" + ticket, "HOME=/nonexistent", "PGCLIENTENCODING=UTF8"}
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// wire is a client that says exactly what a test wants it to.
type wire struct {
	t    *testing.T
	conn net.Conn
	key  [8]byte
}

// connect goes as far as the request for a password.
func (r *nativeRig) connect(parameters ...string) *wire {
	r.t.Helper()
	raw, err := net.Dial("tcp", r.addr)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = raw.Close() })
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	w := &wire{t: r.t, conn: raw}
	w.raw(packet(pgwire.SSLRequestCode, nil))
	answer := make([]byte, 1)
	if _, err := io.ReadFull(raw, answer); err != nil || answer[0] != 'S' {
		r.t.Fatalf("TLS is not offered: %q %v", answer, err)
	}
	w.conn = tls.Client(raw, &tls.Config{InsecureSkipVerify: true})
	w.raw(startup(append([]string{"user", r.p.user, "database", "postgres"}, parameters...)...))
	return w
}

func packet(code uint32, body []byte) []byte {
	return append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8)), code), body...)
}

func startup(parameters ...string) []byte {
	return packet(pgwire.ProtocolVersion3, []byte(strings.Join(parameters, "\x00")+"\x00\x00"))
}

// open is a connection that is ready.
func (r *nativeRig) open(session string) *wire {
	r.t.Helper()
	w := r.connect()
	if got := w.until('R'); !strings.HasSuffix(got, "R\x00\x00\x00\x03") {
		r.t.Fatalf("not asked for a password: %q", got)
	}
	w.say('p', r.ticket(session)+"\x00")
	if got := w.until('Z'); !strings.Contains(got, "server_version") {
		r.t.Fatalf("not ready: %q", got)
	}
	return w
}

func (w *wire) raw(data []byte) {
	w.t.Helper()
	if _, err := w.conn.Write(data); err != nil {
		w.t.Fatal(err)
	}
}

func message(kind byte, body string) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)+4)), body...)
}

func (w *wire) say(kind byte, body string) { w.t.Helper(); w.raw(message(kind, body)) }

// until reads as far as a message of that kind, and gives every message as its kind and its body; the
// end of the connection is "EOF".
func (w *wire) until(kind byte) string {
	w.t.Helper()
	var out strings.Builder
	for {
		m, err := w.read()
		if err != nil {
			return out.String() + "EOF"
		}
		if m.Type == 'K' {
			copy(w.key[:], m.Payload)
			continue
		}
		out.WriteString(string(m.Type) + string(m.Payload))
		if m.Type == kind {
			return out.String()
		}
		out.WriteByte('|')
	}
}

func (w *wire) read() (pgwire.FrontendMessage, error) { return pgwire.ReadFrontendMessage(w.conn) }

func (w *wire) query(text string) string {
	w.t.Helper()
	w.say('Q', text+"\x00")
	return w.until('Z')
}

const (
	noTypes  = "\x00\x00"
	noValues = "\x00\x00\x00\x00\x00\x00"
	allRows  = "\x00\x00\x00\x00"
)

func parse(name, text string) string { return string(message('P', name+"\x00"+text+"\x00"+noTypes)) }
func bind(portal, name string) string {
	return string(message('B', portal+"\x00"+name+"\x00"+noValues))
}
func execute(portal, rows string) string { return string(message('E', portal+"\x00"+rows)) }

const syncMessage = "S\x00\x00\x00\x04"

func (w *wire) series(messages ...string) string {
	w.t.Helper()
	w.raw([]byte(strings.Join(messages, "") + syncMessage))
	return w.until('Z')
}

func contains(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s: %q is not in %q", what, want, got)
		}
	}
}

func TestNative_PsqlReadsAndNothingItRunsIsUnrecorded(t *testing.T) {
	r := newNativeRig(t, "read_only")
	table := r.p.user + ".items"
	out, err := r.psql(r.ticket("s1"), "SELECT name FROM "+table+" ORDER BY id;\n\\d "+table+"\nSHOW application_name;\nSELECT 'caf\u00e9';")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	contains(t, "psql", out, "one\ntwo", "id|integer", "psql", "caf\u00e9")
	contains(t, "recorded", r.entries(), "SELECT name FROM "+table+" ORDER BY id; | outcome ok", "pg_catalog.pg_class")
	contains(t, "audit", r.audited(), "opened postgresql read_only native")
	if strings.Contains(out+r.entries()+r.audited(), canary) {
		t.Fatal("the secret of the target is shown")
	}

	// What writes, or leaves the transaction to write, does neither.
	program := filepath.Join(os.TempDir(), "native-"+r.p.user)
	for _, script := range []string{
		"DELETE FROM " + table + ";", "BEGIN;\nDELETE FROM " + table + ";\nCOMMIT;", "COMMIT;\nDELETE FROM " + table + ";", "SET default_transaction_read_only = off;\nDELETE FROM " + table + ";",
		"ROLLBACK AND CHAIN;\nSET TRANSACTION READ WRITE;\nDELETE FROM " + table + ";", "COMMIT \\; DELETE FROM " + table + ";", "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE;\nDELETE FROM " + table + ";",
		"BEGIN READ WRITE;\nDELETE FROM " + table + ";\nCOMMIT;", "COPY " + table + " TO PROGRAM 'touch " + program + "';", "COPY " + table + " FROM STDIN;\n9\tnine\n\\.\n",
	} {
		out, _ := r.psql(r.ticket("s1"), script)
		if !strings.Contains(out, "ERROR") {
			t.Errorf("%q: %s", script, out)
		}
	}
	if n := target.Psql(t, "SELECT string_agg(name, ',' ORDER BY id) FROM "+table); n != "one,two" {
		t.Fatalf("a read-only client wrote: %s", n)
	}
	if _, err := os.Stat(program); err == nil {
		t.Fatal("the target ran a program")
	}
}

// ADR-0240: the role of the session has a name nobody could have known. The client says the profile, and
// only that.
func TestNative_AnAccountMadeForTheSessionIsAskedByItsProfile(t *testing.T) {
	r := newNativeRig(t, "read_only")
	role := r.p.user
	r.p.clientUser, r.p.user = role, role // as r.psql says it
	if out, err := r.psql(r.ticket("s1"), "SELECT session_user;"); err != nil || !strings.Contains(out, role) {
		t.Fatalf("%v: %s", err, out)
	}
	r.p.clientUser = "app_ro" // r.psql now says the role itself
	if out, err := r.psql(r.ticket("s1"), "SELECT 1;"); err == nil || !strings.Contains(out, "another user") || strings.Contains(out, "app_ro") {
		t.Fatalf("by the name of the role: %v, %s", err, out)
	}
}

func TestNative_PsqlWritesInItsOwnTransactions(t *testing.T) {
	r := newNativeRig(t, "read_write")
	table := r.p.user + ".items"
	out, err := r.psql(r.ticket("s1"), "BEGIN;\nINSERT INTO "+table+" VALUES (3, 'three');\nROLLBACK;\nBEGIN;\nINSERT INTO "+table+" VALUES (4, 'four');\nCOMMIT;\n\\echo :LAST_ERROR_SQLSTATE\n"+
		"INSERT INTO "+table+" VALUES (4, 'again');\n\\echo state :LAST_ERROR_SQLSTATE\n\\set FETCH_COUNT 1\nSELECT name FROM "+table+" ORDER BY id;")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	contains(t, "psql", out, "state 23505", "one\ntwo\nfour")
	// A duplicate that is only found at the commit is an error, and recorded as one.
	contains(t, "recorded", r.entries(), "INSERT INTO "+table+" VALUES (4, 'again'); | outcome error")
	for script, want := range map[string]string{
		"COPY " + table + " TO STDOUT;":                           "COPY from or to the client is refused",
		"INSERT INTO " + table + " VALUES (5, 'x') \\; SELECT 1;": "multiple commands",
	} {
		if out, _ := r.psql(r.ticket("s1"), script); !strings.Contains(out, want) {
			t.Errorf("%q: %s", script, out)
		}
	}
	if out, _ := r.psql(r.ticket("s1"), "COPY (WITH gone AS (DELETE FROM "+table+" RETURNING id) SELECT id FROM gone) TO STDOUT;"); !strings.Contains(out, "refused") {
		t.Error(out)
	}
	if n := target.Psql(t, "SELECT string_agg(name, ',' ORDER BY id) FROM "+table); n != "one,two,four" {
		t.Fatalf("rows %s", n)
	}
}

func TestNative_TheTicketIsSpentOnceAndForItsOwnAccount(t *testing.T) {
	r := newNativeRig(t, "read_only")
	ticket := r.ticket("s1")
	if out, err := r.psql(ticket, "SELECT 1;"); err != nil || out != "1" {
		t.Fatal(out, err)
	}
	for name, wrong := range map[string]string{"replayed": ticket, "invented": strings.Repeat("A", 43), "the target's own": canary} {
		if out, err := r.psql(wrong, "SELECT 1;"); err == nil || !strings.Contains(out, "ticket") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// A ticket of the workbench is not one: it is the Gateway's.
	status, body := r.establish("s1", "postgresql", false)
	var gateway establishSessionResponse
	if status != http.StatusOK || json.Unmarshal([]byte(body), &gateway) != nil || gateway.ProxyEndpoint != "db-proxy:8092" {
		t.Fatal(status, body)
	}
	if out, err := r.psql(gateway.ConnectionTicket, "SELECT 1;"); err == nil {
		t.Errorf("the Gateway's ticket: %s", out)
	}
	// Another role, or another database, is not opened, and the target never hears of it.
	for _, identity := range []string{"user\x00postgres\x00database\x00postgres", "user\x00" + r.p.user + "\x00database\x00template1"} {
		raw, _ := net.Dial("tcp", r.addr)
		_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
		w := &wire{t: t, conn: raw}
		w.raw(packet(pgwire.SSLRequestCode, nil))
		_, _ = io.ReadFull(raw, make([]byte, 1))
		w.conn = tls.Client(raw, &tls.Config{InsecureSkipVerify: true})
		w.raw(startup(strings.Split(identity, "\x00")...))
		w.until('R')
		w.say('p', r.ticket("s1")+"\x00")
		if got := w.until('Z'); !strings.Contains(got, "C28000") || !strings.HasSuffix(got, "EOF") || strings.Contains(got, r.p.user) {
			t.Errorf("%q: %q", identity, got)
		}
		_ = raw.Close()
	}
	contains(t, "audit", r.audited(), "identity")
}

func TestNative_NothingBeforeTLSAndNothingUnknownAtStartup(t *testing.T) {
	r := newNativeRig(t, "read_only")
	dial := func() *wire {
		raw, err := net.Dial("tcp", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
		return &wire{t: t, conn: raw}
	}
	clear := dial()
	clear.raw(startup("user", r.p.user, "database", "postgres"))
	if got := clear.until('Z'); !strings.Contains(got, "TLS is required") || strings.Contains(got, "R") && strings.Contains(got, "R\x00\x00\x00\x03") {
		t.Errorf("in clear: %q", got)
	}
	old := dial()
	old.raw(packet(2<<16, nil))
	if got := old.until('Z'); !strings.Contains(got, "version 3.0") {
		t.Errorf("version 2: %q", got)
	}
	gss := dial()
	gss.raw(packet(pgwire.GSSENCRequestCode, nil))
	if answer := make([]byte, 1); true {
		if _, err := io.ReadFull(gss.conn, answer); err != nil || answer[0] != 'N' {
			t.Errorf("GSSAPI: %q %v", answer, err)
		}
	}
	// What is put behind the request for TLS, in clear, is not read as if it had come through TLS.
	stuffed := dial()
	stuffed.raw(append(packet(pgwire.SSLRequestCode, nil), startup("user", r.p.user, "database", "postgres")...))
	_, _ = io.ReadFull(stuffed.conn, make([]byte, 1))
	if rest, _ := io.ReadAll(stuffed.conn); bytes.Contains(rest, []byte("R\x00\x00\x00\x08")) {
		t.Errorf("a startup in clear was taken for one in TLS: %q", rest)
	}
	for _, parameter := range [][2]string{{"options", "-c role=postgres"}, {"replication", "database"}, {"search_path", "evil"}} {
		if got := r.connect(parameter[0], parameter[1]).until('R'); !strings.Contains(got, parameter[0]) || !strings.HasSuffix(got, "EOF") {
			t.Errorf("%s: %q", parameter[0], got)
		}
	}
	weak, err := net.Dial("tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer weak.Close()
	_, _ = weak.Write(packet(pgwire.SSLRequestCode, nil))
	_, _ = io.ReadFull(weak, make([]byte, 1))
	if err := tls.Client(weak, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}).Handshake(); err == nil {
		t.Error("TLS 1.1 was taken")
	}
	if status, body := r.establish("s1", "mysql", true); status != http.StatusConflict {
		t.Errorf("a native ticket for MySQL: %d %s", status, body)
	}
	r.control.nativeEndpoints = nil // as WithNativeClients was never called
	if status, body := r.establish("s1", "postgresql", true); status != http.StatusConflict || !strings.HasPrefix(body, NativeDisabled) {
		t.Errorf("no listener: %d %s", status, body)
	}
}

func TestNative_ThePreparedStatementsOfADriver(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	table := r.p.user + ".items"
	// As a driver does it: prepared once, run with values, described before.
	got := w.series(parse("one", "SELECT name FROM "+table+" WHERE id = $1"), string(message('D', "Sone\x00")))
	contains(t, "prepare", got, "1|", "t\x00\x01\x00\x00\x00\x17|", "Tname"[:1], "ZI")
	if r.entries() != "" {
		t.Fatalf("a statement that is only prepared was recorded: %s", r.entries())
	}
	for id, want := range map[string]string{"1": "one", "2": "two"} {
		values := "\x00one\x00\x00\x00\x00\x01\x00\x00\x00\x01" + id + "\x00\x00"
		got = w.series(string(message('B', values)), string(message('D', "P\x00")), execute("", allRows))
		contains(t, "run "+id, got, "2|T", want+"|CSELECT 1\x00|ZI")
	}
	if want := "SELECT name FROM " + table + " WHERE id = $1 | outcome ok | "; !strings.HasPrefix(r.entries()+" | ", want+want) {
		t.Fatalf("recorded %s", r.entries())
	}
	// Rows by parts, in a transaction: each part is recorded.
	w.query("BEGIN")
	got = w.series(parse("", "SELECT name FROM "+table+" ORDER BY id"), bind("p", ""), execute("p", "\x00\x00\x00\x01"))
	contains(t, "first part", got, "one|s|ZT")
	got = w.series(execute("p", "\x00\x00\x00\x01"))
	contains(t, "second part", got, "two|s|ZT")
	contains(t, "end", w.query("COMMIT"), "CCOMMIT\x00|ZI")
	contains(t, "after its transaction", w.series(execute("p", allRows)), "C34000", "ZI")
	contains(t, "an unknown one", w.series(bind("", "nobody")), "C26000", "ZI")
	contains(t, "twice", w.series(parse("one", "SELECT 1")), "C42P05", "ZI")
	w.series(parse("two", "SELECT 'second'"))
	got = w.series(bind("", "two"), execute("", allRows), parse("three", "SELECT 'third'"), bind("", "two"), execute("", allRows), bind("", "three"), execute("", allRows))
	if strings.Count(got, "second") != 2 || strings.Count(got, "third") != 1 {
		t.Errorf("another statement than the one named, and recorded, ran: %q", got)
	}
	contains(t, "closed", w.series(string(message('C', "Sone\x00")), parse("one", "SELECT 'other'"), bind("", "one"), execute("", allRows)), "3|1|2|D", "other", "ZI")
	contains(t, "nothing", w.series(parse("", ""), bind("", ""), execute("", allRows)), "1|2|I|ZI")
	contains(t, "nothing, simply", w.query(""), "I|ZI")
	contains(t, "a function by its number", w.series(string(message('F', "\x00\x00\x00\x01"+noValues))), "C0A000", "ZI")
	contains(t, "still there", w.query("SELECT 'here'"), "here")
}

// A series of messages before a Sync is one transaction: whatever fails in it, on either side, undoes it.
func TestNative_AFailedSeriesCommitsNothing(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	table := r.p.user + ".items"
	insert := func(id int) string {
		return parse("", fmt.Sprintf("INSERT INTO %s VALUES (%d, 'x')", table, id)) + bind("", "") + execute("", allRows)
	}
	for name, last := range map[string]string{
		"refused by the target":  parse("", "SELECT nothing") + bind("", "") + execute("", allRows),
		"refused by the bastion": string(message('F', "\x00\x00\x00\x01"+noValues)),
		"unknown portal":         execute("nobody", allRows),
		"a copy":                 parse("", "COPY "+table+" TO STDOUT") + bind("", "") + execute("", allRows),
	} {
		got := w.series(insert(10), last, insert(11))
		contains(t, name, got, "CINSERT 0 1", "E", "ZI")
		if strings.Count(got, "CINSERT") != 1 {
			t.Errorf("%s: what follows a failure ran: %q", name, got)
		}
	}
	contains(t, "a duplicate found at the commit", w.series(insert(1)), "CINSERT 0 1", "C23505", "ZI")
	if got := r.entries(); !strings.HasSuffix(got, " | outcome error") {
		t.Errorf("a statement whose commit failed is recorded as %s", got[strings.LastIndex(got, "|")+1:])
	}
	w.series(parse("good", fmt.Sprintf("INSERT INTO %s VALUES (30, 'x')", table)))
	contains(t, "what was prepared before the failure", w.series(parse("bad", "SELECT nothing"), bind("", "good"), execute("", allRows)), "C42703", "ZI")
	contains(t, "a good one", w.series(insert(20), insert(21)), "ZI")
	if n := target.Psql(t, "SELECT string_agg(id::text, ',' ORDER BY id) FROM "+table); n != "1,2,20,21" {
		t.Fatalf("rows %s", n)
	}
	// In a transaction the client opened, a refusal of the bastion fails it, as an error does.
	w.query("BEGIN")
	contains(t, "in a transaction", w.series(execute("nobody", allRows)), "C34000", "ZE")
	contains(t, "undone", w.query("COMMIT"), "CROLLBACK")
}

// PostgreSQL calls the functions it can when it plans, that is at Bind: an effect without an Execute.
func TestNative_WhatABindRunsIsRecordedFirst(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	table := r.p.user + ".items"
	// A sequence keeps what was taken from it, even by a transaction that is undone.
	w.query(`CREATE SEQUENCE ` + r.p.user + `.calls`)
	calls := func() string { return target.Psql(t, "SELECT last_value, is_called FROM "+r.p.user+".calls") }
	w.query(`CREATE FUNCTION ` + r.p.user + `.writes() RETURNS int LANGUAGE plpgsql VOLATILE AS $$ BEGIN PERFORM nextval('` + r.p.user + `.calls'); INSERT INTO ` + table + ` VALUES (99, 'planned'); RETURN 1; END $$`)
	w.query(`CREATE FUNCTION ` + r.p.user + `.pure() RETURNS int LANGUAGE plpgsql IMMUTABLE AS $$ DECLARE v int; BEGIN SELECT ` + r.p.user + `.writes() INTO v; RETURN v; END $$`)
	statement := "SELECT " + r.p.user + ".pure()"
	contains(t, "only bound", w.series(parse("", statement), bind("", "")), "1|2|ZI")
	if n := target.Psql(t, "SELECT count(*) FROM "+table+" WHERE id = 99"); n != "1" {
		t.Logf("this PostgreSQL did not call the function at Bind: %s", n)
	}
	contains(t, "recorded", r.entries(), statement+" | outcome refused")
	r.p.mu.Lock()
	r.p.down = true
	r.p.mu.Unlock()
	before := calls()
	w.series(parse("", "SELECT 'unrecorded', "+r.p.user+".pure()"), bind("", ""))
	if n := target.Psql(t, "SELECT count(*) FROM "+table+" WHERE id = 99"); n != "1" || calls() != before {
		t.Fatal("what a Bind runs ran without a record")
	}
}

func TestNative_WithoutARecorderNothingRunsAndNothingIsShown(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w, other := r.open("s1"), r.open("s1")
	r.p.mu.Lock()
	r.p.down = true
	r.p.mu.Unlock()
	if got := w.query("SELECT 'must-not-reach-" + r.p.user + "'"); !strings.Contains(got, "C58000") || !strings.HasSuffix(got, "EOF") {
		t.Fatalf("%q", got)
	}
	if got := other.until('Z'); !strings.Contains(got, "C58000") || !strings.HasSuffix(got, "EOF") {
		t.Fatalf("the other connection of the session: %q", got)
	}
	if target.Received(t, "must-not-reach-"+r.p.user) {
		t.Fatal("a statement nobody recorded reached the target")
	}

	// It stops while a statement runs: how that one ended is not recorded, and its answer is not given.
	r.p.set(false)
	w = r.open("s2")
	w.say('Q', "SELECT 'not-to-be-shown', pg_sleep(1)\x00")
	waitFor(t, "the statement to run", func() bool {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"' AND wait_event = 'PgSleep'") == "1"
	})
	r.p.set(true)
	if got := w.until('Z'); strings.Contains(got, "not-to-be-shown") || !strings.Contains(got, "C58000") || !strings.HasSuffix(got, "EOF") {
		t.Fatalf("%q", got)
	}
}

func (r *nativeRig) askToStop(key [8]byte) {
	r.t.Helper()
	raw, err := net.Dial("tcp", r.addr)
	if err != nil {
		r.t.Fatal(err)
	}
	defer raw.Close()
	_, _ = raw.Write(packet(pgwire.CancelRequestCode, key[:]))
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	if rest, _ := io.ReadAll(raw); len(rest) != 0 {
		r.t.Errorf("a cancel request was answered: %q", rest)
	}
}

// heldRecorder makes the next entries wait, and gives what waits for the first and what lets them go.
func (r *nativeRig) heldRecorder() (waiting, release func()) {
	hold := make(chan struct{})
	r.p.mu.Lock()
	r.p.hold = hold
	before := strings.Count(strings.Join(r.p.events, " "), "waits")
	r.p.mu.Unlock()
	return func() {
			r.t.Helper()
			waitFor(r.t, "the statement to wait for its recording", func() bool { return strings.Count(r.audited(), "waits") > before })
		}, func() {
			r.p.mu.Lock()
			r.p.hold = nil
			r.p.mu.Unlock()
			close(hold)
		}
}

// Stopped while it waits for its recording, a statement never reaches the target (ADR-0245).
func TestNative_ACancelRequestStopsWhatWaitsForItsRecording(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	insert := func(id string) string { return "INSERT INTO " + r.p.user + ".items VALUES (" + id + ", 'never')" }
	for name, say := range map[string]func(){
		"a simple query": func() { w.say('Q', insert("70")+"\x00") },
		"a series":       func() { w.raw([]byte(parse("", insert("71")) + bind("", "") + execute("", allRows) + syncMessage)) },
	} {
		waiting, release := r.heldRecorder()
		say()
		waiting()
		r.askToStop(w.key)
		release()
		contains(t, name, w.until('Z'), "C57014", "ZI")
		if got := r.entries(); !strings.HasSuffix(got, "'never') | outcome refused") {
			t.Errorf("%s: recorded %s", name, got)
		}
	}
	contains(t, "after", w.query("SELECT 'left ' || count(*) FROM "+r.p.user+".items"), "left 2")
}

func TestNative_ACancelRequestStopsWhatItsOwnConnectionRuns(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	ask := r.askToStop
	w.say('Q', "SELECT pg_sleep(60), '"+r.p.user+"'\x00")
	running := func() string {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"' AND state = 'active'")
	}
	waitFor(t, "the statement to run", func() bool { return running() == "1" })
	wrong := w.key
	wrong[7] ^= 1
	ask(wrong)
	if running() != "1" {
		t.Fatal("a wrong key stopped the statement")
	}
	ask(w.key)
	started := time.Now()
	contains(t, "cancelled", w.until('Z'), "C57014", "ZI")
	if time.Since(started) > 10*time.Second {
		t.Fatal("it was not stopped, it ended")
	}
	contains(t, "recorded", r.entries(), "outcome cancelled")
	contains(t, "after", w.query("SELECT 'alive'"), "alive")
	pid := target.Psql(t, "SELECT pid FROM pg_stat_activity WHERE usename = '"+r.p.user+"'")
	if fmt.Sprint(binary.BigEndian.Uint32(w.key[:4])) == pid {
		t.Fatal("the client was given the target's own process")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %s", what)
		}
	}
}

func TestNative_TheEndOfTheSessionEndsWhatRuns(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	unused := r.ticket("s1")
	w.say('Q', "SELECT pg_sleep(60)\x00")
	connected := func() string {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"' AND wait_event = 'PgSleep'")
	}
	waitFor(t, "the statement to run", func() bool { return connected() == "1" })
	rec := httptest.NewRecorder()
	r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"s1","ttl_seconds":300}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tickets_revoked":1,"connections_cut":1`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if n := target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"'"); n != "0" {
		t.Fatalf("%s connection(s) after the end was confirmed", n)
	}
	if got := w.until('!'); !strings.Contains(got, "C57P01") || !strings.HasSuffix(got, "EOF") { // to the end
		t.Fatalf("%q", got)
	}
	if out, err := r.psql(unused, "SELECT 1;"); err == nil {
		t.Fatalf("a ticket outlived its session: %s", out)
	}
}

func TestNative_AClientThatLeavesStopsWhatRuns(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	w.say('Q', "SELECT pg_sleep(60)\x00")
	waitFor(t, "the statement to run", func() bool {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"' AND wait_event = 'PgSleep'") == "1"
	})
	_ = w.conn.Close()
	waitFor(t, "the target to be left", func() bool {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = '"+r.p.user+"'") == "0"
	})
	contains(t, "recorded", r.entries(), "outcome cancelled")
}

func TestNative_ItsBounds(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	started := time.Now()
	contains(t, "a large result", w.query("SELECT repeat('x', 1000000) FROM generate_series(1, 100000)"), "C53400", "ZI")
	if time.Since(started) > 20*time.Second {
		t.Errorf("the rest of it was read for %s", time.Since(started))
	}
	if got := w.query("SELECT repeat('y', 5000000)"); len(got) < 5000000 {
		t.Errorf("a result within the bounds: %d bytes", len(got))
	}
	table := r.p.user + ".items"
	contains(t, "a large result that writes", w.query("INSERT INTO "+table+" SELECT i, repeat('z', 100000) FROM generate_series(100, 400) i RETURNING name"), "C53400", "ZI")
	if n := target.Psql(t, "SELECT count(*) FROM "+table); n != "2" {
		t.Errorf("a refused result kept what it wrote: %s rows", n)
	}
	contains(t, "a long statement", w.query("SELECT '"+strings.Repeat("a", 256<<10)+"'"), "C54000", "ZI")
	contains(t, "bytes that are not text", w.query("SELECT '\xff'"), "C22021", "ZI")
	r.p.mu.Lock()
	recorded := len(r.p.recorded)
	r.p.mu.Unlock()
	if recorded != 6 {
		t.Errorf("%d entries", recorded)
	}
	w.raw([]byte{'Q', 0x7f, 0xff, 0xff, 0xff})
	if got := w.until('Z'); !strings.Contains(got, "C08P01") || !strings.HasSuffix(got, "EOF") {
		t.Errorf("a message without bound: %q", got)
	}

	// A transaction left open holds locks: it is undone, and the record says so.
	r.settings.IdleTransaction = 300 * time.Millisecond
	idle := r.open("s2")
	contains(t, "begin", idle.query("BEGIN"), "ZT")
	if got := idle.until('Z'); !strings.Contains(got, "C25P03") || !strings.HasSuffix(got, "EOF") {
		t.Errorf("%q", got)
	}
	contains(t, "recorded", r.entries(), "BEGIN | outcome ok | ROLLBACK | outcome ok")
}

func TestNative_WhatAConnectionMayPrepare(t *testing.T) {
	r := newNativeRig(t, "read_write")
	w := r.open("s1")
	many := func(n int, one func(i int) string) string {
		var out strings.Builder
		for i := range n {
			out.WriteString(one(i))
		}
		return out.String()
	}
	name := func(i int) string { return fmt.Sprintf("n%d", i) }
	if got := w.series(many(1001, func(i int) string { return parse(name(i), "SELECT 1") })); strings.Count(got, "1|") != 1000 || !strings.Contains(got, "C53400") {
		t.Errorf("%d statements prepared", strings.Count(got, "1|"))
	}
	if got := w.series(many(257, func(i int) string { return bind(name(i), "n0") })); strings.Count(got, "2|") != 256 || !strings.Contains(got, "C53400") {
		t.Errorf("%d portals open", strings.Count(got, "2|"))
	}
	long := r.open("s2")
	text := "SELECT '" + strings.Repeat("a", 250<<10) + "'"
	if got := long.series(many(20, func(i int) string { return parse(name(i), text) })); strings.Count(got, "1|") != 16 || !strings.Contains(got, "C53400") {
		t.Errorf("%d long statements prepared", strings.Count(got, "1|"))
	}
	// What is closed no longer counts.
	contains(t, "closed", long.series(string(message('C', "Sn0\x00")), parse("again", text)), "3|1|ZI")
	// A session records so much.
	for range domain.MaxSessionStatements {
		r.budgets.Spend("s2", 0)
	}
	contains(t, "too many", long.query("SELECT 'one-more-"+r.p.user+"'"), "C53400", "ZI")
	if target.Received(t, "one-more-"+r.p.user) {
		t.Error("a statement beyond what a session records reached the target")
	}
}

// Every portal that was recorded has its end in the record, whichever way it goes.
func TestNative_APortalNeverExecutedIsRecordedAsSuch(t *testing.T) {
	for name, after := range map[string]func(w *wire){
		"closed":                func(w *wire) { w.raw([]byte(string(message('C', "P\x00")) + "H\x00\x00\x00\x04")); w.until('3') },
		"replaced":              func(w *wire) { w.raw([]byte(bind("", "a") + execute("", allRows) + "H\x00\x00\x00\x04")); w.until('C') },
		"the client leaves":     func(w *wire) { w.say('X', "") },
		"the connection is cut": func(w *wire) { _ = w.conn.Close() },
	} {
		r := newNativeRig(t, "read_write")
		w := r.open("s1")
		w.raw([]byte(parse("a", "SELECT 'bound'") + bind("", "a") + "H\x00\x00\x00\x04"))
		w.until('2')
		after(w)
		for deadline := time.Now().Add(5 * time.Second); !strings.Contains(r.entries(), "outcome refused"); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("%s: %s", name, r.entries())
				break
			}
		}
	}
}

func TestNative_WhoSaysNothingIsNotWaitedFor(t *testing.T) {
	r := newNativeRig(t, "read_only", func(s *NativeServer) { s.EntryTime = 200 * time.Millisecond })
	w := r.connect()
	if got := w.until('!'); !strings.HasSuffix(got, "EOF") { // asked for its ticket, then left
		t.Fatalf("%q", got)
	}
	silent, err := net.Dial("tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	_ = silent.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := silent.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("%v", err)
	}
}

func TestNative_AnAddressHoldsSoManyUnknownConnections(t *testing.T) {
	r := newNativeRig(t, "read_only")
	for range maxNativeEntriesBy {
		r.connect().until('R')
	}
	raw, err := net.Dial("tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = raw.Write(packet(pgwire.SSLRequestCode, nil))
	if _, err := io.ReadFull(raw, make([]byte, 1)); err == nil {
		t.Fatal("one address may take every place")
	}
}

func TestNative_AnotherCertificateNeverHearsOfTheAccount(t *testing.T) {
	r := newNativeRig(t, "read_only")
	r.p.fingerprint = strings.Repeat("ab", 32)
	out, err := r.psql(r.ticket("s1"), "SELECT 1;")
	if err == nil || !strings.Contains(out, "pin_mismatch") || strings.Contains(out, target.Addr) {
		t.Fatal(out)
	}
	if strings.Contains(target.Log(t), r.p.user+"\"") {
		t.Fatal("the target heard of the account")
	}
}
