package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
	"github.com/openbastion/openbastion/pkg/workbench/redistest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
)

var redisServers []*redistest.Server

type withRedis struct{ m interface{ Run() int } }

func (w withRedis) Run() int { return redistest.Main(w.m, &redisServers) }

func openRedis(t testing.TB, s *redistest.Server, user string, change func(*proxycore.Fetched)) (Connection, error) {
	t.Helper()
	fetched := proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr, TargetUser: user, TargetDatabase: "0", DatabaseMode: ReadOnly,
		TLSCertificateSHA256: s.Fingerprint, TargetDomain: redistest.ServerName}
	if change != nil {
		change(&fetched)
	}
	cred, err := proxycore.NewCredentialFetcher(vault{fetched}, "database-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	return (&Redis{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext, Timeout: 3 * time.Second}).Open(context.Background(), cred)
}

func connectRedis(t testing.TB, s *redistest.Server, user string, change func(*proxycore.Fetched)) Connection {
	t.Helper()
	c, err := openRedis(t, s, user, change)
	if err != nil {
		t.Fatalf("%v: %v", err, errors.Unwrap(err))
	}
	t.Cleanup(c.Close)
	return c
}

// ask runs a command and writes its answer on lines, with "-" for no value.
func ask(t testing.TB, c Connection, command string) string {
	t.Helper()
	a := c.Execute(context.Background(), command, limits)
	if a.State != StateOK {
		return a.State + " " + a.Code
	}
	return lines(a)
}

func lines(a Answer) string {
	var out []string
	if a.Tag != "" {
		out = append(out, a.Tag)
	}
	for _, row := range a.Rows {
		var cells []string
		for _, cell := range row {
			if cell.Null {
				cell.Text = "-"
			}
			cells = append(cells, cell.Text)
		}
		out = append(out, strings.Join(cells, "|"))
	}
	return strings.Join(out, "\n")
}

func TestRedis_ReadOnlyReads(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		s.Admin(t, "SET", "s", "é")
		s.Admin(t, "HSET", "h", "f", "v")
		s.Admin(t, "XADD", "x", "1-1", "a", "1", "b", "2")
		c := connectRedis(t, s, "reader", nil)
		for command, want := range map[string]string{
			"get s": "é", "GET none": "-", "mget s none": "é\n-", "HGETALL h": "f|v", "strlen s": "2", "TYPE h": "hash", "PTTL s": "-1",
			"XREAD COUNT 1 STREAMS x 0":   "1.1|string|x\n1.2.1.1|string|1-1\n1.2.1.2.1|string|a\n1.2.1.2.2|string|1\n1.2.1.2.3|string|b\n1.2.1.2.4|string|2",
			"XRANGE x - +":                "1-1|a|1\n1-1|b|2",
			"OBJECT encoding h":           "listpack",
			"XREAD STREAMS BLOCK x 0 0-0": "1.1|string|x\n1.2.1.1|string|1-1\n1.2.1.2.1|string|a\n1.2.1.2.2|string|1\n1.2.1.2.3|string|b\n1.2.1.2.4|string|2", // a key named BLOCK
		} {
			if got := ask(t, c, command); got != want {
				t.Errorf("%s: %q, want %q", command, got, want)
			}
		}
	})
}

// What a read_only account may run is held here, and does not come from the rights of the account.
func TestRedis_ReadOnlyWritesNothingWhateverTheAccount(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		s.Admin(t, "SET", "k", "1")
		before := s.Ran(t, `"FLUSHALL"`) // the harness empties the server
		c := connectRedis(t, s, "app", nil)
		for _, command := range []string{"SET k 2", "set k 2", "  Set k 2", `"SET" k 2`, `"\x53ET" k 2`, "DEL k", "FLUSHALL", "GETDEL k", "GETEX k EX 1", "INCR k", "EVAL \"return redis.call('SET','k','2')\" 0", "EVAL_RO \"return 1\" 0", "FCALL f 0",
			"KEYS *", "SORT k STORE l", "BITFIELD k GET u8 0", "PFCOUNT k", "TOUCH k", "MULTI", "EXEC", "SELECT 1", "CONFIG GET requirepass", "CONFIG SET maxmemory 1", "ACL LIST", "OBJECT", "OBJECT HELP", "MEMORY PURGE", "XINFO HELP",
			"CLIENT LIST", "DEBUG SLEEP 0", "SCRIPT LOAD x", "GEORADIUS k 1 1 1 m STORE l", "XREADGROUP GROUP g c STREAMS k >", "GET|k", "OBJECT|ENCODING k", "XINFO|STREAM"} {
			if got := ask(t, c, command); got != "refused not_a_read" {
				t.Errorf("%s: %s", command, got)
			}
		}
		if s.Admin(t, "GET", "k") != "1" || s.Admin(t, "DBSIZE") != "1" {
			t.Fatal("something was written")
		}
		if n := s.Ran(t, `"FLUSHALL"`); n != before {
			t.Fatal("a refused command left")
		}
	})
}

// The lists are held against what the servers say of their own commands.
func TestRedis_TheListsAreThoseOfTheServers(t *testing.T) {
	const fields = 10
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		c := connectRedis(t, s, "app", func(f *proxycore.Fetched) { f.DatabaseMode = ReadWrite }).(*redis)
		r, err := c.conn.Do(context.Background(), [][]byte{[]byte("COMMAND")}, redisclient.Limits{Values: 1 << 20, Bytes: 64 << 20, CellBytes: 1 << 10})
		if err != nil || r.Truncated {
			t.Fatal(err)
		}
		flags := map[string][]string{}
		note := func(v redisclient.Value) {
			var all []string
			for _, flag := range v.Items[2].Items {
				all = append(all, flag.Text)
			}
			flags[strings.ToUpper(v.Items[0].Text)] = all
		}
		for _, v := range r.Items {
			note(v)
			if len(v.Items) != fields {
				t.Fatalf("COMMAND says %d fields", len(v.Items))
			}
			for _, sub := range v.Items[9].Items {
				note(sub)
			}
		}
		later := names("HTTL HPTTL HEXPIRETIME HPEXPIRETIME") // of Redis 7.4 and Valkey 9
		harmless := names("INFO PING TIME")                   // which the servers do not call reads
		for name := range redisReads {
			if later[name] {
				continue
			}
			if has, known := flags[name]; !known || !slices.Contains(has, "readonly") && !harmless[name] || slices.Contains(has, "write") {
				t.Errorf("%s is let through, and the server says %v (%t)", name, has, known)
			}
		}
		left := names("KEYS EVAL_RO EVALSHA_RO FCALL_RO LOLWUT TOUCH PFCOUNT")
		for name, has := range flags {
			switch {
			case slices.Contains(has, "readonly") && !redisReads[name] && !left[name]:
				t.Errorf("%s reads, and is neither let through nor set aside", name)
			case slices.Contains(has, "blocking") && !redisRefused[name] && name != "XREAD" && name != "XREADGROUP":
				t.Errorf("%s waits, and is not refused", name)
			case strings.HasSuffix(name, "SUBSCRIBE") && !redisRefused[name]:
				t.Errorf("%s is not refused", name)
			}
		}
		for name := range redisRefused {
			if _, known := flags[name]; !known && !(name == "WAITAOF" && s.Flavour == redistest.Redis) {
				t.Errorf("%s is not a command", name)
			}
		}
	})
}

func TestRedis_WhatTakesTheConnectionAwayNeverLeaves(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		c := connectRedis(t, s, "app", writes)
		commands := []string{"XREAD BLOCK 0 STREAMS x $", "xread count 1 block 0 streams x $", "XREADGROUP GROUP STREAMS c BLOCK 0 STREAMS x >", "XREADGROUP COUNT 1 NOACK BLOCK 0 GROUP g c STREAMS x >",
			"client reply off", "CLIENT REPLY SKIP", "AUTH reader app-secret", "HELLO 3"}
		for _, name := range slices.Sorted(maps.Keys(redisRefused)) {
			commands = append(commands, strings.ReplaceAll(name, "|", " ")+" a b")
		}
		for _, command := range commands {
			if got := ask(t, c, command); got != "refused command_refused" {
				t.Errorf("%s: %s", command, got)
			}
		}
		for command, want := range map[string]string{"XREADGROUP GROUP BLOCK c STREAMS x >": "error NOGROUP", "CLIENT GETNAME": "-", "PING": "PONG"} {
			if got := ask(t, c, command); got != want {
				t.Errorf("%s: %s", command, got)
			}
		}
	})
}

func TestRedis_ReadWriteWritesAndSaysIt(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		c := connectRedis(t, s, "app", writes)
		for _, step := range [][3]string{
			{"SET k 'a b'", "OK", "idle"}, {`HSET h "f\x00" v`, "1", "idle"}, {"MULTI", "OK", "open"}, {"INCR h", "QUEUED", "open"}, {"GET k", "QUEUED", "open"}, {"MULTI", "error ERR", "open"},
			{"EXEC", "1|error|WRONGTYPE Operation against a key holding the wrong kind of value\n2|string|a b", "idle"},
			{"MULTI", "OK", "open"}, {"NOSUCH", "error ERR", "failed"}, {"EXEC", "error EXECABORT", "idle"},
			{"MULTI", "OK", "open"}, {"SET k gone", "QUEUED", "open"}, {"DISCARD", "OK", "idle"}, {"DISCARD", "error ERR", "idle"}, {"GET k", "a b", "idle"},
			{"EVAL 'return {1,{2,{}},false}' 0", "1|integer|1\n2.1|integer|2\n2.2|list|\n3|nil|-", "idle"}, {"CONFIG GET save", "save|", "idle"}, {"SELECT 1", "OK", "idle"}, {"DBSIZE", "0", "idle"},
			{"GET a\nDEL k", "refused invalid_statement", "idle"}, {`GET "a`, "refused invalid_statement", "idle"},
		} {
			if got := ask(t, c, step[0]); got != step[1] || c.Transaction() != step[2] {
				t.Errorf("%s: %q %s, want %q %s", step[0], got, c.Transaction(), step[1], step[2])
			}
		}
		if s.Admin(t, "EXISTS", "k") != "1" {
			t.Error("a second line ran")
		}
	})
}

func TestRedis_AStoppedCommand(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		slow := func(c Connection, command string) Answer {
			// The server does nothing else meanwhile: a read waits as a write does.
			busy := connectRedis(t, s, "app", writes)
			var wait sync.WaitGroup
			wait.Go(func() { busy.Execute(context.Background(), "DEBUG SLEEP 0.6", limits) })
			t.Cleanup(wait.Wait) // before its connection is closed
			time.Sleep(100 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			return c.Execute(ctx, command, limits)
		}
		c := connectRedis(t, s, "app", writes)
		if a := slow(c, "GET k"); a.State != StateCancelled || a.Code != "connection_closed" || !c.Lost() {
			t.Fatalf("a read: %+v", a)
		}
		c = connectRedis(t, s, "app", writes)
		before := s.Ran(t, `"INCR"`)
		if a := slow(c, "INCR k"); a.State != StateUnknown || a.Code != "connection_lost" || !c.Lost() {
			t.Fatalf("a write: %+v", a)
		}
		time.Sleep(600 * time.Millisecond)
		if n := s.Ran(t, `"INCR"`); n > before+1 {
			t.Fatalf("it ran %d times", n-before)
		}
		if a := c.Execute(context.Background(), "INCR k", limits); a.State != StateRefused || a.Code != "connection_lost" {
			t.Fatalf("after: %+v", a)
		}
		c = connectRedis(t, s, "app", writes)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if a := c.Execute(ctx, "INCR k", limits); a.State != StateRefused || a.Code != "not_sent" || c.Lost() {
			t.Fatalf("stopped before it left: %+v", a)
		}
	})
}

func TestRedis_AResultIsBounded(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		c := connectRedis(t, s, "app", writes)
		ask(t, c, `EVAL "for i = 1, 5000 do redis.call('RPUSH', 'l', i) redis.call('HSET', 'h', i, i) redis.call('XADD', 'x', '1-' .. i, 'a', '1', 'b', '2') end" 0`)
		for command, affected := range map[string]int64{"LRANGE l 0 -1": 5000, "HGETALL h": 5000, "XRANGE x - +": 5000, "XREAD STREAMS x 0": 1} {
			if a := c.Execute(context.Background(), command, limits); len(a.Rows) != limits.Rows || !a.Truncated || a.Affected != affected {
				t.Errorf("%s: %d rows, truncated %t, %d", command, len(a.Rows), a.Truncated, a.Affected)
			}
		}
		if a := c.Execute(context.Background(), "LRANGE l 0 99", limits); len(a.Rows) != 100 || a.Truncated {
			t.Errorf("%d rows, truncated %t", len(a.Rows), a.Truncated)
		}
		if a := c.Execute(context.Background(), "LRANGE l 0 -1", Limits{Rows: 1000, Bytes: 60, CellBytes: 10}); !a.Truncated || len(a.Rows) != 13 {
			t.Errorf("%d rows", len(a.Rows))
		}
		ask(t, c, "SETRANGE big 100000 x")
		if a := c.Execute(context.Background(), "GET big", limits); !a.Rows[0][0].Cut || !a.Rows[0][0].Quoted || len(a.Rows[0][0].Text) > limits.CellBytes+1 {
			t.Errorf("a large value: %+v", a.Rows[0][0])
		}
	})
}

func TestRedis_OpensOnlyWhatIsProven(t *testing.T) {
	_, _, roots, fingerprint, err := pgtest.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		for name, c := range map[string]struct {
			change func(*proxycore.Fetched)
			want   string
		}{
			"another certificate":  {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = fingerprint }, CodePinMismatch},
			"another name":         {func(f *proxycore.Fetched) { f.TargetDomain = "other.internal" }, CodePinMismatch},
			"no certificate":       {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = "" }, CodeConfiguration},
			"another password":     {func(f *proxycore.Fetched) { f.Material = []byte("wrong") }, CodeAuthFailed},
			"no mode":              {func(f *proxycore.Fetched) { f.DatabaseMode = "" }, CodeConfiguration},
			"no database":          {func(f *proxycore.Fetched) { f.TargetDatabase = "" }, CodeConfiguration},
			"a name of a database": {func(f *proxycore.Fetched) { f.TargetDatabase = "-1" }, CodeConfiguration},
			"no such database":     {func(f *proxycore.Fetched) { f.TargetDatabase = "4000" }, CodeTargetError},
			"nobody there":         {func(f *proxycore.Fetched) { f.TargetHost = "127.0.0.1:1" }, CodeUnreachable},
		} {
			_, err := openRedis(t, s, "app", c.change)
			var failed *proxycore.ScreenFailure
			if !errors.As(err, &failed) || failed.Code != c.want {
				t.Errorf("%s: %v, want %s", name, err, c.want)
			} else if strings.Contains(fmt.Sprintf("%v %v", err, errors.Unwrap(err)), "app-secret") {
				t.Errorf("%s: the error says the secret", name)
			}
		}
		cred, err := proxycore.NewCredentialFetcher(vault{proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr, TargetUser: "app", TargetDatabase: "0", DatabaseMode: ReadOnly,
			TLSCertificateSHA256: s.Fingerprint, TargetDomain: redistest.ServerName}}, "database-proxy").Fetch(context.Background(), "scope")
		if err != nil {
			t.Fatal(err)
		}
		var failed *proxycore.ScreenFailure
		if _, err := (&Redis{Roots: roots, Dial: (&net.Dialer{}).DialContext}).Open(context.Background(), cred); !errors.As(err, &failed) || failed.Code != CodePinMismatch {
			t.Errorf("another authority: %v", err)
		}
		if _, err := (&Redis{Roots: s.Roots, Dial: (&targetdial.Dialer{}).DialContext}).Open(context.Background(), cred); !errors.As(err, &failed) || failed.Code != CodeAddressRefused {
			t.Errorf("an address the installation refuses: %v", err)
		}
	})
}

func look(t *testing.T, c Connection, r workbench.Request) (string, Answer) {
	t.Helper()
	statement := c.Explore(r)
	if statement == "" {
		t.Fatalf("%+v is not read", r)
	}
	a := c.Execute(context.Background(), statement, Limits{Rows: 1000, Bytes: 4 << 20, CellBytes: workbench.MaxCellBytes})
	if a.State != StateOK {
		t.Fatalf("%s: %+v %+v", statement, a, a.Failure)
	}
	return lines(a), a
}

func TestRedisExplore_KeysByPrefix(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		s.Admin(t, "EVAL", "for i = 1, 3000 do redis.call('SET', 'user:' .. i, i) end redis.call('SET', 'a*b[c]?\\\\d', 1) redis.call('SET', 'axb', 1) redis.call('SET', 'a*b[c]?\\\\d\\0é e', 1)", "0")
		c := connectRedis(t, s, "reader", nil)
		all := func(prefix string) map[string]bool {
			found, cursor := map[string]bool{}, ""
			for range 100 {
				_, a := look(t, c, workbench.Request{What: workbench.ExploreKeys, Prefix: prefix, Cursor: cursor})
				if a.Truncated || len(a.Columns) != 1 || a.Columns[0].Name != "key" {
					t.Fatalf("%+v", a)
				}
				for _, row := range a.Rows {
					key := row[0].Text
					if !row[0].Quoted {
						key = redisclient.Quote([]byte(key))
					}
					found[key] = true
				}
				if cursor = a.Next; cursor == "" {
					return found
				}
			}
			t.Fatal("the scan does not end")
			return nil
		}
		if n := len(all("")); n != 3003 {
			t.Errorf("%d keys", n)
		}
		if n := len(all("user:29")); n != 111 {
			t.Errorf("%d keys", n)
		}
		got := slices.Sorted(maps.Keys(all(`a*b[c]?\d`)))
		if want := []string{`"a*b[c]?\\d"`, `"a*b[c]?\\d\x00é e"`}; !slices.Equal(got, want) {
			t.Fatalf("%q", got)
		}
		for _, key := range got { // what is shown of a key names it
			if kind, _ := look(t, c, workbench.Request{What: workbench.ExploreKeyType, Key: key}); kind != "string" {
				t.Errorf("%s: %s", key, kind)
			}
		}
	})
}

func TestRedisExplore_AViewForEachType(t *testing.T) {
	redistest.Each(t, redisServers, func(t *testing.T, s *redistest.Server) {
		for _, command := range [][]string{{"SET", "string", "é"}, {"HSET", "hash", "f", "v", "f2", "v2"}, {"RPUSH", "list", "a", "b"}, {"SADD", "set", "m"}, {"ZADD", "zset", "1.5", "m", "2", "n"}, {"XADD", "stream", "1-1", "a", "1", "b", "2"},
			{"XADD", "stream", "1-2", "c", "3"}, {"SET", "", "no name"}, {"PEXPIRE", "string", "100000"}} {
			s.Admin(t, command...)
		}
		s.Admin(t, "EVAL", "for i = 0, 249 do redis.call('RPUSH', 'long', i) redis.call('XADD', 'longer', '5-' .. (i + 1), 'i', i) end redis.call('SET', 'big', string.rep('x', 70000))", "0")
		c := connectRedis(t, s, "reader", nil)
		value := func(key, kind, cursor string) (string, Answer) {
			return look(t, c, workbench.Request{What: workbench.ExploreKeyValue, Key: key, Kind: kind, Cursor: cursor})
		}
		for kind, want := range map[string]string{"string": "é", "hash": "f|v\nf2|v2", "list": "a\nb", "set": "m", "zset": "m|1.5\nn|2", "stream": "1-2|c|3\n1-1|a|1\n1-1|b|2"} {
			if got, _ := look(t, c, workbench.Request{What: workbench.ExploreKeyType, Key: kind}); got != kind {
				t.Errorf("%s is a %s", kind, got)
			}
			if got, a := value(kind, kind, ""); got != want || a.Next != "" {
				t.Errorf("%s: %q, next %q", kind, got, a.Next)
			}
		}
		if got, _ := value(`""`, "string", ""); got != "no name" {
			t.Errorf("the key without a name: %q", got)
		}
		if got, _ := look(t, c, workbench.Request{What: workbench.ExploreKeyExpiry, Key: "string"}); len(got) < 5 {
			t.Errorf("expiry %q", got)
		}
		if _, a := value("big", "string", ""); !a.Rows[0][0].Cut || len(a.Rows[0][0].Text) != workbench.MaxCellBytes {
			t.Errorf("a large value: %d bytes", len(a.Rows[0][0].Text))
		}
		if got, _ := value("long", "list", "200"); !strings.HasPrefix(got, "200\n") || !strings.HasSuffix(got, "\n249") {
			t.Errorf("the last page of a list: %q", got)
		}
		if got, _ := value("longer", "stream", "5-151"); !strings.HasPrefix(got, "5-150|i|149\n") || !strings.HasSuffix(got, "\n5-51|i|50") {
			t.Errorf("a page of a stream: %q", got)
		}
		for name, r := range map[string]workbench.Request{"of relations": {What: workbench.ExploreSchemas}, "two words": {What: workbench.ExploreKeyType, Key: "a b"}, "not written as an argument": {What: workbench.ExploreKeyType, Key: `"a`},
			"no key": {What: workbench.ExploreKeyType}, "another type": {What: workbench.ExploreKeyValue, Key: "a", Kind: "module"}, "a rank that is not one": {What: workbench.ExploreKeyValue, Key: "a", Kind: "list", Cursor: "1-1"}} {
			if got := c.Explore(r); got != "" {
				t.Errorf("%s: %s", name, got)
			}
		}
		w := connectRedis(t, s, "app", writes)
		ask(t, w, "MULTI")
		if got := w.Explore(workbench.Request{What: workbench.ExploreKeys}); got != "" {
			t.Errorf("in a transaction: %s", got)
		}
		ask(t, w, "DISCARD")
		if got := w.Explore(workbench.Request{What: workbench.ExploreKeys}); got != "SCAN 0 COUNT 500" {
			t.Errorf("after it: %q", got)
		}
	})
}
