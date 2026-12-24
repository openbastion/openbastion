package sshcert_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
)

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func line(k ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) }

// ADR-0226: the authority splits the names at commas, so an identifier must never bring a second one.
func TestPrincipal_IsTheAccountAndNeverASecondName(t *testing.T) {
	if p, err := sshcert.Principal("acc_web-1"); err != nil || p != "openbastion-acc_web-1" {
		t.Fatalf("%q, %v", p, err)
	}
	if _, err := sshcert.Principal(strings.Repeat("a", 64)); err != nil {
		t.Fatalf("64 characters: %v", err)
	}
	for _, id := range []string{"", "acc_1,root", "acc 1", `acc"1`, "acc_1\nroot", "acc_1\n", "acc*", "é", strings.Repeat("a", 65)} {
		if p, err := sshcert.Principal(id); !errors.Is(err, sshcert.ErrAccountID) || p != "" {
			t.Errorf("%q gave %q, %v", id, p, err)
		}
	}
}

func TestAuthorizedKeysLine_IsReadByOpenSSHAsOneRestrictedAuthority(t *testing.T) {
	ca := signer(t).PublicKey()
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(sshcert.AuthorizedKeysLine("openbastion-acc_1", ca)))
	if err != nil || len(rest) != 0 || line(key) != line(ca) {
		t.Fatalf("%v", err)
	}
	if got := strings.Join(options, "|"); got != `restrict|pty|cert-authority|principals="openbastion-acc_1"` {
		t.Fatalf("options: %s", got)
	}
}

func TestParsePublicKey_OnePlainEd25519Key(t *testing.T) {
	k := signer(t).PublicKey()
	if got, err := sshcert.ParsePublicKey(line(k) + " comment\n"); err != nil || line(got) != line(k) {
		t.Fatal(err)
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ec, _ := ssh.NewPublicKey(other.Public())
	for name, bad := range map[string]string{"empty": "", "text": "hello", "another algorithm": line(ec),
		"two keys": line(k) + "\n" + line(k), "options": "cert-authority " + line(k)} {
		if _, err := sshcert.ParsePublicKey(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCheck_OnlyTheCertificateAskedFor(t *testing.T) {
	ca, rogue, own, other := signer(t), signer(t), signer(t).PublicKey(), signer(t).PublicKey()
	now := time.Unix(1_800_000_000, 0)
	asked := sshcert.Request{Key: own, Principal: "openbastion-acc_1", KeyID: "sess_1", TTL: time.Minute}
	at := func(d time.Duration) uint64 { return uint64(now.Add(d).Unix()) }
	make := func(by ssh.Signer, change func(*ssh.Certificate)) string {
		c := &ssh.Certificate{Key: own, CertType: ssh.UserCert, KeyId: "sess_1", ValidPrincipals: []string{"openbastion-acc_1"},
			ValidAfter: at(-30 * time.Second), ValidBefore: at(time.Minute), Permissions: ssh.Permissions{Extensions: map[string]string{"permit-pty": ""}}}
		if change != nil {
			change(c)
		}
		if err := c.SignCert(rand.Reader, by); err != nil {
			t.Fatal(err)
		}
		return line(c)
	}
	if _, err := sshcert.Check(make(ca, nil), ca.PublicKey(), asked, now); err != nil {
		t.Fatalf("the certificate asked for: %v", err)
	}
	if _, err := sshcert.Check(make(ca, func(c *ssh.Certificate) { c.ValidBefore = at(90 * time.Second); c.ValidAfter = at(0) }), ca.PublicKey(), asked, now); err != nil {
		t.Fatalf("an authority 30 s ahead: %v", err)
	}
	for name, change := range map[string]func(*ssh.Certificate){
		"a host certificate":           func(c *ssh.Certificate) { c.CertType = ssh.HostCert },
		"another key":                  func(c *ssh.Certificate) { c.Key = other },
		"the Unix user":                func(c *ssh.Certificate) { c.ValidPrincipals = []string{"root"} },
		"a second name":                func(c *ssh.Certificate) { c.ValidPrincipals = append(c.ValidPrincipals, "root") },
		"another session":              func(c *ssh.Certificate) { c.KeyId = "sess_2" },
		"agent forwarding too":         func(c *ssh.Certificate) { c.Extensions["permit-agent-forwarding"] = "" },
		"port forwarding, no terminal": func(c *ssh.Certificate) { c.Extensions = map[string]string{"permit-port-forwarding": ""} },
		"a terminal with a value":      func(c *ssh.Certificate) { c.Extensions["permit-pty"] = "x" },
		"no terminal":                  func(c *ssh.Certificate) { c.Extensions = nil },
		"an option not asked for":      func(c *ssh.Certificate) { c.CriticalOptions = map[string]string{"source-address": "10.0.0.1"} },
		"a forced command":             func(c *ssh.Certificate) { c.CriticalOptions = map[string]string{"force-command": "id"} },
		"a longer life":                func(c *ssh.Certificate) { c.ValidBefore = at(91 * time.Second) },
		"a later end, no longer life":  func(c *ssh.Certificate) { c.ValidAfter, c.ValidBefore = at(0), at(100*time.Second) },
		"an empty option":              func(c *ssh.Certificate) { c.CriticalOptions = map[string]string{"source-address": ""} },
		"no end":                       func(c *ssh.Certificate) { c.ValidBefore = ssh.CertTimeInfinity },
		"a start long ago":             func(c *ssh.Certificate) { c.ValidAfter = at(-61 * time.Second) },
		"an end before the start":      func(c *ssh.Certificate) { c.ValidAfter, c.ValidBefore = at(10*time.Second), at(-10*time.Second) },
		"already over":                 func(c *ssh.Certificate) { c.ValidAfter, c.ValidBefore = at(-30*time.Second), at(-time.Second) },
		"not started":                  func(c *ssh.Certificate) { c.ValidAfter = at(10 * time.Second) },
	} {
		if _, err := sshcert.Check(make(ca, change), ca.PublicKey(), asked, now); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := sshcert.Check(make(rogue, nil), ca.PublicKey(), asked, now); err == nil {
		t.Error("another authority was accepted")
	}
	if _, err := sshcert.Check(line(own), ca.PublicKey(), asked, now); err == nil {
		t.Error("a bare key was accepted")
	}
	// The body of a good certificate under a signature that is not its own.
	good, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(make(ca, nil)))
	forged := *(good.(*ssh.Certificate))
	forged.Serial++
	if _, err := sshcert.Check(line(&forged), ca.PublicKey(), asked, now); err == nil {
		t.Error("a changed certificate was accepted under the old signature")
	}

	asked.SourceAddress = "10.0.0.5"
	with := func(v string) func(*ssh.Certificate) {
		return func(c *ssh.Certificate) { c.CriticalOptions = map[string]string{"source-address": v} }
	}
	if _, err := sshcert.Check(make(ca, with("10.0.0.5")), ca.PublicKey(), asked, now); err != nil {
		t.Errorf("the source address asked for: %v", err)
	}
	for name, change := range map[string]func(*ssh.Certificate){"none": nil, "wider": with("0.0.0.0/0")} {
		if _, err := sshcert.Check(make(ca, change), ca.PublicKey(), asked, now); err == nil {
			t.Errorf("source address %s was accepted", name)
		}
	}
}

// Parse is all the proxy has: it knows neither the authority nor the time.
func TestParse_RefusesTheCertificateOfAnotherAccount(t *testing.T) {
	ca, own := signer(t), signer(t).PublicKey()
	for _, names := range [][]string{{"openbastion-acc_1"}, {"openbastion-acc_2"}, {"openbastion-acc_1", "root"}} {
		c := &ssh.Certificate{Key: own, CertType: ssh.UserCert, ValidPrincipals: names, ValidBefore: ssh.CertTimeInfinity}
		if err := c.SignCert(rand.Reader, ca); err != nil {
			t.Fatal(err)
		}
		_, err := sshcert.Parse(line(c), own, "openbastion-acc_1")
		if good := len(names) == 1 && names[0] == "openbastion-acc_1"; (err == nil) != good {
			t.Errorf("%v: %v", names, err)
		}
	}
}
