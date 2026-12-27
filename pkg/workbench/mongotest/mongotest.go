// Package mongotest starts real MongoDB servers that speak TLS, targets for the tests of the workbench:
// one alone, one that is a member of a replica set. They log every command: what the tests say of a
// target is read there. scripts/ci/fetch-mongodb-test-servers.sh gets their programs.
package mongotest

import (
	"bufio"
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// The two servers, as directories of ProgramsVariable name them.
const (
	Alone  = "mongo7"
	Member = "mongo8"

	// ProgramsVariable names where the programs are.
	ProgramsVariable = "MONGODB_TEST_SERVERS"
	defaultPrograms  = "/opt/dbtest"

	// ServerName is the name in the servers' certificate.
	ServerName = pgtest.ServerName
	// Database is the one the accounts of a test have rights on.
	Database = "shop"

	adminSecret = "admin-secret"
)

// Server is a running MongoDB, and a shell of its administrator.
type Server struct {
	Flavour     string
	Addr        string
	Roots       *x509.CertPool
	Authority   []byte // of Roots, in PEM
	Fingerprint string
	programs    string
	dir         string
	process     *exec.Cmd

	mu     sync.Mutex
	shell  *exec.Cmd
	asks   io.WriteCloser
	said   *bufio.Reader
	number int
}

// Main runs the tests of a package around both servers. Without their programs the tests that ask for
// them are skipped, unless REQUIRE_MONGODB_SERVERS is set: CI sets it. m is a *testing.M, or what wraps it.
func Main(m interface{ Run() int }, servers *[]*Server) int {
	started := make([]*Server, 2)
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i, flavour := range []string{Alone, Member} {
		wait.Go(func() { started[i], errs[i] = Start(flavour) })
	}
	wait.Wait()
	missing := false
	for i, s := range started {
		if errs[i] != nil {
			fmt.Fprintf(os.Stderr, "mongotest: no MongoDB, its tests are skipped: %v\n", errs[i])
			missing = true
			continue
		}
		defer s.Stop()
		*servers = append(*servers, s)
	}
	if missing && os.Getenv("REQUIRE_MONGODB_SERVERS") != "" {
		return 1
	}
	return m.Run()
}

// Each runs a test against every server there is, its database emptied, with the accounts of a test:
// "app" may write in it, "reader" only read.
func Each(t *testing.T, servers []*Server, run func(t *testing.T, s *Server)) {
	t.Helper()
	if len(servers) == 0 {
		t.Skip("no MongoDB programs on this machine")
	}
	for _, s := range servers {
		t.Run(s.Flavour, func(t *testing.T) {
			s.Admin(t, `db.getSiblingDB("shop").dropDatabase()`)
			run(t, s)
		})
	}
}

// Start runs a server, with its accounts, until Stop.
func Start(flavour string) (*Server, error) {
	args := []string{"--auth", "--tlsMode", "requireTLS", "--tlsCertificateKeyFile", "server.pem", "--tlsCAFile", "ca.crt", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames",
		"--setParameter", `logComponentVerbosity={command:{verbosity:1}}`}
	if flavour == Member {
		// It speaks to itself, and its certificate is only a server's.
		args = append(args, "--replSet", "r", "--keyFile", "key", "--setParameter", "tlsWithholdClientCertificate=true")
	}
	s, err := launch(flavour, args)
	if err != nil {
		return nil, err
	}
	if err := s.setup(); err != nil {
		s.Stop()
		return nil, err
	}
	return s, nil
}

func (s *Server) program(flavour, name string) string {
	return filepath.Join(s.programs, flavour, "usr/bin", name)
}

func (s *Server) log() string { return filepath.Join(s.dir, "log") }

// launch runs a server until Stop, and waits for it to listen.
func launch(flavour string, args []string) (*Server, error) {
	s := &Server{Flavour: flavour, programs: os.Getenv(ProgramsVariable)}
	if s.programs == "" {
		s.programs = defaultPrograms
	}
	if _, err := os.Stat(s.program(flavour, "mongod")); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "mongotest")
	if err != nil {
		return nil, err
	}
	s.dir = dir
	if err := s.listen(args); err != nil {
		log, _ := os.ReadFile(s.log())
		s.Stop()
		return nil, fmt.Errorf("%w: %s", err, log[max(0, len(log)-4000):])
	}
	return s, nil
}

func (s *Server) listen(more []string) error {
	cert, key, authority, roots, fingerprint, err := pgtest.Issue()
	if err != nil {
		return err
	}
	s.Roots, s.Authority, s.Fingerprint = roots, authority, fingerprint
	for name, content := range map[string][]byte{"server.pem": append(bytes.Clone(cert), key...), "ca.crt": authority, "key": []byte("onlyfortests")} {
		if err := os.WriteFile(filepath.Join(s.dir, name), content, 0o600); err != nil {
			return err
		}
	}
	if err := os.Mkdir(filepath.Join(s.dir, "data"), 0o700); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = listener.Addr().String()
	_ = listener.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	args := []string{"--dbpath", "data", "--bind_ip", "127.0.0.1", "--port", port, "--nounixsocket", "--logpath", s.log(), "--wiredTigerCacheSizeGB", "0.25", "--setParameter", "diagnosticDataCollectionEnabled=false"}
	s.process = exec.Command(s.program(s.Flavour, "mongod"), append(args, more...)...)
	s.process.Dir, s.process.Env = s.dir, []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=" + s.dir}
	if err := s.process.Start(); err != nil {
		return err
	}
	for range 400 {
		var conn net.Conn
		if conn, err = net.Dial("tcp", s.Addr); err == nil {
			return conn.Close()
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

func (s *Server) setup() error {
	if err := s.connect(); err != nil {
		return fmt.Errorf("the shell: %w", err)
	}
	var setup []string
	if s.Flavour == Member {
		setup = append(setup, `rs.initiate({_id: "r", members: [{_id: 0, host: "`+s.Addr+`"}]})`, `(() => { while (!db.hello().isWritablePrimary) sleep(50) })()`)
	}
	// The first account is made by whom comes from the machine itself; it is then the only way in.
	setup = append(setup, `db.getSiblingDB("admin").createUser({user: "root", pwd: "`+adminSecret+`", roles: ["root"]})`,
		`db.getSiblingDB("admin").auth("root", "`+adminSecret+`")`,
		`db.getSiblingDB("admin").createUser({user: "app", pwd: "app-secret", roles: [{role: "readWrite", db: "shop"}]})`,
		`db.getSiblingDB("admin").createUser({user: "reader", pwd: "app-secret", roles: [{role: "read", db: "shop"}]})`)
	for _, line := range setup {
		if _, err := s.run(line); err != nil {
			return fmt.Errorf("%s: %w", line, err)
		}
	}
	return nil
}

// connect starts the official shell, which answers one line at a time.
func (s *Server) connect() error {
	s.shell = exec.Command(s.program(Member, "mongosh"), "--quiet", "--norc", "--tls", "--tlsCAFile", "ca.crt", "--tlsAllowInvalidHostnames", "mongodb://"+s.Addr+"/?directConnection=true&appName=administrator")
	s.shell.Dir, s.shell.Env = s.dir, []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=" + s.dir, "TERM=dumb"}
	asks, err := s.shell.StdinPipe()
	if err != nil {
		return err
	}
	said, err := s.shell.StdoutPipe()
	if err != nil {
		return err
	}
	s.shell.Stderr = s.shell.Stdout
	s.asks, s.said = asks, bufio.NewReader(said)
	if err := s.shell.Start(); err != nil {
		return err
	}
	_, err = s.run(`disableTelemetry()`)
	return err
}

// Stop ends the server and removes what it wrote.
func (s *Server) Stop() {
	for _, p := range []*exec.Cmd{s.shell, s.process} {
		if p != nil && p.Process != nil {
			_ = p.Process.Kill()
			_ = p.Wait()
		}
	}
	_ = os.RemoveAll(s.dir)
}

const shellTimeout = 30 * time.Second

// run evaluates an expression, and gives its value in Extended JSON.
func (s *Server) run(expression string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.number++
	mark := fmt.Sprintf("mark-%d-", s.number)
	stuck := time.AfterFunc(shellTimeout, func() { _ = s.shell.Process.Kill() })
	defer stuck.Stop()
	line := fmt.Sprintf("try { const v = (%s); print(%q + '=' + EJSON.stringify(v === undefined ? null : v)) } catch (e) { print(%q + '!' + e) }\n", expression, mark, mark)
	if _, err := io.WriteString(s.asks, line); err != nil {
		return "", err
	}
	for {
		said, err := s.said.ReadString('\n')
		if err != nil {
			return "", fmt.Errorf("the shell left: %w: %s", err, said)
		}
		if _, value, ok := strings.Cut(said, mark); ok {
			value = strings.TrimSpace(value)
			if refused, ok := strings.CutPrefix(value, "!"); ok {
				return "", errors.New(refused)
			}
			if answer, ok := strings.CutPrefix(value, "="); ok {
				return answer, nil
			}
		}
	}
}

// Client is the official shell, for an address and with options of its own. It reads its script on its
// input.
func (s *Server) Client(args ...string) *exec.Cmd {
	cmd := exec.Command(s.program(Member, "mongosh"), append([]string{"--quiet", "--norc"}, args...)...)
	cmd.Dir, cmd.Env = s.dir, []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "HOME=" + s.dir, "TERM=dumb"}
	return cmd
}

// Admin evaluates one expression in the server's own client, and gives its value in Extended JSON. db is
// the database of the shell, not the one of the tests.
func (s *Server) Admin(t testing.TB, expression string) string {
	t.Helper()
	out, err := s.run(expression)
	if err != nil {
		t.Fatalf("%s: %s: %v", s.Flavour, expression, err)
	}
	return out
}

// Shop evaluates an expression where db is the database of the tests.
func (s *Server) Shop(t testing.TB, expression string) string {
	t.Helper()
	return s.Admin(t, `((db) => (`+expression+`))(db.getSiblingDB("shop"))`)
}

// Ran counts the commands of the proxy the server ran whose line of its log holds text. One it refused
// is counted too: it had come.
func (s *Server) Ran(t testing.TB, text string) int {
	t.Helper()
	s.Admin(t, `db.adminCommand({ping: 1}).ok`)
	log, err := os.ReadFile(s.log())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range bytes.Lines(log) {
		if bytes.Contains(line, []byte(`"appName":"openbastion"`)) && bytes.Contains(line, []byte(`"command":{`)) && bytes.Contains(line, []byte(text)) {
			n++
		}
	}
	return n
}

// Clear runs a server without TLS nor accounts until the end of the test, and gives its address.
func Clear(t testing.TB) string {
	t.Helper()
	return bare(t).Addr
}

// WantsCertificate runs a server that asks its clients for a certificate, until the end of the test.
func WantsCertificate(t testing.TB) *Server {
	t.Helper()
	return bare(t, "--tlsMode", "requireTLS", "--tlsCertificateKeyFile", "server.pem", "--tlsCAFile", "ca.crt")
}

func bare(t testing.TB, args ...string) *Server {
	t.Helper()
	s, err := launch(Member, args)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}
