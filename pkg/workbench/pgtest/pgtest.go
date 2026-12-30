// Package pgtest starts a real PostgreSQL that speaks TLS, a target for the tests of the workbench. It keeps the
// log of every statement the server received: what the tests say of a target is read there.
package pgtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ServerName is the name in the server's certificate.
const ServerName = "db.example.test"

// AdminPassword opens the superuser "postgres".
const AdminPassword = "admin-secret-of-the-test"

// Server is a running PostgreSQL.
type Server struct {
	Addr        string
	Roots       *x509.CertPool
	Authority   []byte // of Roots, in PEM
	Fingerprint string
	log         string
	dir         string
	bin         string
	libs        string // of the programs, when they are not this machine's
	account     *syscall.SysProcAttr
}

// Certificate makes an authority and a certificate it signed, for ServerName.
func Certificate() (certPEM, keyPEM []byte, roots *x509.CertPool, fingerprint string, err error) {
	certPEM, keyPEM, _, roots, fingerprint, err = Issue()
	return certPEM, keyPEM, roots, fingerprint, err
}

// Issue is Certificate, with the authority in PEM.
func Issue() (certPEM, keyPEM, authority []byte, roots *x509.CertPool, fingerprint string, err error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test authority"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: ServerName}, DNSNames: []string{ServerName}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	roots = x509.NewCertPool()
	roots.AddCert(caCert)
	sum := sha256.Sum256(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), roots, hex.EncodeToString(sum[:]), nil
}

// Main runs the tests of a package around one server. Without PostgreSQL's programs the tests that
// ask for it are skipped, unless REQUIRE_POSTGRES_SERVER is set: CI sets it.
func Main(m *testing.M, server **Server) int {
	s, stop, err := Start()
	if err != nil {
		if os.Getenv("REQUIRE_POSTGRES_SERVER") != "" {
			fmt.Fprintln(os.Stderr, "pgtest:", err)
			return 1
		}
		fmt.Fprintln(os.Stderr, "pgtest: no server, its tests are skipped:", err)
		return m.Run()
	}
	defer stop()
	*server = s
	return m.Run()
}

// programs are those of a version fetched by scripts/ci/fetch-postgres-test-servers.sh under
// POSTGRES_TEST_SERVERS, or else those installed here.
func programs(version string) (bin, libs string, err error) {
	if version != "" {
		dir := filepath.Join(os.Getenv("POSTGRES_TEST_SERVERS"), version)
		bin = filepath.Join(dir, "usr/lib/postgresql", version, "bin")
		if _, err := os.Stat(filepath.Join(bin, "initdb")); err != nil {
			return "", "", fmt.Errorf("PostgreSQL %s is not under POSTGRES_TEST_SERVERS: %w", version, err)
		}
		return bin, filepath.Join(dir, "libs"), nil
	}
	found, _ := filepath.Glob("/usr/lib/postgresql/*/bin/initdb")
	if len(found) == 0 {
		path, err := exec.LookPath("initdb")
		if err != nil {
			return "", "", err
		}
		found = []string{path}
	}
	sort.Strings(found)
	return filepath.Dir(found[len(found)-1]), "", nil
}

// Start runs a server until stop: of the version POSTGRES_TEST_VERSION names, or the one installed here.
func Start() (s *Server, stop func(), err error) {
	return StartVersion(os.Getenv("POSTGRES_TEST_VERSION"))
}

// StartVersion runs a server of this major version until stop.
func StartVersion(version string) (s *Server, stop func(), err error) {
	if s, err = start(version); err != nil {
		return nil, nil, err
	}
	return s, s.stop, nil
}

func start(version string) (*Server, error) {
	bin, libs, err := programs(version)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "pgtest")
	if err != nil {
		return nil, err
	}
	s := &Server{dir: dir, bin: bin, libs: libs, log: filepath.Join(dir, "log")}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	if os.Geteuid() == 0 { // PostgreSQL refuses to run as root
		account, err := user.Lookup("postgres")
		if err != nil {
			return nil, err
		}
		uid, _ := strconv.Atoi(account.Uid)
		gid, _ := strconv.Atoi(account.Gid)
		s.account = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
		if err := os.Chown(dir, uid, gid); err != nil {
			return nil, err
		}
	}
	cert, key, authority, roots, fingerprint, err := Issue()
	if err != nil {
		return nil, err
	}
	s.Roots, s.Authority, s.Fingerprint = roots, authority, fingerprint
	data := filepath.Join(dir, "data")
	if err := s.write("password", []byte(AdminPassword)); err != nil {
		return nil, err
	}
	if err := s.run("initdb", "-D", data, "-U", "postgres", "--auth=scram-sha-256", "--pwfile="+filepath.Join(dir, "password"), "--no-sync", "-E", "UTF8", "--locale=C"); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.Addr = listener.Addr().String()
	_ = listener.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	for name, content := range map[string][]byte{
		"data/server.crt":  cert,
		"data/server.key":  key,
		"data/pg_hba.conf": []byte("hostssl all legacy 127.0.0.1/32 password\nhostssl all trusted 127.0.0.1/32 trust\nhostssl all all 127.0.0.1/32 scram-sha-256\n"),
	} {
		if err := s.write(name, content); err != nil {
			return nil, err
		}
	}
	if err := s.run("pg_ctl", "-D", data, "-l", s.log, "-w", "-t", "60", "-o",
		"-c listen_addresses=127.0.0.1 -c port="+port+" -c unix_socket_directories="+dir+" -c ssl=on -c log_statement=all -c fsync=off -c max_connections=40", "start"); err != nil {
		return nil, err
	}
	ok = true
	return s, nil
}

func (s *Server) write(name string, content []byte) error {
	path := filepath.Join(s.dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return err
	}
	if s.account != nil {
		return os.Chown(path, int(s.account.Credential.Uid), int(s.account.Credential.Gid))
	}
	return nil
}

func (s *Server) run(program string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(s.bin, program), args...)
	cmd.Dir, cmd.SysProcAttr = s.dir, s.account
	cmd.Env = append(s.environment(), "PATH="+os.Getenv("PATH"), "LC_ALL=C")
	if program == "pg_ctl" { // the server keeps its outputs open
		return cmd.Run()
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", program, err, out)
	}
	return nil
}

func (s *Server) environment() []string {
	if s.libs == "" {
		return nil
	}
	return []string{"LD_LIBRARY_PATH=" + s.libs}
}

func (s *Server) stop() {
	_ = s.run("pg_ctl", "-D", filepath.Join(s.dir, "data"), "-m", "immediate", "-w", "stop")
	_ = os.RemoveAll(s.dir)
}

// Require is s, or a skipped test.
func Require(t testing.TB, s *Server) *Server {
	t.Helper()
	if s == nil {
		t.Skip("no PostgreSQL server programs on this machine")
	}
	return s
}

// Log is everything the server has written, its statements included.
func (s *Server) Log(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(s.log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Received says whether the server was sent a statement holding text.
func (s *Server) Received(t testing.TB, text string) bool {
	t.Helper()
	return strings.Contains(s.Log(t), text)
}

// Client is the path of psql, the client a person runs: this machine's, whatever the version of the server.
func (s *Server) Client() string {
	if s.libs != "" {
		if bin, _, err := programs(""); err == nil {
			return filepath.Join(bin, "psql")
		}
	}
	return filepath.Join(s.bin, "psql")
}

// Psql runs a script as the superuser, by PostgreSQL's own client.
func (s *Server) Psql(t testing.TB, script string) string {
	t.Helper()
	_, port, _ := net.SplitHostPort(s.Addr)
	cmd := exec.Command(filepath.Join(s.bin, "psql"), "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "host=127.0.0.1 port="+port+" user=postgres dbname=postgres sslmode=require")
	cmd.Env = append(s.environment(), "PGPASSWORD="+AdminPassword, "HOME=/nonexistent")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("psql: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}
