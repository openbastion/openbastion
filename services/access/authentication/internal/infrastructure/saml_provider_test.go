package infrastructure

// ADR-0243: what an administrator can declare of a SAML provider, and the request sent to it.

import (
	"compress/flate"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func goodEntry() SAMLEntryConfig {
	return SAMLEntryConfig{ID: "corp", Label: "Corp", EntityID: testEntity, SSOURL: "https://idp.example/sso?tenant=7", CertificateFile: "/c.pem", SPEntityID: testSP, ACSURL: testACS,
		GroupsAttribute: "groups", RoleMapFile: "/r"}
}

func loadSAML(t *testing.T, oidc string, entries ...SAMLEntryConfig) error {
	t.Helper()
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "providers.json")
	if err := os.WriteFile(p, []byte(`{"oidc": [`+oidc+`], "saml": `+string(raw)+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := LoadProvidersFile(p)
	if err == nil && len(f.SAML) != len(entries) {
		t.Fatalf("read %+v", f)
	}
	return err
}

func TestSAMLEntry_AMistakeStopsTheWholeFile(t *testing.T) {
	if err := loadSAML(t, "", goodEntry()); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		change func(*SAMLEntryConfig)
		want   string
	}{
		"no entity_id":                {func(e *SAMLEntryConfig) { e.EntityID = "" }, "entity_id is required"},
		"no certificate":              {func(e *SAMLEntryConfig) { e.CertificateFile = "" }, "certificate_file is required"},
		"no groups":                   {func(e *SAMLEntryConfig) { e.GroupsAttribute = "" }, "groups_attribute is required"},
		"no role map":                 {func(e *SAMLEntryConfig) { e.RoleMapFile = "" }, "role_map_file is required"},
		"an id that is not one":       {func(e *SAMLEntryConfig) { e.ID = "Corp:1" }, "the id is 1 to 32"},
		"its name is ours":            {func(e *SAMLEntryConfig) { e.SPEntityID = e.EntityID }, "they differ"},
		"sso_url in clear":            {func(e *SAMLEntryConfig) { e.SSOURL = "http://idp.example/sso" }, "https is required"},
		"acs_url in clear":            {func(e *SAMLEntryConfig) { e.ACSURL = strings.Replace(e.ACSURL, "https", "http", 1) }, "https is required"},
		"acs_url of another provider": {func(e *SAMLEntryConfig) { e.ACSURL = strings.Replace(e.ACSURL, "corp", "other", 1) }, "/auth/saml/corp/acs"},
		"acs_url with a query":        {func(e *SAMLEntryConfig) { e.ACSURL += "?a=b" }, "/auth/saml/corp/acs"},
		"an e-mail address as identifier": {func(e *SAMLEntryConfig) {
			e.SubjectAttribute = "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress"
		}, "somebody else"},
		"the mail OID as identifier": {func(e *SAMLEntryConfig) { e.SubjectAttribute = "urn:oid:0.9.2342.19200300.100.1.3" }, "somebody else"},
	} {
		t.Run(name, func(t *testing.T) {
			e := goodEntry()
			c.change(&e)
			if err := loadSAML(t, "", e); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
	other := goodEntry()
	other.ID, other.ACSURL = "corp2", strings.Replace(other.ACSURL, "corp", "corp2", 1)
	if err := loadSAML(t, "", goodEntry(), other); err == nil || !strings.Contains(err.Error(), "the same provider") {
		t.Fatalf("the same provider twice: %v", err)
	}
	oidc := `{"id": "corp", "label": "Corp", "issuer": "https://other.example", "client_id": "ob", "client_secret_file": "/s", "redirect_url": "https://ob.example/ui/", "role_map_file": "/r"}`
	if err := loadSAML(t, oidc, goodEntry()); err == nil || !strings.Contains(err.Error(), "declared twice") {
		t.Fatalf("an id taken by an OIDC entry: %v", err)
	}
}

func TestSAMLCertificate_AFileThatCannotBeTrustedIsRefused(t *testing.T) {
	s := rsaSigner(t)
	good := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.cert.Raw})
	weakKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Skipf("no 1024-bit key here: %v", err)
	}
	weak := newSigner(t, weakKey, samlNow, samlNow.Add(time.Hour))
	write := func(content []byte, mode os.FileMode) string {
		p := filepath.Join(t.TempDir(), "c.pem")
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	e := goodEntry()
	e.CertificateFile = write(good, 0o644)
	if p, err := NewSAMLProvider(e); err != nil || !p.Expiry().Equal(s.cert.NotAfter) {
		t.Fatalf("%v", err)
	}
	for name, path := range map[string]string{
		"writable by its group": write(good, 0o664), "writable by all": write(good, 0o646), "two certificates": write(append(append([]byte{}, good...), good...), 0o644),
		"not a certificate": write([]byte("nothing"), 0o644), "absent": "/does/not/exist", "a directory": t.TempDir(),
		"an RSA key of 1024 bits": write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: weak.cert.Raw}), 0o644),
	} {
		e.CertificateFile = path
		if _, err := NewSAMLProvider(e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	e.CertificateFile, e.NextCertificateFile = write(good, 0o644), write([]byte("nothing"), 0o644)
	if _, err := NewSAMLProvider(e); err == nil || !strings.Contains(err.Error(), "next_certificate_file") {
		t.Fatalf("a next certificate that is none: %v", err)
	}
}

func TestSAMLRequest_SaysWhoAsksAndWhereToAnswer(t *testing.T) {
	p := testProvider()
	p.ssoURL = "https://idp.example/sso?tenant=7"
	raw, err := p.AuthnRequestURL(testReq)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	if u.Host != "idp.example" || u.Query().Get("tenant") != "7" {
		t.Fatalf("sent to %s", raw)
	}
	b, _ := base64.StdEncoding.DecodeString(u.Query().Get("SAMLRequest"))
	xml, err := io.ReadAll(flate.NewReader(strings.NewReader(string(b))))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`ID="` + testReq + `"`, `AssertionConsumerServiceURL="` + testACS + `"`, testSP + "<", formatPersistent, `bindings:HTTP-POST"`} {
		if !strings.Contains(string(xml), want) {
			t.Errorf("%s is not in %s", want, xml)
		}
	}
}

func TestSAMLLoginStore_ACodeServesOnce(t *testing.T) {
	stores := map[string]domain.SAMLLoginRepository{"memory": NewInMemoryStore()}
	if dsn := os.Getenv("TEST_DATABASE_URL"); dsn != "" {
		db, err := OpenPostgres(context.Background(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		stores["PostgreSQL"] = NewPostgresStore(db)
	}
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			code := []byte(time.Now().String() + "-----------------")[:32]
			in := domain.SAMLLogin{CodeHash: code, Provider: "corp", Application: application.ApplicationUserPortal, BrowserChallenge: "c", Subject: "s", DisplayName: "Alice", Roles: []string{"dba", "ops"}, ExpiresAt: time.Now().Add(time.Minute).UTC().Truncate(time.Millisecond)}
			if err := store.SaveSAMLLogin(ctx, in); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var got []domain.SAMLLogin
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					l, err := store.TakeSAMLLogin(ctx, code)
					if err != nil && !errors.Is(err, domain.ErrAttemptNotFound) {
						t.Error(err)
					}
					if err == nil {
						mu.Lock()
						got = append(got, l)
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if len(got) != 1 {
				t.Fatalf("taken %d times", len(got))
			}
			l := got[0]
			if l.Provider != in.Provider || l.Application != in.Application || l.BrowserChallenge != "c" || l.Subject != "s" || l.DisplayName != "Alice" || strings.Join(l.Roles, ",") != "dba,ops" || !l.ExpiresAt.Equal(in.ExpiresAt) {
				t.Fatalf("%+v", l)
			}
		})
	}
}
