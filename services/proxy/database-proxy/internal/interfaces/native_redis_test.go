package interfaces

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench/redistest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

func newRedisRig(t *testing.T, s *redistest.Server, mode string) *nativeRig {
	t.Helper()
	p := &nativePlatform{platform: &platform{}, user: "app", mode: mode, other: &proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr,
		TargetUser: "app", TargetDatabase: "0", TLSCertificateSHA256: s.Fingerprint, TargetDomain: redistest.ServerName}}
	return startNativeRig(t, "redis", &engine.Redis{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}, p)
}

// cli runs the server's own client, as a person does.
func (r *nativeRig) cli(s *redistest.Server, user, ticket, script string, options ...string) string {
	r.t.Helper()
	_, port, _ := net.SplitHostPort(r.addr)
	cmd := s.Client(append([]string{"-h", "127.0.0.1", "-p", port, "--tls", "--cacert", r.authority, "--sni", redistest.ServerName, "--user", user}, options...)...)
	cmd.Env = append(cmd.Env, "REDISCLI_AUTH="+ticket)
	cmd.Stdin = strings.NewReader(script)
	timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

// resp is a client that says exactly what a test wants it to.
type resp struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Reader
}

func (r *nativeRig) respConnect() *resp {
	r.t.Helper()
	conn, err := tls.Dial("tcp", r.addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	return &resp{t: r.t, conn: conn, in: bufio.NewReader(conn)}
}

func (r *nativeRig) respOpen(session string) *resp {
	r.t.Helper()
	c := r.respConnect()
	if got := c.ask("AUTH", "app", r.ticket(session)); got != "+OK" {
		r.t.Fatalf("not open: %s", got)
	}
	return c
}

func respCommand(words ...string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "*%d\r\n", len(words))
	for _, w := range words {
		fmt.Fprintf(&out, "$%d\r\n%s\r\n", len(w), w)
	}
	return out.String()
}

func (c *resp) say(raw string) {
	c.t.Helper()
	if _, err := io.WriteString(c.conn, raw); err != nil {
		c.t.Fatal(err)
	}
}

// reply reads one reply, written on one line; the end of the connection is "EOF".
func (c *resp) reply() string {
	line, err := c.in.ReadString('\n')
	if err != nil {
		return "EOF"
	}
	line = strings.TrimSuffix(line, "\r\n")
	n, _ := strconv.Atoi(line[1:])
	switch {
	case line[0] == '$' && n >= 0:
		body := make([]byte, n+2)
		if _, err := io.ReadFull(c.in, body); err != nil {
			return "EOF"
		}
		return string(body[:n])
	case line[0] == '*':
		var items []string
		for range n {
			items = append(items, c.reply())
		}
		return "[" + strings.Join(items, " ") + "]"
	}
	return line
}

func (c *resp) ask(words ...string) string {
	c.t.Helper()
	c.say(respCommand(words...))
	return c.reply()
}

func TestNativeRedis_TheClientReadsAndNothingItRunsIsUnrecorded(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_only")
		s.Admin(t, "SET", "greeting", "canary-of-the-data")
		ticket := r.ticket("s1")
		out := r.cli(s, "app", ticket, "GET greeting\nSET greeting changed\nSELECT 0\nSELECT 1\nGET \"a \\x00 b\"\n")
		contains(t, "the client", out, "canary-of-the-data", "read-only in the bastion", "OK")
		if got := s.Admin(t, "GET", "greeting"); got != "canary-of-the-data" {
			t.Fatalf("a read_only account wrote %q", got)
		}
		contains(t, "recorded", r.entries(), "GET greeting | outcome ok | SET greeting changed | outcome refused", "SELECT 1 | outcome refused", `GET "a \x00 b" | outcome ok`)
		if strings.Contains(r.entries(), ticket) || strings.Contains(r.entries(), "canary") || strings.Contains(r.entries(), "SELECT 0") {
			t.Fatalf("recorded: %s", r.entries())
		}
		contains(t, "audited", r.audited(), "opened redis read_only native")
		contains(t, "the ticket again", r.cli(s, "app", ticket, "PING\n"), "WRONGPASS")
		contains(t, "the target's secret", r.cli(s, "app", "app-secret", "PING\n"), "WRONGPASS")
		contains(t, "another user", r.cli(s, "default", r.ticket("s1"), "PING\n"), "another user")
		contains(t, "audited", r.audited(), "identity")
	})
}

func TestNativeRedis_WhatAClientMayDoWithAnAccountThatWrites(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_write")
		c := r.respConnect()
		ticket := r.ticket("s1")
		// A driver asks for version 3 first, and shows its ticket again when it is refused.
		contains(t, "before the ticket", c.ask("GET", "a"), "-NOAUTH")
		contains(t, "version 3", c.ask("HELLO", "3", "AUTH", "app", ticket, "SETNAME", "x"), "-NOPROTO")
		contains(t, "version 2", c.ask("HELLO", "2", "AUTH", "app", ticket), "[server ", "proto :2", "mode standalone")
		for _, words := range [][]string{{"CLIENT", "SETINFO", "LIB-NAME", "x"}, {"CLIENT", "SETNAME", "me"}, {"SET", "k", "a\r\n\x00b"}, {"MULTI"}} {
			if got := c.ask(words...); got != "+OK" {
				t.Errorf("%q: %s", words, got)
			}
		}
		// A series in one packet is answered in its order.
		c.say(respCommand("INCR", "n") + respCommand("INCR", "n") + respCommand("EXEC") + respCommand("GET", "k") + respCommand("LPUSH", "k", "x") + respCommand("MGET", "k", "none"))
		var got []string
		for range 6 {
			got = append(got, c.reply())
		}
		if want := []string{"+QUEUED", "+QUEUED", "[:1 :2]", "a\r\n\x00b", "-WRONGTYPE Operation against a key holding the wrong kind of value", "[a\r\n\x00b $-1]"}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%q", got)
		}
		contains(t, "recorded", r.entries(), `SET k "a\r\n\x00b" | outcome ok | MULTI | outcome ok | INCR n | outcome ok | INCR n | outcome ok | EXEC | outcome ok`, "LPUSH k x | outcome error")
		// What takes the connection away, and what would put a secret in the record.
		for _, words := range [][]string{{"MONITOR"}, {"SUBSCRIBE", "c"}, {"BLPOP", "k", "0"}, {"CLIENT", "REPLY", "OFF"}, {"RESET"}, {"XREAD", "BLOCK", "0", "STREAMS", "s", "$"}} {
			contains(t, words[0], c.ask(words...), "-ERR this command is refused by the bastion")
		}
		contains(t, "another account", c.ask("AUTH", "app", "a-secret-typed"), "-ERR this connection has its account")
		contains(t, "another account", c.ask("HELLO", "2", "AUTH", "app", "a-secret-typed"), "-ERR this connection has its account")
		contains(t, "version 3, later", c.ask("HELLO", "3"), "-NOPROTO")
		contains(t, "itself", c.ask("HELLO", "2", "SETNAME", "AUTH"), "proto :2")
		if strings.Contains(r.entries(), "a-secret-typed") || strings.Contains(r.entries(), ticket) || s.Ran(t, "a-secret-typed") != 0 {
			t.Fatal("a secret was recorded, or sent")
		}
		// It chooses its database, and comes back.
		for _, words := range [][]string{{"SELECT", "3"}, {"SET", "there", "1"}, {"SELECT", "0"}} {
			c.ask(words...)
		}
		contains(t, "back in its database", c.ask("GET", "there"), "$-1")
		if got := c.ask("QUIT"); got != "+OK" || c.reply() != "EOF" {
			t.Errorf("QUIT: %s", got)
		}
	})
}

func TestNativeRedis_NothingButATicketInTLSOpens(t *testing.T) {
	redistest.Each(t, redisServers[:min(1, len(redisServers))], func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_only")
		clear, err := net.Dial("tcp", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer clear.Close()
		ticket := r.ticket("s1")
		_ = clear.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(clear, respCommand("AUTH", "app", ticket))
		if said, _ := io.ReadAll(clear); bytes.Contains(said, []byte("OK")) {
			t.Fatalf("a ticket was taken in clear: %q", said)
		}
		if got := r.respConnect().ask("AUTH", "app", ticket); got != "+OK" {
			t.Errorf("it was looked at: %s", got)
		}
		for name, raw := range map[string]string{
			"an inline command": "AUTH app x\r\n", "too many words": "*9\r\n", "a long ticket": "*3\r\n$4\r\nAUTH\r\n$3\r\napp\r\n$2000\r\n", "a long number": "*" + strings.Repeat("1", 40),
		} {
			c := r.respConnect()
			c.say(raw)
			if got := c.reply(); !strings.HasPrefix(got, "-ERR") || c.reply() != "EOF" {
				t.Errorf("%s: %s", name, got)
			}
		}
		c := r.respConnect()
		for range maxRedisGreetings {
			c.ask("PING")
		}
		if got := c.reply(); got != "EOF" {
			t.Errorf("a client may knock without end: %s", got)
		}
		// Of the same session, for another door.
		token, err := r.pending.Register(domain.PendingSession{SessionID: "s2", ActorID: "alice", Protocol: "postgresql", Native: true, ScopeToken: []byte("scope"), ExpiresAt: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		contains(t, "another engine's ticket", r.respConnect().ask("AUTH", "app", token), "-WRONGPASS")
		r.p.other.TLSCertificateSHA256 = strings.Repeat("ab", 32)
		contains(t, "another certificate", r.respConnect().ask("AUTH", "app", r.ticket("s3")), "pin_mismatch")
	})
}

func TestNativeServer_ServesNoOtherEngine(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = listener.Close() // served by mistake, it would say something else
	if err := NewNativeServer(nil, nil, tls.Certificate{}).Serve(t.Context(), "oracle", listener); err == nil || !strings.Contains(err.Error(), "oracle") {
		t.Errorf("%v", err)
	}
}

func TestNativeRedis_WithoutARecorderNothingRunsAndNothingIsShown(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_write")
		c, other := r.respOpen("s1"), r.respOpen("s1")
		r.p.set(true)
		contains(t, "without a recorder", c.ask("SET", "must-not-reach", "1"), "can no longer be recorded")
		contains(t, "the other connection of the session", other.reply(), "can no longer be recorded")
		if s.Ran(t, "must-not-reach") != 0 {
			t.Fatal("a command nobody recorded reached the target")
		}
		r.p.set(false)
		c = r.respOpen("s2")
		c.ask("SET", "k", "not-to-be-shown")
		c.ask("MULTI")
		c.ask("DEBUG", "SLEEP", "1")
		c.ask("GET", "k")
		c.say(respCommand("EXEC"))
		waitFor(t, "EXEC to be recorded", func() bool { return strings.HasSuffix(r.entries(), "EXEC") })
		r.p.set(true)
		if got := c.reply(); strings.Contains(got, "not-to-be-shown") || !strings.Contains(got, "can no longer be recorded") {
			t.Fatalf("%q", got)
		}
	})
}

func TestNativeRedis_TheEndOfTheSessionEndsWhatRuns(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_write")
		c := r.respOpen("s1")
		c.say(respCommand("DEBUG", "SLEEP", "3"))
		waitFor(t, "the command to be recorded", func() bool { return strings.HasSuffix(r.entries(), "DEBUG SLEEP 3") })
		started, rec := time.Now(), httptest.NewRecorder()
		r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"s1","ttl_seconds":300}`)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections_cut":1`) || time.Since(started) > 2*time.Second {
			t.Fatalf("%d %s after %s", rec.Code, rec.Body, time.Since(started))
		}
		contains(t, "the client", c.reply(), "the session was ended")
		contains(t, "recorded", r.entries(), "DEBUG SLEEP 3 | outcome unknown")
	})
}

func TestNativeRedis_ItsBounds(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		r := newRedisRig(t, s, "read_write")
		c := r.respOpen("s1")
		c.ask("SETRANGE", "large", strconv.Itoa(17<<20), "x")
		contains(t, "a large reply", c.ask("GET", "large"), "larger than what the bastion returns")
		if got := c.ask("GETRANGE", "large", "0", strconv.Itoa(5<<20)); len(got) != 5<<20+1 {
			t.Errorf("a reply within the bounds: %d bytes", len(got))
		}
		before := r.entries()
		contains(t, "a long command", c.ask("SET", "too-long", strings.Repeat("a", 256<<10)), "longer than what the bastion records")
		contains(t, "one that is long once written", c.ask("SET", "too-long", strings.Repeat("\x00", 100<<10)), "longer than what the bastion records")
		contains(t, "one of many words", c.ask(append([]string{"DEL"}, make([]string, 60000)...)...), ":0")
		if got := strings.TrimPrefix(r.entries(), before); strings.Contains(got, "SET") || s.Ran(t, "too-long") != 0 {
			t.Error("a command that cannot be recorded was sent")
		}
		for range domain.MaxSessionStatements {
			r.budgets.Spend("s1", 0)
		}
		contains(t, "too many", c.ask("PING"), "as many commands as it may")
		c.say("*1\r\n$2000000\r\n")
		if got := c.reply(); !strings.Contains(got, "malformed") || c.reply() != "EOF" {
			t.Errorf("a command without bound: %s", got)
		}

		r.settings.MaxTimeout = 300 * time.Millisecond
		contains(t, "a command that lasts", r.respOpen("s3").ask("DEBUG", "SLEEP", "2"), "longer than the bastion allows")
		contains(t, "recorded", r.entries(), "DEBUG SLEEP 2 | outcome unknown")
		waitFor(t, "the server to answer again", func() bool { return s.Admin(t, "PING") == "PONG" })
		r.settings.MaxTimeout = time.Minute
		r.settings.IdleTransaction = 300 * time.Millisecond
		idle := r.respOpen("s2")
		idle.ask("MULTI")
		contains(t, "a transaction left open", idle.reply(), "left open too long")
		contains(t, "recorded", r.entries(), "MULTI | outcome ok | DISCARD | outcome ok")
	})
}
