package transit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// SSHSignRequest asks the SSH secrets engine of the same server for a user certificate (ADR-0226).
type SSHSignRequest struct {
	Mount, Role   string
	PublicKey     string // one authorized_keys line
	Principal     string // one name: the engine splits it at commas, the caller refuses them
	KeyID         string
	TTL           time.Duration
	SourceAddress string // "" for none
}

// CheckSSHRole says whether mount and role can be put in a path.
func CheckSSHRole(mount, role string) error {
	if !mountPattern.MatchString(mount) {
		return errors.New("the mount of the SSH engine must be a plain path")
	}
	if !namePattern.MatchString(role) {
		return errors.New("the role of the SSH engine must be 1 to 128 letters, digits, '-' or '_'")
	}
	return nil
}

// SignSSHKey returns the certificate as the server gave it: the caller checks it.
func (c *Client) SignSSHKey(ctx context.Context, r SSHSignRequest) (string, error) {
	if err := CheckSSHRole(r.Mount, r.Role); err != nil {
		return "", err
	}
	options := map[string]string{}
	if r.SourceAddress != "" {
		options["source-address"] = r.SourceAddress
	}
	var out struct {
		Data struct {
			SignedKey string `json:"signed_key"`
		} `json:"data"`
	}
	err := c.do(ctx, "ssh sign", http.MethodPost, "/v1/"+r.Mount+"/sign/"+r.Role, map[string]any{
		"public_key": r.PublicKey, "valid_principals": r.Principal, "key_id": r.KeyID, "cert_type": "user",
		"ttl": fmt.Sprintf("%ds", int(r.TTL/time.Second)), "extensions": map[string]string{"permit-pty": ""}, "critical_options": options,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.Data.SignedKey == "" {
		return "", errors.New("transit ssh sign: the answer holds no certificate")
	}
	return out.Data.SignedKey, nil
}
