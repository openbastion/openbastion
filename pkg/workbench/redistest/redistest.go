// Package redistest starts a real Redis and a real Valkey that speak TLS, targets for the tests of the
// workbench. They keep every command they ran: what the tests say of a target is read there.
// scripts/ci/fetch-redis-test-servers.sh gets their programs.
package redistest

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// The two servers, as directories of ProgramsVariable name them.
const (
	Redis  = "redis"
	Valkey = "valkey"

	// ProgramsVariable names where the programs are.
	ProgramsVariable = "REDIS_TEST_SERVERS"
	defaultPrograms  = "/opt/dbtest"

	// ServerName is the name in the servers' certificate.
	ServerName = pgtest.ServerName
)

// Server is a running Redis or Valkey. Its administrator comes through the socket only.
type Server struct {
	Flavour     string
	Addr        string
	Roots       *x509.CertPool
	Authority   []byte // of Roots, in PEM
	Fingerprint string
	root        string
	dir         string
	process     *exec.Cmd
	watch       net.Conn
	said        int

	mu  sync.Mutex
	ran bytes.Buffer
}

// Main runs the tests of a package around both servers. Without their programs the tests that ask for
// them are skipped, unless REQUIRE_REDIS_SERVERS is set: CI sets it. m is a *testing.M, or what wraps it.
func Main(m interface{ Run() int }, servers *[]*Server) int {
	for _, flavour := range []string{Redis, Valkey} {
		s, err := Start(flavour)
		if err != nil {
			fmt.Fprintf(os.Stderr, "redistest: no %s, its tests are skipped: %v\n", flavour, err)
			if os.Getenv("REQUIRE_REDIS_SERVERS") != "" {
				return 1
			}
			continue
		}
		defer s.Stop()
		*servers = append(*servers, s)
	}
	return m.Run()
}

// Each runs a test against every server there is, emptied, with the accounts of a test: "app" may do
// anything, "reader" only read.
func Each(t *testing.T, servers []*Server, run func(t *testing.T, s *Server)) {
	t.Helper()
	if len(servers) == 0 {
		t.Skip("no Redis nor Valkey programs on this machine")
	}
	for _, s := range servers {
		t.Run(s.Flavour, func(t *testing.T) {
			s.Admin(t, "FLUSHALL")
			s.Admin(t, "ACL", "SETUSER", "app", "reset", "on", ">app-secret", "~*", "&*", "+@all")
			s.Admin(t, "ACL", "SETUSER", "reader", "reset", "on", ">app-secret", "~*", "-@all", "+@read")
			run(t, s)
		})
	}
}

// Start runs a server until Stop. The arguments are added to its command line.
func Start(flavour string, args ...string) (*Server, error) {
	programs := os.Getenv(ProgramsVariable)
	if programs == "" {
		programs = defaultPrograms
	}
	s := &Server{Flavour: flavour, root: filepath.Join(programs, flavour)}
	if _, err := os.Stat(s.program("server")); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "redistest")
	if err != nil {
		return nil, err
	}
	s.dir = dir
	if err := s.start(args); err != nil {
		log, _ := os.ReadFile(filepath.Join(dir, "log"))
		s.Stop()
		return nil, fmt.Errorf("%w: %s", err, log)
	}
	return s, nil
}

func (s *Server) program(role string) string {
	return filepath.Join(s.root, "usr/bin", s.Flavour+"-"+role)
}

func (s *Server) command(role string, args ...string) *exec.Cmd {
	cmd := exec.Command(s.program(role), args...)
	cmd.Dir = s.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=/nonexistent", "LD_LIBRARY_PATH=" + filepath.Join(s.root, "usr/lib/x86_64-linux-gnu")}
	return cmd
}

func (s *Server) socket() string { return filepath.Join(s.dir, "socket") }

func (s *Server) start(more []string) error {
	cert, key, authority, roots, fingerprint, err := pgtest.Issue()
	if err != nil {
		return err
	}
	s.Roots, s.Authority, s.Fingerprint = roots, authority, fingerprint
	for name, content := range map[string][]byte{"server.crt": cert, "server.key": key, "ca.crt": authority} {
		if err := os.WriteFile(filepath.Join(s.dir, name), content, 0o600); err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = listener.Addr().String()
	_ = listener.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	args := []string{"--port", "0", "--tls-port", port, "--bind", "127.0.0.1", "--tls-cert-file", "server.crt", "--tls-key-file", "server.key", "--tls-ca-cert-file", "ca.crt",
		"--tls-auth-clients", "no", "--unixsocket", s.socket(), "--dir", s.dir, "--logfile", filepath.Join(s.dir, "log"), "--save", "", "--appendonly", "no", "--enable-debug-command", "yes"}
	s.process = s.command("server", append(args, more...)...)
	if err := s.process.Start(); err != nil {
		return err
	}
	for range 100 {
		if _, err = s.run("PING"); err == nil {
			return s.listen()
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// listen keeps what the server runs, as MONITOR says it.
func (s *Server) listen() error {
	conn, err := net.Dial("unix", s.socket())
	if err != nil {
		return err
	}
	s.watch = conn
	if _, err := conn.Write([]byte("MONITOR\r\n")); err != nil {
		return err
	}
	lines := bufio.NewReader(conn)
	if first, err := lines.ReadString('\n'); err != nil || first != "+OK\r\n" {
		return fmt.Errorf("MONITOR: %q %w", first, err)
	}
	go func() {
		for {
			line, err := lines.ReadBytes('\n')
			s.mu.Lock()
			s.ran.Write(line)
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return nil
}

// Stop ends the server and removes what it wrote.
func (s *Server) Stop() {
	if s.watch != nil {
		_ = s.watch.Close()
	}
	if s.process != nil && s.process.Process != nil {
		_ = s.process.Process.Kill()
		_ = s.process.Wait()
	}
	_ = os.RemoveAll(s.dir)
}

func (s *Server) run(args ...string) (string, error) {
	cmd := s.command("cli", append([]string{"-s", s.socket(), "-e"}, args...)...)
	var said bytes.Buffer // what it warns of is not part of an answer
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		return "", errors.Join(err, errors.New(said.String()+string(out)))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// Client is the server's own client, as a person runs it: its environment is the caller's to complete.
func (s *Server) Client(args ...string) *exec.Cmd { return s.command("cli", args...) }

// Admin runs one command through the socket, by the server's own client.
func (s *Server) Admin(t testing.TB, args ...string) string {
	t.Helper()
	out, err := s.run(args...)
	if err != nil {
		t.Fatalf("%s: %v: %v", s.Flavour, args, err)
	}
	return out
}

// Ran counts the commands the server ran whose line holds text, as MONITOR writes it. A command it
// refused is not one.
func (s *Server) Ran(t testing.TB, text string) int {
	t.Helper()
	s.mu.Lock()
	s.said++
	mark := []byte("mark-" + strconv.Itoa(s.said) + "-")
	s.mu.Unlock()
	s.Admin(t, "ECHO", string(mark))
	for range 200 {
		s.mu.Lock()
		if at := bytes.Index(s.ran.Bytes(), mark); at >= 0 {
			n := bytes.Count(s.ran.Bytes()[:at], []byte(text))
			s.mu.Unlock()
			return n
		}
		s.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the server does not say what it runs")
	return 0
}
