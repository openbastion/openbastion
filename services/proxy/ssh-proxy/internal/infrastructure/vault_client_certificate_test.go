package infrastructure_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
)

// ADR-0226: a fresh public key goes with every scope; its private half stays here, and only when a
// certificate comes back.
func TestVaultClient_MakesTheKeyOfTheCertificate(t *testing.T) {
	var asked map[string]any
	kind := "ssh-certificate"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = nil
		_ = json.NewDecoder(r.Body).Decode(&asked)
		if kind == "refused" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"ssh_public_key_required","error":"x"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"credential_type": kind, "credential_material": []byte("material")})
	}))
	defer server.Close()
	session := &infrastructure.VaultCredentialHTTPClient{BaseURL: server.URL, SSHCertificates: true}
	stored := &infrastructure.VaultCredentialHTTPClient{BaseURL: server.URL}
	fetch := func(c *infrastructure.VaultCredentialHTTPClient) (proxycore.Fetched, error) {
		return c.FetchCredential(context.Background(), "scope", "ssh-proxy")
	}

	seen := map[string]bool{}
	for range 2 {
		got, err := fetch(session)
		if err != nil || len(got.PrivateKey) != ed25519.PrivateKeySize {
			t.Fatalf("%d bytes, %v", len(got.PrivateKey), err)
		}
		sent, _ := asked["ssh_public_key"].(string)
		public, err := sshcert.ParsePublicKey(sent)
		if err != nil {
			t.Fatal(err)
		}
		own, _ := ssh.NewPublicKey(ed25519.PrivateKey(got.PrivateKey).Public())
		if string(own.Marshal()) != string(public.Marshal()) {
			t.Fatal("the key kept is not the key sent")
		}
		seen[sent] = true
	}
	if len(seen) != 2 {
		t.Fatal("the same key was used for two sessions")
	}
	if got, err := fetch(stored); err == nil {
		t.Fatalf("a certificate nobody asked for was accepted: %s", got.Type)
	}
	if _, sent := asked["ssh_public_key"]; sent {
		t.Fatal("a client that wants a stored secret sent a key")
	}
	kind = "password"
	if got, err := fetch(session); err != nil || got.PrivateKey != nil {
		t.Fatalf("a password came with a private key: %v", err)
	}
	kind = "refused"
	if _, err := fetch(stored); !errors.Is(err, proxycore.ErrNoStoredSecret) {
		t.Fatalf("%v", err)
	}
}
