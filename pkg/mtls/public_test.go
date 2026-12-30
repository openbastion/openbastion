package mtls_test

// The certificate of the public listener (ADR-0241 §10): browsers and reverse proxies check it as any
// other, no certificate is asked of them, and a renewed one is served without a restart.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// publicFiles writes a self-signed certificate for bastion.example, changed by change, and gives the
// environment that names it.
func publicFiles(t *testing.T, dir string, key any, change func(*x509.Certificate)) (func(string) string, *x509.Certificate) {
	t.Helper()
	if key == nil {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(t, err)
		key = k
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	must(t, err)
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "bastion"}, DNSNames: []string{"bastion.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if change != nil {
		change(template)
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicOf(key), key)
	must(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	must(t, err)
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))
	must(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	leaf, err := x509.ParseCertificate(der)
	must(t, err)
	return environment(map[string]string{"PUBLIC_TLS_CERT_FILE": certFile, "PUBLIC_TLS_KEY_FILE": keyFile}), leaf
}

func publicOf(key any) any {
	if k, ok := key.(*rsa.PrivateKey); ok {
		return &k.PublicKey
	}
	return &key.(*ecdsa.PrivateKey).PublicKey
}

func environment(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestPublic_NothingSetIsPlainHTTP_AndHalfOfItStopsTheService(t *testing.T) {
	if cert, err := mtls.PublicFromEnv(environment(nil)); cert != nil || err != nil {
		t.Fatalf("%v %v", cert, err)
	}
	both, _ := publicFiles(t, t.TempDir(), nil, nil)
	for _, only := range []string{"PUBLIC_TLS_CERT_FILE", "PUBLIC_TLS_KEY_FILE"} {
		if _, err := mtls.PublicFromEnv(environment(map[string]string{only: both(only)})); err == nil || !strings.Contains(err.Error(), "go together") {
			t.Errorf("only %s: %v", only, err)
		}
	}
	if _, err := mtls.PublicFromEnv(func(name string) string {
		if name == "TLS_RELOAD_INTERVAL" {
			return "never"
		}
		return both(name)
	}); err == nil || !strings.Contains(err.Error(), "TLS_RELOAD_INTERVAL") {
		t.Errorf("%v", err)
	}
}

func TestPublic_WhatABrowserWouldRefuseStopsTheService(t *testing.T) {
	short, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Skip("this Go makes no 1024-bit key: ", err)
	}
	for name, tt := range map[string]struct {
		key    any
		change func(*x509.Certificate)
		want   string
	}{
		"expired":           {nil, func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) }, "expired"},
		"not yet valid":     {nil, func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Minute) }, "not valid before"},
		"no host":           {nil, func(c *x509.Certificate) { c.DNSNames = nil }, "names no host"},
		"not for a server":  {nil, func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }, "not for a server"},
		"a short key":       {short, nil, "1024-bit"},
		"an address is one": {nil, func(c *x509.Certificate) { c.DNSNames, c.IPAddresses = nil, []net.IP{net.IPv4(10, 0, 0, 1)} }, ""},
		"no usage at all":   {nil, func(c *x509.Certificate) { c.ExtKeyUsage = nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			env, _ := publicFiles(t, t.TempDir(), tt.key, tt.change)
			_, err := mtls.PublicFromEnv(env)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("%v, want %q", err, tt.want)
			}
		})
	}
	a, _ := publicFiles(t, t.TempDir(), nil, nil)
	b, _ := publicFiles(t, t.TempDir(), nil, nil)
	if _, err := mtls.PublicFromEnv(environment(map[string]string{"PUBLIC_TLS_CERT_FILE": a("PUBLIC_TLS_CERT_FILE"), "PUBLIC_TLS_KEY_FILE": b("PUBLIC_TLS_KEY_FILE")})); err == nil {
		t.Fatal("the key of another certificate was accepted")
	}
}

func TestPublic_ServesPeopleOverTLS_AndNothingOlderNorInClear(t *testing.T) {
	env, leaf := publicFiles(t, t.TempDir(), nil, nil)
	cert, err := mtls.PublicFromEnv(env)
	must(t, err)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.Proto)) }))
	srv.TLS = cert.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	dial := func(change func(*tls.Config)) (tls.ConnectionState, error) {
		cfg := &tls.Config{RootCAs: roots, ServerName: "bastion.example", NextProtos: []string{"h2", "http/1.1"}}
		if change != nil {
			change(cfg)
		}
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), cfg)
		if err != nil {
			return tls.ConnectionState{}, err
		}
		defer conn.Close()
		return conn.ConnectionState(), nil
	}
	if state, err := dial(nil); err != nil || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "http/1.1" {
		t.Fatalf("a client without a certificate: %x %q %v", state.Version, state.NegotiatedProtocol, err)
	}
	if state, err := dial(func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 }); err != nil || state.Version != tls.VersionTLS12 {
		t.Fatalf("a proxy that speaks TLS 1.2: %v", err)
	}
	for name, change := range map[string]func(*tls.Config){
		"TLS 1.1": func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS10, tls.VersionTLS11 },
		"a cipher without authentication of the data": func(c *tls.Config) {
			c.MaxVersion, c.CipherSuites = tls.VersionTLS12, []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}
		},
		"another host": func(c *tls.Config) { c.ServerName = "elsewhere.example" },
	} {
		if _, err := dial(change); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	resp, err := http.Get("http://" + srv.Listener.Addr().String())
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("in clear: %d", resp.StatusCode)
		}
	}
}

func TestPublic_ARenewedCertificateIsServed_ABadOneIsNot(t *testing.T) {
	dir := t.TempDir()
	env, first := publicFiles(t, dir, nil, nil)
	sink := &logSink{}
	clock := time.Now()
	cert, err := mtls.NewPublicAt(env("PUBLIC_TLS_CERT_FILE"), env("PUBLIC_TLS_KEY_FILE"), 5*time.Second, func() time.Time { return clock }, sink.logf)
	must(t, err)
	served := func() *big.Int {
		t.Helper()
		c, err := cert.ServerTLS().GetCertificate(nil)
		must(t, err)
		return c.Leaf.SerialNumber
	}
	_, second := publicFiles(t, dir, nil, nil)
	if served().Cmp(first.SerialNumber) != 0 {
		t.Fatal("the files were read again before the interval")
	}
	clock = clock.Add(6 * time.Second)
	if served().Cmp(second.SerialNumber) != 0 || sink.count("reloaded the identity of the public listener") != 1 {
		t.Fatalf("the renewed certificate is not served: %v", sink.lines)
	}
	clock = clock.Add(6 * time.Second)
	if served(); sink.count("reloaded the identity") != 1 {
		t.Fatalf("files that did not change were loaded again: %v", sink.lines)
	}
	publicFiles(t, dir, nil, func(c *x509.Certificate) { c.DNSNames = nil })
	clock = clock.Add(6 * time.Second)
	if served().Cmp(second.SerialNumber) != 0 || sink.count("NOT reloading") != 1 {
		t.Fatalf("an unusable certificate replaced a good one: %v", sink.lines)
	}
	clock = second.NotAfter.Add(time.Second)
	served()
	if sink.count("EXPIRED") != 1 {
		t.Fatalf("the expiry is not said: %v", sink.lines)
	}
}
