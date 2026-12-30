// Package mytest starts a real MySQL and a real MariaDB that speak TLS, targets for the tests of the
// workbench. They keep the log of every statement they received: what the tests say of a target is
// read there. scripts/ci/fetch-mysql-test-servers.sh gets their programs.
package mytest

import (
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// The two servers, as directories of ProgramsVariable name them.
const (
	MySQL   = "mysql"
	MariaDB = "mariadb"

	// ProgramsVariable names where the programs are.
	ProgramsVariable = "MYSQL_TEST_SERVERS"
	defaultPrograms  = "/opt/dbtest"

	// ServerName is the name in the servers' certificate.
	ServerName = pgtest.ServerName
)

// Server is a running MySQL or MariaDB. Its administrator is root, through the socket only.
type Server struct {
	Flavour     string
	Addr        string
	Roots       *x509.CertPool
	Authority   []byte // of Roots, in PEM
	Fingerprint string
	root        string
	dir         string
	process     *exec.Cmd
	account     *syscall.SysProcAttr
}

// Main runs the tests of a package around both servers. Without their programs the tests that ask for
// them are skipped, unless REQUIRE_MYSQL_SERVERS is set: CI sets it. m is a *testing.M, or what wraps it.
func Main(m interface{ Run() int }, servers *[]*Server) int {
	for _, flavour := range []string{MySQL, MariaDB} {
		s, err := Start(flavour)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mytest: no %s, its tests are skipped: %v\n", flavour, err)
			if os.Getenv("REQUIRE_MYSQL_SERVERS") != "" {
				return 1
			}
			continue
		}
		defer s.Stop()
		*servers = append(*servers, s)
	}
	return m.Run()
}

// Each runs a test against every server there is.
func Each(t *testing.T, servers []*Server, run func(t *testing.T, s *Server)) {
	t.Helper()
	if len(servers) == 0 {
		t.Skip("no MySQL nor MariaDB programs on this machine")
	}
	for _, s := range servers {
		t.Run(s.Flavour, func(t *testing.T) { run(t, s) })
	}
}

// Start runs a server until Stop.
func Start(flavour string) (*Server, error) {
	programs := os.Getenv(ProgramsVariable)
	if programs == "" {
		programs = defaultPrograms
	}
	s := &Server{Flavour: flavour, root: filepath.Join(programs, flavour)}
	if _, err := os.Stat(s.daemon()); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "mytest")
	if err != nil {
		return nil, err
	}
	s.dir = dir
	if err := s.start(); err != nil {
		log, _ := os.ReadFile(filepath.Join(dir, "errors"))
		s.Stop()
		return nil, fmt.Errorf("%w: %s", err, log)
	}
	return s, nil
}

func (s *Server) daemon() string {
	return filepath.Join(s.root, "usr/sbin", map[string]string{MySQL: "mysqld", MariaDB: "mariadbd"}[s.Flavour])
}

func (s *Server) command(program string, args ...string) *exec.Cmd {
	cmd := exec.Command(program, args...)
	cmd.Dir, cmd.SysProcAttr = s.dir, s.account
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=/nonexistent", "LD_LIBRARY_PATH=" + filepath.Join(s.root, "usr/lib/x86_64-linux-gnu")}
	return cmd
}

func (s *Server) start() error {
	if os.Geteuid() == 0 { // neither runs as root
		account, err := user.Lookup("nobody")
		if err != nil {
			return err
		}
		uid, _ := strconv.Atoi(account.Uid)
		gid, _ := strconv.Atoi(account.Gid)
		s.account = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
		if err := os.Chown(s.dir, uid, gid); err != nil {
			return err
		}
	}
	cert, key, authority, roots, fingerprint, err := pgtest.Issue()
	if err != nil {
		return err
	}
	s.Roots, s.Authority, s.Fingerprint = roots, authority, fingerprint
	for name, content := range map[string][]byte{"server.crt": cert, "server.key": key, "ca.crt": authority} {
		path := filepath.Join(s.dir, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			return err
		}
		if s.account != nil {
			if err := os.Chown(path, int(s.account.Credential.Uid), int(s.account.Credential.Gid)); err != nil {
				return err
			}
		}
	}
	share := filepath.Join(s.root, "usr/share/mysql")
	// Its own tmpdir: a MariaDB that starts removes the temporary tables it finds there, another's included.
	common := []string{"--no-defaults", "--tmpdir=" + s.dir, "--datadir=" + filepath.Join(s.dir, "data"), "--lc-messages-dir=" + share, "--character-sets-dir=" + filepath.Join(share, "charsets")}
	if err := s.initialise(common, share); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = listener.Addr().String()
	_ = listener.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	args := append(common, "--bind-address=127.0.0.1", "--port="+port, "--socket="+s.socket(), "--pid-file="+filepath.Join(s.dir, "pid"),
		"--ssl-cert="+filepath.Join(s.dir, "server.crt"), "--ssl-key="+filepath.Join(s.dir, "server.key"), "--ssl-ca="+filepath.Join(s.dir, "ca.crt"),
		"--general-log=1", "--general-log-file="+filepath.Join(s.dir, "statements"), "--log-error="+filepath.Join(s.dir, "errors"),
		"--secure-file-priv="+s.dir, "--skip-name-resolve", "--max-connections=60", "--innodb-flush-log-at-trx-commit=0", "--local-infile=1", "--innodb-buffer-pool-size=32M")
	if s.Flavour == MySQL {
		args = append(args, "--mysqlx=OFF", "--skip-log-bin")
	}
	s.process = s.command(s.daemon(), args...)
	if err := s.process.Start(); err != nil {
		return err
	}
	for range 300 {
		if _, err = s.run("SELECT 1"); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func (s *Server) initialise(common []string, share string) error {
	if s.Flavour == MySQL {
		out, err := s.command(s.daemon(), append(common, "--initialize-insecure")...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	// What mariadb-install-db does, without the database "test" everyone may write to.
	script := bytes.NewBufferString("CREATE DATABASE mysql;\nUSE mysql;\nSET @auth_root_socket=NULL;\n")
	for _, name := range []string{"mysql_system_tables.sql", "mysql_performance_tables.sql", "mysql_system_tables_data.sql", "fill_help_tables.sql"} {
		data, err := os.ReadFile(filepath.Join(share, name))
		if err != nil {
			return err
		}
		script.Write(data)
	}
	if err := os.Mkdir(filepath.Join(s.dir, "data"), 0o700); err != nil {
		return err
	}
	if s.account != nil {
		if err := os.Chown(filepath.Join(s.dir, "data"), int(s.account.Credential.Uid), int(s.account.Credential.Gid)); err != nil {
			return err
		}
	}
	cmd := s.command(s.daemon(), append(common, "--bootstrap", "--silent-startup")...)
	cmd.Stdin = script
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func (s *Server) socket() string { return filepath.Join(s.dir, "socket") }

// Stop ends the server and removes what it wrote.
func (s *Server) Stop() {
	if s.process != nil && s.process.Process != nil {
		_ = s.process.Process.Kill()
		_ = s.process.Wait()
	}
	_ = os.RemoveAll(s.dir)
}

// Client is the server's own client, as anybody runs it: against any address.
func (s *Server) Client(args ...string) *exec.Cmd {
	own := []string{"--no-defaults", "--character-sets-dir=" + filepath.Join(s.root, "usr/share/mysql/charsets")}
	if s.Flavour == MariaDB {
		own = append(own, "--plugin-dir="+filepath.Join(s.root, "usr/lib/x86_64-linux-gnu/libmariadb3/plugin"))
	}
	cmd := s.command(filepath.Join(s.root, "usr/bin", s.Flavour), append(own, args...)...)
	cmd.SysProcAttr = nil
	return cmd
}

func (s *Server) run(script string) (string, error) {
	cmd := s.command(filepath.Join(s.root, "usr/bin", s.Flavour), "--no-defaults", "--user=root", "--socket="+s.socket(), "--batch", "--skip-column-names", "--default-character-set=utf8mb4",
		"--character-sets-dir="+filepath.Join(s.root, "usr/share/mysql/charsets")) // not those of a server this machine has
	cmd.SysProcAttr = nil
	cmd.Stdin = strings.NewReader(script)
	var said bytes.Buffer // what it warns of is not part of an answer
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		return "", errors.Join(err, errors.New(said.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// Admin runs a script as root, by the server's own client.
func (s *Server) Admin(t testing.TB, script string) string {
	t.Helper()
	out, err := s.run(script)
	if err != nil {
		t.Fatalf("%s: %v", s.Flavour, err)
	}
	return out
}

// Dir is a directory the server may write to.
func (s *Server) Dir() string { return s.dir }

// Received says whether the server was sent a statement holding text.
func (s *Server) Received(t testing.TB, text string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "statements"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(data, []byte(text))
}
