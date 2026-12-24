package infrastructure

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// exportAuthority signs the certificates of one test.
type exportAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	file string
}

func newExportAuthority(t *testing.T) *exportAuthority {
	t.Helper()
	a := &exportAuthority{}
	a.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "export test authority"}, NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, a.key.Public(), a.key)
	if err != nil {
		t.Fatal(err)
	}
	a.cert, _ = x509.ParseCertificate(der)
	a.file = filepath.Join(t.TempDir(), "ca.crt")
	writeExportFile(t, a.file, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	return a
}

func writeExportFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// issue writes a certificate for name, and its key, in dir.
func (a *exportAuthority) issue(t *testing.T, dir, name string) (certFile, keyFile string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	if ip := net.ParseIP(name); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, key.Public(), a.key)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	writeExportFile(t, certFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	writeExportFile(t, keyFile, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})))
	return certFile, keyFile
}

// receiver is an HTTPS server for name that wants a certificate of the authority when mutual.
func (a *exportAuthority) receiver(t *testing.T, name string, mutual bool, maxVersion uint16, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	certFile, keyFile := a.issue(t, t.TempDir(), name)
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS10, MaxVersion: maxVersion}
	if mutual {
		pool := x509.NewCertPool()
		pool.AddCert(a.cert)
		srv.TLS.ClientAuth, srv.TLS.ClientCAs = tls.RequireAndVerifyClientCert, pool
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

const exportToken = "a-token-that-must-not-be-logged"

func TestHTTPExport_ProvesWhoItIs_ByCertificateAndByToken_AndTakesTheRenewedOnes(t *testing.T) {
	a := newExportAuthority(t)
	var serials []string
	var got *http.Request
	var body string
	srv := a.receiver(t, "127.0.0.1", true, 0, func(w http.ResponseWriter, r *http.Request) {
		serials = append(serials, r.TLS.PeerCertificates[0].SerialNumber.String())
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		w.Header().Set("Connection", "close")
	})
	dir := t.TempDir()
	certFile, keyFile := a.issue(t, dir, "audit-service")
	tokenFile := filepath.Join(dir, "token")
	writeExportFile(t, tokenFile, exportToken+"\n")
	sink, err := NewHTTPExport(ExportConfig{URL: srv.URL + "/in?key=in-the-url", CAFile: a.file, CertFile: certFile, KeyFile: keyFile, TokenFile: tokenFile})
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		t.Helper()
		if status, err := sink.Send(context.Background(), []byte("{}\n")); status != 200 || err != nil {
			t.Fatalf("%d %v", status, err)
		}
	}
	send()
	if got.Method != http.MethodPost || got.URL.RequestURI() != "/in?key=in-the-url" || got.Header.Get("Content-Type") != "application/x-ndjson" ||
		got.Header.Get("Authorization") != "Bearer "+exportToken || body != "{}\n" {
		t.Fatalf("%s %s %v %q", got.Method, got.URL, got.Header, body)
	}
	if sink.Where() != srv.URL {
		t.Fatalf("where: %s", sink.Where())
	}
	a.issue(t, dir, "audit-service")
	writeExportFile(t, tokenFile, "another-token-of-this-service")
	send()
	if serials[0] == serials[1] || got.Header.Get("Authorization") != "Bearer another-token-of-this-service" {
		t.Fatalf("the renewed certificate or token was not taken: %q %q", serials, got.Header.Get("Authorization"))
	}
	// A token that is gone stops the export: nothing leaves without it.
	writeExportFile(t, tokenFile, "")
	if status, err := sink.Send(context.Background(), []byte("{}\n")); err == nil || len(serials) != 2 {
		t.Fatalf("%d %v", status, err)
	}
}

func TestHTTPExport_RefusesAReceiverThatIsNotTheOneNamed(t *testing.T) {
	a, other := newExportAuthority(t), newExportAuthority(t)
	tokenFile := filepath.Join(t.TempDir(), "token")
	writeExportFile(t, tokenFile, exportToken)
	asked := 0
	count := func(http.ResponseWriter, *http.Request) { asked++ }
	for name, c := range map[string]struct {
		srv *httptest.Server
		ca  string
	}{
		"a certificate for another name": {a.receiver(t, "siem.test", false, 0, count), a.file},
		"an unknown authority":           {other.receiver(t, "127.0.0.1", false, 0, count), a.file},
		"not known to the system":        {a.receiver(t, "127.0.0.1", false, 0, count), ""},
		"TLS 1.1":                        {a.receiver(t, "127.0.0.1", false, tls.VersionTLS11, count), a.file},
	} {
		sink, err := NewHTTPExport(ExportConfig{URL: c.srv.URL + "/secret-path", CAFile: c.ca, TokenFile: tokenFile})
		if err != nil {
			t.Fatal(err)
		}
		status, err := sink.Send(context.Background(), []byte("{}\n"))
		if err == nil || asked != 0 {
			t.Fatalf("%s: %d, %v, %d requests", name, status, err, asked)
		}
		if strings.Contains(err.Error(), "secret-path") || strings.Contains(err.Error(), exportToken) {
			t.Fatalf("%s: the error tells a secret: %v", name, err)
		}
	}
	// A redirection is an answer, not an instruction.
	target := a.receiver(t, "127.0.0.1", false, 0, count)
	srv := a.receiver(t, "127.0.0.1", false, 0, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	})
	sink, err := NewHTTPExport(ExportConfig{URL: srv.URL, CAFile: a.file, TokenFile: tokenFile})
	if err != nil {
		t.Fatal(err)
	}
	if status, err := sink.Send(context.Background(), []byte("{}\n")); status != 307 || err != nil || asked != 0 {
		t.Fatalf("%d, %v, %d requests to the other address", status, err, asked)
	}
}

func TestNewHTTPExport_RefusesWhatCannotBeUsed(t *testing.T) {
	a := newExportAuthority(t)
	dir := t.TempDir()
	certFile, keyFile := a.issue(t, dir, "audit-service")
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		writeExportFile(t, p, content)
		return p
	}
	token := file("token", exportToken)
	const u = "https://siem.test/in?key=in-the-url"
	for name, c := range map[string]ExportConfig{
		"no proof of identity":    {URL: u},
		"no proof, CA alone":      {URL: u, CAFile: a.file},
		"certificate without key": {URL: u, CertFile: certFile, TokenFile: token},
		"key without certificate": {URL: u, KeyFile: keyFile, TokenFile: token},
		"key of another":          {URL: u, CertFile: certFile, KeyFile: token},
		"certificate over http":   {URL: "http://127.0.0.1:1/in", CertFile: certFile, KeyFile: keyFile},
		"http to another host":    {URL: "http://siem.test/in?key=in-the-url", TokenFile: token},
		"credentials in the URL":  {URL: "https://user:in-the-url@siem.test/", TokenFile: token},
		"host too long":           {URL: "https://" + strings.Repeat("a", 300) + "/", TokenFile: token},
		"no CA file":              {URL: u, CAFile: filepath.Join(dir, "none"), TokenFile: token},
		"empty CA file":           {URL: u, CAFile: file("empty", ""), TokenFile: token},
		"no token file":           {URL: u, TokenFile: filepath.Join(dir, "none")},
		"short token":             {URL: u, TokenFile: file("short", "in-the-token")},
		"long token":              {URL: u, TokenFile: file("long", strings.Repeat("a", 4097))},
		"two lines":               {URL: u, TokenFile: file("two", "in-the-token-1234\nX-Injected: 1")},
		"a space":                 {URL: u, TokenFile: file("space", "in-the-token 1234567")},
		"not ASCII":               {URL: u, TokenFile: file("utf8", "in-the-token-é-1234567")},
	} {
		_, err := NewHTTPExport(c)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if s := err.Error(); strings.Contains(s, "in-the-") {
			t.Errorf("%s: the error tells a secret: %v", name, err)
		}
	}
	for name, c := range map[string]ExportConfig{
		"token":            {URL: u, TokenFile: token},
		"certificate":      {URL: u, CertFile: certFile, KeyFile: keyFile},
		"token over local": {URL: "http://127.0.0.1:1/in", TokenFile: token},
	} {
		if _, err := NewHTTPExport(c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
