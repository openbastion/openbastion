package interfaces_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

type certificateSigner struct {
	key  ssh.Signer
	down bool
}

func (c *certificateSigner) SignSSHKey(_ context.Context, r sshcert.Request) (string, error) {
	if c.down {
		return "", errors.New("dial tcp 10.9.8.7:8200: refused")
	}
	cert := &ssh.Certificate{Key: r.Key, CertType: ssh.UserCert, KeyId: r.KeyID, ValidPrincipals: []string{r.Principal},
		ValidBefore: uint64(time.Now().Add(r.TTL).Unix()), ValidAfter: uint64(time.Now().Unix()), Permissions: ssh.Permissions{Extensions: map[string]string{"permit-pty": ""}}}
	err := cert.SignCert(rand.Reader, c.key)
	return string(ssh.MarshalAuthorizedKey(cert)), err
}

// ADR-0226: what each route answers for an account that opens with a certificate.
func TestSSHCertificateHTTP(t *testing.T) {
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, okAudit{})
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewSignerFromKey(private)
	routes := interfaces.NewHTTPServer(svc).Routes()
	call := func(method, path string, body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(raw)))
		return rec
	}
	onboard := func(id string, extra map[string]any) *httptest.ResponseRecorder {
		body := map[string]any{"id": id, "name": id, "username": "root", "targetHost": "10.0.0.5:22", "protocol": "ssh", "rotationPolicy": "manual",
			"sshAuthentication": "certificate", "hostKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"}
		for k, v := range extra {
			body[k] = v
		}
		return call(http.MethodPost, "/vault/v1/onboard-account", body)
	}
	if rec := onboard("acc_c", nil); rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "SSH_CA_MOUNT") {
		t.Fatalf("without an authority: %d %s", rec.Code, rec.Body)
	}
	signer := &certificateSigner{key: key}
	if err := svc.WithSSHAuthority(context.Background(), application.SSHAuthority{Signer: signer, PublicKey: key.PublicKey(), TTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	for id, extra := range map[string]map[string]any{"acc_1,root": nil, "acc_x": {"rotationPolicy": "post_use"}} {
		if rec := onboard(id, extra); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
	if rec := onboard("acc_c", nil); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := onboard("acc_p", map[string]any{"sshAuthentication": "", "initialSecret": []byte("pw")}); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	read := func(id string) map[string]any {
		var out map[string]any
		_ = json.NewDecoder(call(http.MethodGet, "/vault/v1/accounts/"+id, nil).Body).Decode(&out)
		return out
	}
	if a := read("acc_c"); a["sshAuthentication"] != "certificate" || a["sshAuthorityLine"] != sshcert.AuthorizedKeysLine("openbastion-acc_c", key.PublicKey()) {
		t.Fatalf("%v", a)
	}
	if a := read("acc_p"); a["sshAuthentication"] != "password" || a["sshAuthorityLine"] != sshcert.AuthorizedKeysLine("openbastion-acc_p", key.PublicKey()) {
		t.Fatalf("%v", a)
	}
	if rec := call(http.MethodPost, "/vault/v1/rotate", map[string]any{"accountId": "acc_c"}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no stored secret") {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body)
	}

	redeem := func(publicKey string) *httptest.ResponseRecorder {
		var scope struct {
			ScopeToken string `json:"scope_token"`
		}
		_ = json.NewDecoder(call(http.MethodPost, "/vault/v1/authorize-scope", map[string]any{"session_id": "sess_1", "privileged_account_id": "acc_c", "proxy_service_id": "ssh-proxy", "ttl_seconds": 60}).Body).Decode(&scope)
		return call(http.MethodPost, "/vault/v1/fetch-credential", map[string]any{"scope_token": scope.ScopeToken, "calling_proxy_id": "ssh-proxy", "ssh_public_key": publicKey})
	}
	public := string(ssh.MarshalAuthorizedKey(key.PublicKey()))
	if rec := redeem(""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"ssh_public_key_required"`) {
		t.Fatalf("without a key: %d %s", rec.Code, rec.Body)
	}
	if rec := redeem(public); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"credential_type":"ssh-certificate"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Conversion: explicit, one way, and the answer says what the account has become.
	convert := func(id string, body map[string]any) *httptest.ResponseRecorder {
		return call(http.MethodPut, "/vault/v1/accounts/"+id+"/ssh-authentication", body)
	}
	yes := map[string]any{"sshAuthentication": "certificate", "eraseStoredPassword": true}
	for _, body := range []map[string]any{nil, {"sshAuthentication": "certificate"}, {"sshAuthentication": "password", "eraseStoredPassword": true}, {"sshAuthentication": "certificate", "eraseStoredPassword": "yes"}} {
		if rec := convert("acc_p", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "erased for good") {
			t.Fatalf("%v: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := onboard("acc_r", map[string]any{"sshAuthentication": "", "initialSecret": []byte("pw"), "reconciliationAccountId": "acc_p"}); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := convert("acc_p", yes); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "reconciliation account") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := convert("acc_none", yes); rec.Code != http.StatusNotFound {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPost, "/vault/v1/accounts/acc_r/ssh-authentication", yes); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	signer.down = true
	if rec := convert("acc_r", yes); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.7") || read("acc_r")["sshAuthentication"] != "password" {
		t.Fatalf("authority down: %d %s", rec.Code, rec.Body)
	}
	signer.down = false
	if rec := convert("acc_r", yes); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sshAuthentication":"certificate"`) || read("acc_r")["sshAuthentication"] != "certificate" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	signer.down = true
	if rec := redeem(public); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.7") {
		t.Fatalf("authority down: %d %s", rec.Code, rec.Body)
	}
}
