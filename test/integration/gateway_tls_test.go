// What the Kubernetes chart needs of the services (ADR-0241), on real processes: the Gateway's own TLS for
// people (rule 10), and keys copied out of a Secret that others can read (rule 7).
package integration_test

import (
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestGatewayTLS_PeopleAreServedOverTLS_AndARenewedCertificateNeedsNoRestart(t *testing.T) {
	root, dir := repoRoot(t), t.TempDir()
	ca, err := pki.NewCA("openbastion.test", 48*time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	issue := func() *big.Int {
		t.Helper()
		leaf, err := ca.Issue("api-gateway", pki.IssueOptions{DNSNames: []string{"bastion.example"}})
		if err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string][]byte{keyFile: leaf.KeyPEM, certFile: leaf.CertPEM} {
			if err := os.WriteFile(file, content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return leaf.Cert.SerialNumber
	}
	first := issue()

	authn := startService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication"), "20890", "SKIP_DEMO_SEED=1")
	authCreateUser(t, authn.baseURL, "patient", "Patient", "patient-password-123", []string{"nobody"})
	bin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway")

	// Half of the setting, or a file that is not there, stops the Gateway: it never falls back to clear.
	for _, env := range []string{"PUBLIC_TLS_CERT_FILE=" + certFile, "PUBLIC_TLS_KEY_FILE=" + keyFile} {
		if out := runUntilExit(t, root, bin, "PORT=20891", env); !strings.Contains(out, "go together") {
			t.Fatalf("%s: %s", env, out)
		}
	}
	if out := runUntilExit(t, root, bin, "PORT=20891", "PUBLIC_TLS_CERT_FILE="+certFile, "PUBLIC_TLS_KEY_FILE="+dir+"/absent"); !strings.Contains(out, "PUBLIC_TLS_KEY_FILE") {
		t.Fatalf("no key: %s", out)
	}

	cmd := exec.Command(bin)
	cmd.Env = append(buildEnv(root), "PORT=20891", "AUTHENTICATION_URL="+authn.baseURL, "PUBLIC_TLS_CERT_FILE="+certFile, "PUBLIC_TLS_KEY_FILE="+keyFile, "TLS_RELOAD_INTERVAL=100ms")
	out := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.CertPEM())
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "bastion.example"}}}
	served := func() *big.Int {
		t.Helper()
		var last error
		for range 100 {
			resp, err := client.Get("https://127.0.0.1:20891/healthz")
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("/healthz: %d", resp.StatusCode)
				}
				return resp.TLS.PeerCertificates[0].SerialNumber
			}
			last = err
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("not served over TLS: %v\n%s", last, out.String())
		return nil
	}
	if served().Cmp(first) != 0 || !strings.Contains(out.String(), "listening on :20891 over TLS") {
		t.Fatalf("not the certificate of the files, or not said:\n%s", out.String())
	}
	resp, err := client.Post("https://127.0.0.1:20891/auth/login", "application/json", strings.NewReader(`{"username":"patient","password":"patient-password-123"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a login over TLS: %d", resp.StatusCode)
	}
	// In clear, nothing of the API answers: Go says 400 before any route.
	if plain, err := http.Get("http://127.0.0.1:20891/healthz"); err == nil {
		_ = plain.Body.Close()
		if plain.StatusCode != http.StatusBadRequest {
			t.Fatalf("in clear: %d", plain.StatusCode)
		}
	}

	second := issue()
	deadline := time.Now().Add(5 * time.Second)
	for served().Cmp(second) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the renewed certificate is not served:\n%s", out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The Broker refuses a key its group can read, as a Secret mounted for a non-root user is. Copied by the
// same image, the key is accepted.
func TestCopyKeys_AServiceTakesTheCopyOfAKeyItRefused(t *testing.T) {
	root, secret, private := repoRoot(t), t.TempDir(), t.TempDir()
	bin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker")
	content, err := os.ReadFile(testMetadataKeyFile())
	if err != nil {
		t.Fatal(err)
	}
	mounted, copied := filepath.Join(secret, "session-metadata.key"), filepath.Join(private, "session-metadata.key")
	if err := os.WriteFile(mounted, content, 0o440); err != nil {
		t.Fatal(err)
	}
	start := func(key string) string {
		return runUntilExit(t, root, bin, "PORT=20892", "DATABASE_URL=postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1", "SESSION_METADATA_HMAC_KEY_FILE="+key)
	}
	if out := start(mounted); !strings.Contains(out, "readable by its group") {
		t.Fatalf("the mounted key: %s", out)
	}
	if out, err := exec.Command(bin, "copy-keys", "--from", secret, "--to", private).CombinedOutput(); err != nil || strings.Contains(string(out), strings.TrimSpace(string(content))) {
		t.Fatalf("%v: %s", err, out)
	}
	// It goes on to the database, which is not there.
	if out := start(copied); strings.Contains(out, "SESSION_METADATA_HMAC_KEY_FILE") || !strings.Contains(out, "127.0.0.1:1") {
		t.Fatalf("the copied key: %s", out)
	}
}
