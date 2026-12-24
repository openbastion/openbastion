package integration_test

// The audit chain exported to a real collector (ADR-0227): Vector, with the configuration the
// project gives (deploy/siem/vector.yaml), from a real Audit Service and PostgreSQL.

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// vectorImage is Vector v0.64.0, pinned by the digest of its index.
const vectorImage = "timberio/vector@sha256:12fec50904dd70dd5bbce48e125ebdf1799f51289cc137381660e8dd19f9bd13" // 0.64.0-distroless-static

const vectorPort = "19483"

// vectorCollector is deploy/siem/vector.yaml with its address and its three directories moved.
type vectorCollector struct {
	dir, conf, logs string
	p               *testPKI
	starts          int
}

func newVectorCollector(t *testing.T, root string) *vectorCollector {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil && os.Getenv("OPENBASTION_VECTOR_BIN") == "" {
		t.Skip("docker not installed — skipping the test against a real Vector")
	}
	v := &vectorCollector{dir: t.TempDir(), p: newTestPKI(t)}
	v.logs = filepath.Join(v.dir, "logs")
	for _, d := range []string{"tls", "data", "logs"} {
		if err := os.Mkdir(filepath.Join(v.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	leaf, err := v.p.ca.Issue("collector", pki.IssueOptions{TTL: time.Hour, IPs: []net.IP{net.IPv4(127, 0, 0, 1)}})
	if err != nil {
		t.Fatal(err)
	}
	authority, err := os.ReadFile(pki.CAFile(v.p.dir))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"collector.crt": leaf.CertPEM, "collector.key": leaf.KeyPEM, "export-clients-ca.crt": authority} {
		writeFile(t, filepath.Join(v.dir, "tls"), name, string(content), 0o600)
	}
	raw, err := os.ReadFile(filepath.Join(root, "deploy/siem/vector.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	v.conf = string(raw)
	v.change(t, "0.0.0.0:8443", "127.0.0.1:"+vectorPort, 1)
	v.change(t, "/etc/vector/tls/", filepath.Join(v.dir, "tls")+"/", 3)
	v.change(t, "/var/lib/vector", filepath.Join(v.dir, "data"), 1)
	v.change(t, "/var/log/openbastion/", v.logs+"/", 1)
	return v
}

func (v *vectorCollector) change(t *testing.T, from, to string, times int) {
	t.Helper()
	if n := strings.Count(v.conf, from); n != times {
		t.Fatalf("deploy/siem/vector.yaml holds %q %d times, want %d", from, n, times)
	}
	v.conf = strings.ReplaceAll(v.conf, from, to)
}

// start runs Vector until stop, which kills it without a warning.
func (v *vectorCollector) start(t *testing.T) (stop func()) {
	t.Helper()
	v.starts++
	start := v.starts
	conf := writeFile(t, v.dir, "vector.yaml", v.conf, 0o600)
	out := &syncBuffer{}
	var cmd *exec.Cmd
	var kill func()
	if bin := os.Getenv("OPENBASTION_VECTOR_BIN"); bin != "" { // the same Vector, where no Docker runs
		cmd = exec.Command(bin, "--config", conf)
		kill = func() { _ = cmd.Process.Kill() }
	} else {
		if start == 1 {
			if raw, err := exec.Command("docker", "pull", "-q", vectorImage).CombinedOutput(); err != nil {
				t.Fatalf("docker pull: %v\n%s", err, raw)
			}
		}
		name := fmt.Sprintf("ob-test-vector-%d-%d", time.Now().UnixNano(), start)
		cmd = exec.Command("docker", "run", "--rm", "--name", name, "--network", "host", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
			"--read-only", "--cap-drop", "ALL", "-v", v.dir+":"+v.dir, vectorImage, "--config", conf)
		kill = func() { _ = exec.Command("docker", "kill", "-s", "KILL", name).Run() }
	}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := false
	stop = func() {
		if !done {
			done = true
			kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Logf("Vector, start %d:\n%s", start, out.String())
		}
	})
	waitUntil(t, 30*time.Second, "Vector", func() bool {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+vectorPort, time.Second)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
	return stop
}

// lines is what the collector wrote, day after day.
func (v *vectorCollector) lines(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(v.logs, "audit-????-??-??.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if s := strings.TrimSuffix(string(raw), "\n"); s != "" {
			out = append(out, strings.Split(s, "\n")...)
		}
	}
	return out
}

func (v *vectorCollector) has(t *testing.T, resource string) bool {
	t.Helper()
	return strings.Contains(strings.Join(v.lines(t), "\n"), `"resourceId":"`+resource+`"`)
}

// breakDisk puts a file where the directory of the lines was: nothing can be written any more.
func (v *vectorCollector) breakDisk(t *testing.T) (repair func()) {
	t.Helper()
	aside := v.logs + ".aside"
	if err := os.Rename(v.logs, aside); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v.dir, "logs", "", 0o600)
	return func() {
		t.Helper()
		if err := os.Remove(v.logs); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, v.logs); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresFlow_AuditExport_ToARealVector(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-vector")
	dsn := os.Getenv("TEST_DATABASE_URL")
	v := newVectorCollector(t, f.root)
	f.env = append(f.env, "AUDIT_EXPORT_URL=https://127.0.0.1:"+vectorPort+"/openbastion", "AUDIT_EXPORT_CA_FILE="+pki.CAFile(v.p.dir),
		"AUDIT_EXPORT_CERT_FILE="+pki.CertFile(v.p.dir, mtls.AuditService), "AUDIT_EXPORT_KEY_FILE="+pki.KeyFile(v.p.dir, mtls.AuditService))
	linked := func(when string) {
		t.Helper()
		out, err := verifyExport(t, f.bin, dsn, v.lines(t))
		if err != nil || !strings.Contains(out, "linked: export") || strings.Contains(out, "NOT compared") {
			t.Fatalf("%s: %v\n%s", when, err, out)
		}
	}

	stop := v.start(t)
	// Nobody writes there without a certificate of the authority: neither without one, nor with
	// one signed elsewhere.
	other := newTestPKI(t)
	stranger, err := tls.LoadX509KeyPair(pki.CertFile(other.dir, mtls.AuditService), pki.KeyFile(other.dir, mtls.AuditService))
	if err != nil {
		t.Fatal(err)
	}
	for name, cert := range map[string]*tls.Certificate{"none": {}, "a stranger's": &stranger} {
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: v.p.roots(),
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil }}}}
		// Refused after the client's part of the handshake: an alert, or a connection cut. Either way
		// no answer, and the line is looked for at the end.
		resp, err := client.Post("https://127.0.0.1:"+vectorPort+"/openbastion", "application/x-ndjson", strings.NewReader("{\"forged\":true}\n"))
		if err == nil {
			resp.Body.Close()
			t.Fatalf("certificate %s: Vector answered %d", name, resp.StatusCode)
		}
	}

	svc := f.start(t)
	f.emit(t, svc, "before")
	waitUntil(t, 10*time.Second, "the first event", func() bool { return v.has(t, "before") })

	// Killed while events leave: what it acknowledged is written.
	for i := range 3 {
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			for n := range 40 {
				if status, raw, err := call(f.emitter, http.MethodPost, svc.baseURL+"/audit/v1/emit-event",
					map[string]any{"actor_id": "user_a", "action": "session.connect", "resource_type": "session", "resource_id": fmt.Sprintf("killed_%d_%d", i, n), "success": true}); err != nil || status != http.StatusOK {
					t.Errorf("emit: %d %s, %v", status, raw, err)
				}
			}
		}()
		time.Sleep(time.Duration(40+60*i) * time.Millisecond)
		stop()
		<-sent
		stop = v.start(t)
		waitUntil(t, 30*time.Second, "the events after a kill", func() bool { return v.has(t, fmt.Sprintf("killed_%d_39", i)) })
		linked(fmt.Sprintf("after kill %d", i))
	}

	// It can no longer write: it says so, and the Audit Service sends again.
	repair := v.breakDisk(t)
	stop() // a file that is open is still written, whatever its directory became
	stop = v.start(t)
	f.emit(t, svc, "unwritten")
	waitUntil(t, 20*time.Second, "the refusal", func() bool { return strings.Contains(svc.out.String(), "the receiver answered 500") })
	repair()
	waitUntil(t, 40*time.Second, "the event once repaired", func() bool { return v.has(t, "unwritten") })
	linked("after a disk that could not be written")
	if strings.Contains(strings.Join(v.lines(t), "\n"), "forged") {
		t.Fatal("a line was accepted from a stranger")
	}

	rules := func() map[string]int {
		var lines []receivedLine
		for _, l := range v.lines(t) {
			lines = append(lines, receivedLine{l, "0 seconds"})
		}
		return firing(t, lines)
	}
	// Only the opening of the series, that someone must have expected.
	if got := rules(); len(got) != 1 || got["export_changed"] != 1 {
		t.Fatalf("rules: %v", got)
	}

	// Without its acknowledgements, Vector says yes and loses the line. The setting is what the
	// project's configuration is for; the loss is at least seen.
	stop()
	v.change(t, "acknowledgements:\n      enabled: true", "acknowledgements:\n      enabled: false", 1)
	repair = v.breakDisk(t)
	stop = v.start(t)
	f.emit(t, svc, "lost")
	waitUntil(t, 60*time.Second, "the cursor past the lost line", func() bool {
		var past bool
		if err := f.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM audit_export_cursor c JOIN audit_events e ON e.id = c.event_id WHERE e.resource_id = 'lost')`).Scan(&past); err != nil {
			t.Fatal(err)
		}
		return past
	})
	stop()
	repair()
	v.start(t)
	f.emit(t, svc, "after")
	waitUntil(t, 60*time.Second, "the event after the lost one", func() bool { return v.has(t, "after") })
	if v.has(t, "lost") {
		t.Fatal("nothing was lost: acknowledgements are not what keeps the lines, and the guide is wrong")
	}
	if out, err := verifyExport(t, f.bin, dsn, v.lines(t)); err == nil || !strings.Contains(out, "is missing") {
		t.Fatalf("the loss is not seen: %v\n%s", err, out)
	}
	if got := rules(); got["line_missing"] != 1 {
		t.Fatalf("rules: %v", got)
	}
}
