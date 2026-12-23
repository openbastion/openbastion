package objectlock

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// A certificate of the right authority is not enough: the store writes only to the service it was
// told, in its own trust domain, and presents its own certificate when it has one.
func TestTLS_TheServerMustBeTheServiceNamed(t *testing.T) {
	const domain = "test.openbastion"
	dir := t.TempDir()
	ca, err := pki.InitDir(dir, domain, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	credentials := func(service string) *mtls.Credentials {
		t.Helper()
		if _, err := pki.IssueToDir(ca, dir, service, pki.IssueOptions{TTL: 30 * time.Minute}); err != nil {
			t.Fatal(err)
		}
		c, err := mtls.NewCredentials(mtls.Settings{CertFile: pki.CertFile(dir, service), KeyFile: pki.KeyFile(dir, service), CAFile: pki.CAFile(dir), TrustDomain: domain})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	server := credentials("seaweedfs")
	client := credentials("audit-service")
	reached := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		w.Header().Set("ETag", `"e"`)
		w.Header().Set("x-amz-version-id", "v-1")
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*server.ClientCertificate()}, ClientAuth: tls.RequireAnyClientCert}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	put := func(service, trustDomain, caFile string, own *mtls.Credentials, within time.Duration) error {
		s, err := New(Config{Endpoint: srv.URL, Bucket: "proofs", AccessKey: "a", SecretKey: "s", CAFile: caFile,
			TLSService: service, TrustDomain: trustDomain, ClientCredentials: own,
			ValidKey: func(string) bool { return true }, MaxObjectBytes: 8})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), within)
		defer cancel()
		_, err = s.Put(ctx, "k", []byte("x"))
		return err
	}
	if err := put("seaweedfs", domain, pki.CAFile(dir), client, 10*time.Second); err != nil || reached != 1 {
		t.Fatalf("the service named: %v, %d requests", err, reached)
	}
	const refusal = 700 * time.Millisecond // the client retries a failed handshake until its deadline
	for name, err := range map[string]error{
		"another service of the same authority": put("video-recorder", domain, pki.CAFile(dir), client, refusal),
		"another trust domain":                  put("seaweedfs", "other.openbastion", pki.CAFile(dir), client, refusal),
		"an unknown authority":                  put("seaweedfs", domain, "", client, refusal),
		"no certificate of its own":             put("seaweedfs", domain, pki.CAFile(dir), nil, refusal),
	} {
		if err == nil {
			t.Errorf("%s: the object was written", name)
		}
	}
	if reached != 1 {
		t.Errorf("%d requests reached a server the store must not talk to", reached-1)
	}
}
