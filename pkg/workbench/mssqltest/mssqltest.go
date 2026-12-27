// Package mssqltest starts real SQL Servers that encrypt every connection, targets for the tests of the
// workbench: the oldest version still maintained, and the last. They run in Microsoft's own images,
// under its licence for tests: nothing of them is built into nor distributed with OpenBastion.
// scripts/ci/fetch-sqlserver-test-servers.sh gets the images.
package mssqltest

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// The two servers, as the tags of their image name them.
const (
	Oldest = "2019"
	Latest = "2025"

	image = "mcr.microsoft.com/mssql/server:"

	// ServerName is the name in the servers' certificate.
	ServerName = pgtest.ServerName
	// Database is the one the accounts of a test have rights on.
	Database = "shop"
	// Secret is that of the accounts of a test.
	Secret = "App-secret-é1"

	adminSecret = "Admin-secret-1"
	sqlcmd      = `exec "$(ls /opt/mssql-tools*/bin/sqlcmd | tail -n 1)" "$@"`
)

// Server is a running SQL Server.
type Server struct {
	Flavour     string
	Addr        string
	Roots       *x509.CertPool
	Authority   []byte // of Roots, in PEM
	Fingerprint string
	dir         string
	container   string
}

// Main runs the tests of a package around both servers. Without their images the tests that ask for
// them are skipped, unless REQUIRE_SQLSERVER_SERVERS is set: CI sets it. m is a *testing.M, or what wraps it.
func Main(m interface{ Run() int }, servers *[]*Server) int {
	if fuzzing() {
		return m.Run()
	}
	started, err := StartBoth()
	for _, s := range started {
		defer s.Stop()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mssqltest: no SQL Server, its tests are skipped: %v\n", err)
		if Required() {
			return 1
		}
	}
	*servers = started
	return m.Run()
}

// fuzzing says that this is a fuzzer or one of its workers. They need no server, and a worker would wait
// for its turn until the end, and try nothing.
func fuzzing() bool {
	return slices.ContainsFunc(os.Args[1:], func(a string) bool {
		return strings.HasPrefix(a, "-test.fuzz=") || strings.HasPrefix(a, "-test.fuzzworker")
	})
}

// Required says that a missing server is a failure.
func Required() bool { return os.Getenv("REQUIRE_SQLSERVER_SERVERS") != "" }

// StartBoth starts both servers, or says why one did not.
func StartBoth() ([]*Server, error) {
	once.Do(turn)
	started := make([]*Server, 2)
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i, flavour := range []string{Oldest, Latest} {
		wait.Go(func() { started[i], errs[i] = Start(flavour) })
	}
	wait.Wait()
	var running []*Server
	for _, s := range started {
		if s != nil {
			running = append(running, s)
		}
	}
	return running, errors.Join(errs...)
}

// held is the mark of turn: once collected, it would be closed.
var (
	held net.Listener
	once sync.Once
)

// turn waits until no other test program has servers, as "go test ./..." would run several: a pair
// takes some 3 GB. The port is only a mark, freed when this program ends.
func turn() {
	for {
		l, err := net.Listen("tcp", "127.0.0.1:14330")
		if !errors.Is(err, syscall.EADDRINUSE) {
			held = l
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Each runs a test against every server there is, its database made anew with a table "t" of two rows
// and the accounts of a test: "app" may write in it, "reader" only read.
func Each(t *testing.T, servers []*Server, run func(t *testing.T, s *Server)) {
	t.Helper()
	if len(servers) == 0 {
		t.Skip("no SQL Server image on this machine")
	}
	for _, s := range servers {
		t.Run(s.Flavour, func(t *testing.T) {
			t.Parallel() // each has its own server
			s.Prepare(t)
			run(t, s)
		})
	}
}

// Prepare makes the database and the accounts of a test anew.
func (s *Server) Prepare(t testing.TB) {
	t.Helper()
	s.Admin(t, `
IF DB_ID('shop') IS NOT NULL ALTER DATABASE shop SET SINGLE_USER WITH ROLLBACK IMMEDIATE
DROP DATABASE IF EXISTS shop
GO
CREATE DATABASE shop
GO
IF SUSER_ID('app') IS NOT NULL DROP LOGIN app
IF SUSER_ID('reader') IS NOT NULL DROP LOGIN reader
CREATE LOGIN app WITH PASSWORD = N'`+Secret+`', CHECK_POLICY = OFF
CREATE LOGIN reader WITH PASSWORD = N'`+Secret+`', CHECK_POLICY = OFF
GO
USE shop
CREATE USER app FOR LOGIN app
CREATE USER reader FOR LOGIN reader
ALTER ROLE db_owner ADD MEMBER app
ALTER ROLE db_datareader ADD MEMBER reader
CREATE TABLE t (a int NOT NULL)
INSERT INTO t VALUES (1), (2)
GO`)
}

// Start runs a server until Stop. Beside other servers, SQL Server 2019 often hangs for ever in its first start,
// idle, while it prepares its own databases: such a server is replaced.
func Start(flavour string) (s *Server, err error) {
	if err := exec.Command("docker", "image", "inspect", image+flavour).Run(); err != nil {
		return nil, fmt.Errorf("the image %s%s: %w", image, flavour, err)
	}
	for range 4 {
		if s, err = startOnce(flavour); !errors.Is(err, errNotReady) {
			break
		}
	}
	return s, err
}

var errNotReady = errors.New("the server is not ready")

func startOnce(flavour string) (*Server, error) {
	dir, err := os.MkdirTemp("/tmp", "mssqltest")
	if err != nil {
		return nil, err
	}
	s := &Server{Flavour: flavour, dir: dir}
	if err := s.start(); err != nil {
		log, _ := exec.Command("docker", "logs", "--tail", "10", s.container).CombinedOutput()
		s.Stop()
		return nil, fmt.Errorf("%w: %s", err, log)
	}
	return s, nil
}

func (s *Server) start() error {
	cert, key, authority, roots, fingerprint, err := pgtest.Issue()
	if err != nil {
		return err
	}
	s.Roots, s.Authority, s.Fingerprint = roots, authority, fingerprint
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = listener.Addr().String()
	_ = listener.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	conf := "[network]\ntlscert = /certs/server.crt\ntlskey = /certs/server.key\nforceencryption = 1\nipaddress = 127.0.0.1\ntcpport = " + port + "\n[telemetry]\ncustomerfeedback = false\n"
	// The server runs as an account of its image: what it reads, a key for one run, is open to all.
	for name, content := range map[string][]byte{"server.crt": cert, "server.key": key, "mssql.conf": []byte(conf)} {
		if err := os.WriteFile(filepath.Join(s.dir, name), content, 0o644); err != nil {
			return err
		}
	}
	if err := os.Chmod(s.dir, 0o755); err != nil {
		return err
	}
	name := filepath.Base(s.dir)
	run := exec.Command("docker", "run", "--detach", "--rm", "--name", name, "--network", "host", "--add-host", ServerName+":127.0.0.1", "--env", "ACCEPT_EULA=Y", "--env", "MSSQL_PID=Developer", "--env", "MSSQL_SA_PASSWORD="+adminSecret,
		"--env", "MSSQL_MEMORY_LIMIT_MB=1536", "--volume", s.dir+":/certs:ro", "--volume", filepath.Join(s.dir, "mssql.conf")+":/var/opt/mssql/mssql.conf:ro", image+s.Flavour)
	s.container = name
	if out, err := run.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	for limit := time.Now().Add(time.Minute); time.Now().Before(limit); time.Sleep(500 * time.Millisecond) {
		if _, err = s.run("SELECT 1"); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: %w", errNotReady, err)
}

// run runs a script of sqlcmd as the administrator: what it answers, without titles.
func (s *Server) run(script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// -b: the first error ends it; -I: quoted identifiers; -C: this connection stays on the machine.
	cmd := exec.CommandContext(ctx, "docker", "exec", "--interactive", "--env", "SQLCMDPASSWORD="+adminSecret, s.container, "sh", "-c", sqlcmd, "sh",
		"-S", s.Addr[:strings.LastIndex(s.Addr, ":")]+","+s.Addr[strings.LastIndex(s.Addr, ":")+1:], "-C", "-b", "-I", "-U", "sa", "-h", "-1", "-W", "-s", "|", "-f", "65001")
	cmd.Stdin = strings.NewReader("SET NOCOUNT ON\nGO\n" + script + "\nGO\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	var lines []string
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "Changed database context") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// Client is sqlcmd, the client that comes with the server, on this machine's network, where
// ServerName is this machine. It trusts the authority of a file; its secret is in SQLCMDPASSWORD.
func (s *Server) Client(t testing.TB, authority string, arguments ...string) *exec.Cmd {
	t.Helper()
	content, err := os.ReadFile(authority)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := os.CreateTemp(s.dir, "client")
	if err == nil {
		_, err = trusted.Write(content)
		err = errors.Join(err, trusted.Chmod(0o644), trusted.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command("docker", append([]string{"exec", "--interactive", "--env", "SQLCMDPASSWORD", "--env", "SSL_CERT_FILE=/certs/" + filepath.Base(trusted.Name()), s.container, "sh", "-c", sqlcmd, "sh"}, arguments...)...)
}

// Admin runs a script of sqlcmd as the administrator of the server, and returns what it answers.
func (s *Server) Admin(t testing.TB, script string) string {
	t.Helper()
	out, err := s.run(script)
	if err != nil {
		t.Fatalf("%s: %v", script, err)
	}
	return out
}

// Shop is Admin in the database of the tests.
func (s *Server) Shop(t testing.TB, script string) string {
	t.Helper()
	return s.Admin(t, "USE shop\nGO\n"+script)
}

// Stop ends the server and leaves nothing of it.
func (s *Server) Stop() {
	if s.container != "" {
		_ = exec.Command("docker", "rm", "--force", "--volumes", s.container).Run()
	}
	_ = os.RemoveAll(s.dir)
}
