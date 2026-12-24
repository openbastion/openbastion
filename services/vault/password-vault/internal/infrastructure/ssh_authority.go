package infrastructure

import (
	"context"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/transit"
)

// OpenBaoSSHSigner has the SSH secrets engine of OpenBao sign (ADR-0226), over the connection and the
// login the Vault already has for Transit.
type OpenBaoSSHSigner struct {
	Client      *transit.Client
	Mount, Role string
}

func (s OpenBaoSSHSigner) SignSSHKey(ctx context.Context, asked sshcert.Request) (string, error) {
	return s.Client.SignSSHKey(ctx, transit.SSHSignRequest{
		Mount: s.Mount, Role: s.Role, PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(asked.Key))),
		Principal: asked.Principal, KeyID: asked.KeyID, TTL: asked.TTL, SourceAddress: asked.SourceAddress,
	})
}
