//go:build unix

package mtls_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// socketDir is a service's directory as a deployment makes it. Not t.TempDir: with the name of the
// test in it, the path would be longer than a socket's may be.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ob")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// listenOn is what INTERNAL_LISTEN=addresses means to rt.
func listenOn(t *testing.T, rt *mtls.Runtime, addresses string) mtls.Listen {
	t.Helper()
	t.Setenv("PORT", "")
	t.Setenv("INTERNAL_LISTEN", addresses)
	l, err := rt.ListenFromEnv("")
	must(t, err)
	return l
}

func (e *env) runtime(service string) *mtls.Runtime {
	e.t.Helper()
	rt, err := mtls.SetupWith(service, e.issue(service, pki.IssueOptions{}))
	must(e.t, err)
	return rt
}

// serveOn runs service on addresses, answering 200 to the Broker alone, and returns its listeners.
func serveOn(t *testing.T, rt *mtls.Runtime, addresses string) []net.Listener {
	t.Helper()
	listeners, err := listenOn(t, rt, addresses).Open()
	must(t, err)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") })
	srv := rt.Server("", h, []mtls.Rule{{Path: "/x", Callers: []string{mtls.SessionBroker}}, {Path: "/healthz", Callers: []string{mtls.Any}}})
	done := make(chan struct{})
	go func() { defer close(done); _ = rt.Serve(srv, listeners) }()
	t.Cleanup(func() { _ = srv.Close(); <-done })
	return listeners
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer ln.Close()
	return ln.Addr().String()
}

func upstream(t *testing.T, rt *mtls.Runtime, service, address string) mtls.Upstream {
	t.Helper()
	u, err := rt.Upstream(service, address)
	must(t, err)
	return u
}

// A socket changes how a service is reached and nothing of who may reach it: same certificates,
// same identities, same caller rules (ADR-0235).
func TestSocket_MutualTLSAndCallerRulesAreTheSame(t *testing.T) {
	e := newEnv(t)
	vault, broker := e.runtime(mtls.PasswordVault), e.runtime(mtls.SessionBroker)
	socket, port := filepath.Join(socketDir(t), "internal.sock"), freePort(t)
	serveOn(t, vault, "unix://"+socket+",tcp://"+port)

	for _, address := range []string{"unix://" + socket, "tcp://" + port, "https://" + port} {
		u := upstream(t, broker, mtls.PasswordVault, address)
		if status, body, err := get(u.Client, u.BaseURL+"/x"); err != nil || status != http.StatusOK || body != "ok" {
			t.Errorf("the Broker by %s: %d %q %v", address, status, body, err)
		}
		if u.Address != address {
			t.Errorf("the address to log is %q, want %q", u.Address, address)
		}
	}
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o660 {
		t.Errorf("the socket's mode: %v, %v; want 0660", info.Mode(), err)
	}

	audit := upstream(t, e.runtime(mtls.AuditService), mtls.PasswordVault, "unix://"+socket)
	if status, _, err := get(audit.Client, audit.BaseURL+"/x"); err != nil || status != http.StatusForbidden {
		t.Errorf("a caller the rules do not name: %d %v, want 403", status, err)
	}
	u := upstream(t, broker, mtls.PasswordVault, "unix://"+socket)
	if status, _, err := get(u.Client, "https://audit-service/x"); err == nil {
		t.Errorf("a client of the Vault reached another name: %d", status)
	}
	dial := func(cfg *tls.Config) *http.Client {
		return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			}}}
	}
	if status, _, err := get(dial(&tls.Config{RootCAs: e.pool()}), "https://password-vault/healthz"); err == nil {
		t.Errorf("a caller with no certificate got %d", status)
	}
	if status, _, err := get(dial(nil), "http://password-vault/healthz"); err == nil && status == http.StatusOK {
		t.Error("the socket answered plain HTTP")
	}
}

// Whoever puts a socket in the Vault's place still has to be the Vault.
func TestSocket_AnImpostorIsUnmasked(t *testing.T) {
	e := newEnv(t)
	socket := filepath.Join(socketDir(t), "internal.sock")
	// A certificate good for the Vault's name, held by the SSH Proxy: only the identity betrays it.
	impostor, err := mtls.SetupWith(mtls.SSHProxy, e.issue(mtls.SSHProxy, pki.IssueOptions{DNSNames: []string{mtls.PasswordVault}}))
	must(t, err)
	serveOn(t, impostor, "unix://"+socket)
	u := upstream(t, e.runtime(mtls.SessionBroker), mtls.PasswordVault, "unix://"+socket)
	if _, _, err := get(u.Client, u.BaseURL+"/healthz"); err == nil || !strings.Contains(err.Error(), `answered as "ssh-proxy"`) {
		t.Fatalf("the SSH Proxy in the Vault's place: %v", err)
	}
}

// deadSocket leaves at path what a killed process leaves: a socket nobody listens on.
func deadSocket(t *testing.T, path string) {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	must(t, err)
	ln.SetUnlinkOnClose(false)
	must(t, ln.Close())
}

func TestSocket_ADeadOneIsReplacedAndALiveOneIsNot(t *testing.T) {
	e := newEnv(t)
	vault := e.runtime(mtls.PasswordVault)
	socket := filepath.Join(socketDir(t), "internal.sock")
	deadSocket(t, socket)
	first := serveOn(t, vault, "unix://"+socket)

	if _, err := listenOn(t, vault, "unix://"+socket).Open(); err == nil || !strings.Contains(err.Error(), "another running instance") {
		t.Fatalf("a second instance took the socket of the first: %v", err)
	}
	u := upstream(t, e.runtime(mtls.SessionBroker), mtls.PasswordVault, "unix://"+socket)
	if status, _, err := get(u.Client, u.BaseURL+"/x"); err != nil || status != http.StatusOK {
		t.Fatalf("the first instance after the second tried: %d %v", status, err)
	}

	must(t, first[0].Close())
	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Errorf("a socket closed in order is still there: %v", err)
	}
	again, err := listenOn(t, vault, "unix://"+socket).Open()
	if err != nil {
		t.Fatalf("listening again after a close: %v", err)
	}
	_ = again[0].Close()
}

// What the service will not listen on; it says so, and opens nothing in its place.
func TestSocket_RefusesAPlaceItCannotTrust(t *testing.T) {
	vault := newEnv(t).runtime(mtls.PasswordVault)
	refused := func(name, socket, want string) {
		t.Helper()
		if ln, err := listenOn(t, vault, "unix://"+socket).Open(); err == nil {
			_ = ln[0].Close()
			t.Errorf("%s: listening", name)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	refused("no directory", filepath.Join(socketDir(t), "absent", "s"), "must exist")

	open := socketDir(t)
	must(t, os.Chmod(open, 0o777))
	refused("a directory anyone can write to", filepath.Join(open, "s"), "only its owner and group")
	must(t, os.Chmod(open, 0o1777))
	refused("the same, sticky as /tmp", filepath.Join(open, "s"), "only its owner and group")
	must(t, os.Chmod(open, 0o770))
	if ln, err := listenOn(t, vault, "unix://"+filepath.Join(open, "s")).Open(); err != nil {
		t.Errorf("a directory its group can write to: %v", err)
	} else {
		_ = ln[0].Close()
	}

	dir := socketDir(t)
	file := filepath.Join(dir, "file")
	must(t, os.WriteFile(file, []byte("kept"), 0o600))
	refused("a file", file, "not a socket")
	refused("a file, asked again: the lock was given back", file, "not a socket")
	if b, err := os.ReadFile(file); err != nil || string(b) != "kept" {
		t.Errorf("the file there was not left as it was: %q %v", b, err)
	}
	link, target := filepath.Join(dir, "link"), filepath.Join(dir, "target")
	deadSocket(t, target)
	must(t, os.Symlink(target, link))
	refused("a link to a socket", link, "not a socket")
	must(t, os.Symlink(file, filepath.Join(dir, "s.lock")))
	refused("a lock that is a link", filepath.Join(dir, "s"), "s.lock")
}

// All the addresses or none: when one cannot be opened, the others are closed.
func TestOpen_AllOrNothing(t *testing.T) {
	vault := newEnv(t).runtime(mtls.PasswordVault)
	port := freePort(t)
	l := listenOn(t, vault, "tcp://"+port+",unix:///nowhere/internal.sock")
	if _, err := l.Open(); err == nil {
		t.Fatal("listening with a socket missing")
	}
	if err := vault.ListenAndServe(l, http.NotFoundHandler(), nil); err == nil {
		t.Fatal("serving with a socket missing")
	}
	ln, err := net.Listen("tcp", port)
	if err != nil {
		t.Fatalf("the port stayed open: %v", err)
	}
	_ = ln.Close()
	if _, err := (mtls.Listen{}).Open(); err == nil {
		t.Error("listening nowhere is not an error")
	}
}

// One listener lost is the end of the service: half a service would go unnoticed.
func TestServe_EndsWithItsFirstListener(t *testing.T) {
	vault := newEnv(t).runtime(mtls.PasswordVault)
	socket, port := filepath.Join(socketDir(t), "internal.sock"), freePort(t)
	listeners, err := listenOn(t, vault, "unix://"+socket+",tcp://"+port).Open()
	must(t, err)
	done := make(chan error, 1)
	go func() { done <- vault.Serve(vault.Server("", http.NotFoundHandler(), nil), listeners) }()
	eventually(t, "the port to answer", func() bool {
		c, err := net.Dial("tcp", port)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	})
	must(t, listeners[0].Close())
	select {
	case err := <-done:
		if err == nil {
			t.Error("ended with no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still serving with one listener gone")
	}
	if c, err := net.Dial("tcp", port); err == nil {
		_ = c.Close()
		t.Error("the port still answers")
	}
}

// Told to stop, a service finishes the request it has, takes no other, and says it stopped well; past
// its grace it gives up, and says so (ADR-0245).
func TestListenAndServeUntil_FinishesWhatItHasBegun(t *testing.T) {
	for name, tc := range map[string]struct {
		grace time.Duration
		works bool
	}{"in time": {time.Minute, true}, "too long": {50 * time.Millisecond, false}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			vault, address := e.runtime(mtls.PasswordVault), freePort(t)
			begun, finish := make(chan struct{}), make(chan struct{})
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/slow" {
					close(begun)
					<-finish
				}
				_, _ = io.WriteString(w, "done")
			})
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			listen := listenOn(t, vault, "tcp://"+address)
			ended := make(chan error, 1)
			go func() {
				ended <- vault.ListenAndServeUntil(ctx, listen, h, []mtls.Rule{{Path: "/slow", Callers: []string{mtls.SessionBroker}}}, tc.grace)
			}()
			eventually(t, "the port to answer", func() bool {
				c, err := net.Dial("tcp", address)
				if err == nil {
					_ = c.Close()
				}
				return err == nil
			})
			up := upstream(t, e.runtime(mtls.SessionBroker), mtls.PasswordVault, "https://"+address)
			answer := make(chan error, 1)
			go func() {
				_, body, err := get(up.Client, up.BaseURL+"/slow")
				if err == nil && body != "done" {
					err = errors.New("got " + body)
				}
				answer <- err
			}()
			<-begun
			stop()
			eventually(t, "the port to close", func() bool {
				c, err := net.Dial("tcp", address)
				if err == nil {
					_ = c.Close()
				}
				return err != nil
			})
			if !tc.works {
				if err := <-ended; !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("stopped with a request in progress: %v", err)
				}
				close(finish)
				return
			}
			select {
			case err := <-ended:
				t.Fatalf("stopped before the request was finished: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			close(finish)
			if err := <-answer; err != nil {
				t.Errorf("the request in progress: %v", err)
			}
			if err := <-ended; err != nil {
				t.Errorf("a clean stop: %v", err)
			}
		})
	}
}

// With no --port, the healthcheck asks where the service was told to listen: every address of it.
func TestProbeSelf_FollowsTheListenAddress(t *testing.T) {
	e := newEnv(t)
	socket, port := filepath.Join(socketDir(t), "internal.sock"), freePort(t)
	_, number, _ := net.SplitHostPort(port)
	serveOn(t, e.runtime(mtls.PasswordVault), "unix://"+socket+",tcp://"+port)
	probeAs(t, e, mtls.PasswordVault)
	for _, c := range []struct {
		listen, port string
		up           bool
	}{
		{"unix://" + socket, "", true},
		{"unix://" + socket + ",tcp://:" + number, "", true},
		{"tcp://0.0.0.0:" + number, "", true},
		{"", number, true},
		{"unix://" + socket + ".other", "", false},
		{"unix://" + socket + ",unix://" + socket + ".other", "", false},
		{"unix://" + socket + ".other,unix://" + socket, "", false},
		{"unix://" + socket, number, false}, // the service would not have started
		{"", "", false},                     // nobody on the default socket yet
	} {
		t.Setenv("INTERNAL_LISTEN", c.listen)
		t.Setenv("PORT", c.port)
		err := mtls.ProbeSelf(context.Background(), mtls.PasswordVault, 0, "/healthz")
		if (err == nil) != c.up {
			t.Errorf("INTERNAL_LISTEN=%q PORT=%q: %v, want up %t", c.listen, c.port, err, c.up)
		}
	}
	dir := socketDir(t)
	t.Setenv("INTERNAL_LISTEN", "")
	t.Setenv("PORT", "")
	t.Setenv("INTERNAL_SOCKET_DIR", dir)
	must(t, os.Mkdir(filepath.Join(dir, mtls.PasswordVault), 0o750))
	settings := e.settingsFor(mtls.PasswordVault)
	settings.SocketDir = dir
	rt, err := mtls.SetupWith(mtls.PasswordVault, settings)
	must(t, err)
	serveOn(t, rt, "")
	t.Setenv("PORT", "")
	if err := mtls.ProbeSelf(context.Background(), mtls.PasswordVault, 0, "/healthz"); err != nil {
		t.Errorf("told nothing, the service and its probe do not meet: %v", err)
	}
	t.Setenv("INTERNAL_TLS", "disabled")
	if err := mtls.ProbeSelf(context.Background(), mtls.PasswordVault, 0, "/healthz"); err == nil || !strings.Contains(err.Error(), "--port") {
		t.Errorf("without mutual TLS, told of no address: %v, want what is missing", err)
	}
}
