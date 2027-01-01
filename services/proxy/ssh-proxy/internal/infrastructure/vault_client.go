package infrastructure

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/securemem"
)

// VaultCredentialHTTPClient implements proxycore.VaultClient by calling
// the password-vault's /vault/v1/fetch-credential — the single endpoint
// in the whole system that returns secret material (ADR-0003). Note there
// is no AuthorizeScope method here: ssh-proxy structurally cannot call
// VaultAuthorization, only VaultCredentialIssuance — the mirror image of
// session-broker's VaultAuthorizer, which structurally cannot call
// FetchCredential (see session-broker/internal/application's doc comment).
type VaultCredentialHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client

	// SSHCertificates: send a public key made for the session, so that an account that opens with a
	// certificate gets one (ADR-0226). False for a caller that can only use a stored secret: the
	// Vault then refuses such an account with ErrNoStoredSecret, and signs nothing.
	SSHCertificates bool
}

func (c *VaultCredentialHTTPClient) FetchCredential(ctx context.Context, scopeToken, callingProxyID string) (fetched proxycore.Fetched, err error) {
	body := fetchCredentialRequestBody{ScopeToken: scopeToken, CallingProxyID: callingProxyID}
	var private ed25519.PrivateKey
	if c.SSHCertificates {
		var public ed25519.PublicKey
		if public, private, err = ed25519.GenerateKey(rand.Reader); err != nil {
			return proxycore.Fetched{}, err
		}
		// Kept only by a certificate that is delivered.
		defer func() {
			if fetched.PrivateKey == nil {
				securemem.Zero(private)
			}
		}()
		sshPublic, err := ssh.NewPublicKey(public)
		if err != nil {
			return proxycore.Fetched{}, err
		}
		body.SSHPublicKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic)))
	}
	requestBody, _ := json.Marshal(body)
	defer securemem.Zero(requestBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/vault/v1/fetch-credential", bytes.NewReader(requestBody))
	if err != nil {
		return proxycore.Fetched{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return proxycore.Fetched{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		var refusal struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&refusal) == nil && refusal.Code == "ssh_public_key_required" {
			return proxycore.Fetched{}, proxycore.ErrNoStoredSecret
		}
	}
	if resp.StatusCode != http.StatusOK {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: status %d", resp.StatusCode)
	}
	const maxCredentialResponse = 1 << 20
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCredentialResponse+1))
	defer securemem.Zero(responseBody)
	if err != nil {
		return proxycore.Fetched{}, err
	}
	if len(responseBody) > maxCredentialResponse {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: response exceeds limit")
	}
	var out fetchCredentialResponseBody
	if err := json.Unmarshal(responseBody, &out); err != nil {
		securemem.Zero(out.CredentialMaterial)
		return proxycore.Fetched{}, err
	}
	if len(out.CredentialMaterial) == 0 {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: empty credential material")
	}
	if out.CredentialType == sshcert.CredentialType && private == nil {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: a certificate that was not asked for")
	}
	if out.CredentialType != sshcert.CredentialType {
		securemem.Zero(private)
		private = nil
	}
	return proxycore.Fetched{PrivateKey: private, Type: out.CredentialType, Material: out.CredentialMaterial, TargetHost: out.TargetHost, Site: out.Site, HostKey: out.HostKey, TargetUser: out.TargetUser, TLSCertificateSHA256: out.TLSCertificateSHA256, TargetDomain: out.TargetDomain}, nil
}

// The bodies of the Vault's fetch-credential, with the field names of VaultCredentialIssuance's
// messages (test/integration/contract_test.go holds them to it, ADR-0050).
type fetchCredentialRequestBody struct {
	ScopeToken     string `json:"scope_token"`
	CallingProxyID string `json:"calling_proxy_id"`
	SSHPublicKey   string `json:"ssh_public_key,omitempty"`
}

type fetchCredentialResponseBody struct {
	CredentialType       string `json:"credential_type"`
	CredentialMaterial   []byte `json:"credential_material"`
	TargetHost           string `json:"target_host"`
	Site                 string `json:"site"`
	HostKey              string `json:"host_key"`
	TargetUser           string `json:"target_user"`
	TLSCertificateSHA256 string `json:"tls_certificate_sha256"`
	TargetDomain         string `json:"target_domain"`
}
