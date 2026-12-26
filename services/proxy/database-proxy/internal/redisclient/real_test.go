package redisclient

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/redistest"
)

var servers []*redistest.Server

func TestMain(m *testing.M) { os.Exit(redistest.Main(m, &servers)) }

var wide = Limits{Values: 4000, Bytes: 4 << 20, CellBytes: 64 << 10}

func config(t testing.TB, s *redistest.Server, user string) Config {
	t.Helper()
	pinned, err := tlspin.ServerConfig(s.Fingerprint, s.Roots, redistest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Address: s.Addr, User: user, TLS: pinned, Dial: (&net.Dialer{}).DialContext}
}

func dial(t testing.TB, cfg Config, password string) (*Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Open(ctx, cfg, []byte(password))
	if err == nil {
		t.Cleanup(c.Close)
	}
	return c, err
}

func open(t testing.TB, s *redistest.Server) *Conn {
	t.Helper()
	c, err := dial(t, config(t, s, "app"), "app-secret")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func run(t testing.TB, c *Conn, words ...string) *Reply {
	t.Helper()
	r, err := c.Do(context.Background(), command(words...), wide)
	if err != nil {
		t.Fatalf("%q: %v", words, err)
	}
	return r
}

func TestReal_AnAccountOpensItsDatabase(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		cfg := config(t, s, "app")
		cfg.Database = 3
		c, err := dial(t, cfg, "app-secret")
		if err != nil {
			t.Fatal(err)
		}
		run(t, c, "SET", "k", "in 3")
		if got := s.Admin(t, "-n", "3", "GET", "k"); got != "in 3" || s.Admin(t, "EXISTS", "k") != "0" {
			t.Fatalf("written elsewhere: %q", got)
		}
		if !strings.Contains(c.ServerVersion(), "7.") {
			t.Fatalf("version %q", c.ServerVersion())
		}
		if _, err := dial(t, config(t, s, "app"), "wrong"); !errors.Is(err, ErrAuthFailed) {
			t.Errorf("another password: %v", err)
		}
		if _, err := dial(t, config(t, s, "nobody"), "app-secret"); !errors.Is(err, ErrAuthFailed) {
			t.Errorf("another account: %v", err)
		}
		if _, err := dial(t, config(t, s, "reader"), "app-secret"); err != nil {
			t.Errorf("an account that only reads: %v", err)
		}
		cfg.User = "reader" // may not choose a database
		var server *ServerError
		if _, err := dial(t, cfg, "app-secret"); !errors.As(err, &server) || server.Code != "NOPERM" {
			t.Errorf("a database it may not choose: %v", err)
		}
		cfg.User, cfg.Database = "app", 99
		if _, err := dial(t, cfg, "app-secret"); !errors.As(err, &server) {
			t.Errorf("a database that does not exist: %v", err)
		}
	})
}

// lateWriter writes its first command after the server has left.
type lateWriter struct {
	net.Conn
	writes int
}

func (c *lateWriter) Write(b []byte) (int, error) {
	if c.writes++; c.writes == 3 {
		time.Sleep(20 * time.Millisecond)
		_, _ = c.Conn.Write([]byte{0}) // answered by a reset
		time.Sleep(20 * time.Millisecond)
	}
	return c.Conn.Write(b)
}

func TestReal_AServerThatWantsCertificatesSaysSo(t *testing.T) {
	if len(servers) == 0 {
		t.Skip("no Redis nor Valkey programs on this machine")
	}
	for _, flavour := range []string{redistest.Redis, redistest.Valkey} {
		s, err := redistest.Start(flavour, "--tls-auth-clients", "yes")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Stop()
		// It says so after the handshake, sometimes before the first command is written: both read the same.
		for i := range 20 {
			cfg, late := config(t, s, "default"), i%2 == 1
			if late {
				cfg.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
					conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
					return &lateWriter{Conn: conn}, err
				}
			}
			if _, err := dial(t, cfg, "any"); !errors.Is(err, ErrAuthMethod) {
				t.Errorf("%s, late: %t: %v", flavour, late, err)
			}
		}
	}
}

func TestReal_EveryByteComesBack(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		c := open(t, s)
		for _, value := range []string{"", "é<b>", "two\nlines", "\x00\xff", "\r\n+OK\r\n", strings.Repeat("x", 64<<10), "18446744073709551615"} {
			run(t, c, "SET", "k\x00 "+value[:min(len(value), 9)], value)
			r := run(t, c, "GET", "k\x00 "+value[:min(len(value), 9)])
			got := r.Text
			if r.Quoted {
				args, err := Split("GET " + r.Text)
				if err != nil {
					t.Fatal(err)
				}
				got = string(args[1])
			}
			if got != value || r.Cut || r.Truncated {
				t.Errorf("%q came back %q", value, got)
			}
		}
	})
}

func TestReal_AnErrorKeepsTheConnection(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		c := open(t, s)
		run(t, c, "RPUSH", "l", "a")
		var server *ServerError
		if _, err := c.Do(context.Background(), command("GET", "l"), wide); !errors.As(err, &server) || server.Code != "WRONGTYPE" || c.Broken() {
			t.Fatalf("err = %v", err)
		}
		if _, err := c.Do(context.Background(), command("NOSUCH"), wide); !errors.As(err, &server) || server.Code != "ERR" {
			t.Fatalf("err = %v", err)
		}
		run(t, c, "PING")
	})
}

// A write cut while it is on its way ran once, or not at all: it is never sent again.
func TestReal_AWriteCutOnItsWayIsNotReplayed(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		c := open(t, s)
		script := "redis.call('INCR', 'counter') local n = 0 while n < 60000000 do n = n + 1 end return n"
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		started := time.Now()
		if _, err := c.Do(ctx, command("EVAL", script, "0"), wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Fatalf("err = %v, broken %t", err, c.Broken())
		}
		if took := time.Since(started); took > time.Second {
			t.Fatalf("left after %s", took)
		}
		if n := s.Admin(t, "GET", "counter"); n != "1" {
			t.Fatalf("it ran %q times", n)
		}

		// The target ends the connection itself.
		c = open(t, s)
		run(t, c, "SET", "counter", "0")
		s.Admin(t, "CLIENT", "KILL", "TYPE", "normal", "SKIPME", "yes")
		if _, err := c.Do(context.Background(), command("INCR", "counter"), wide); !errors.Is(err, ErrConnectionLost) {
			t.Fatalf("err = %v", err)
		}
		if n := s.Admin(t, "GET", "counter"); n != "0" {
			t.Fatalf("%q", n)
		}
	})
}

func TestReal_ALateStopDoesNotFallOnWhatFollows(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		c := open(t, s)
		for i := range 200 {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i)*5*time.Microsecond)
			_, err := c.Do(ctx, command("PING"), wide)
			cancel()
			if c.Broken() {
				if err == nil {
					t.Fatal("broken, and no error")
				}
				c = open(t, s)
			}
			run(t, c, "PING")
		}
	})
}

// The environment and the files of the process change nothing (ADR-0237 §17).
func TestReal_TheEnvironmentIsNotRead(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".redisclirc"), []byte(":set noauth\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"HOME": home, "REDISCLI_AUTH": "wrong", "REDISCLI_RCFILE": filepath.Join(home, ".redisclirc"), "REDIS_URL": "redis://192.0.2.1", "REDIS_HOST": "192.0.2.1", "VALKEYCLI_AUTH": "wrong"} {
			t.Setenv(name, value)
		}
		if r := run(t, open(t, s), "ACL", "WHOAMI"); r.Text != "app" {
			t.Fatalf("%+v", r)
		}
	})
}
