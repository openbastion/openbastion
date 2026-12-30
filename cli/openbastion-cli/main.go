// Command openbastion-cli is the operator's tool (ADR-0033). It speaks to the internal routes
// under the admin-cli identity, from the certificate the environment names (INTERNAL_TLS,
// TLS_CERT_FILE, TLS_KEY_FILE, TLS_CA_FILE — as every service). It does what a new
// installation cannot do through the public API: create the first users, and verify the audit
// chain.
//
//	openbastion-cli user create -authn unix:///run/openbastion/authentication/internal.sock -username alice -roles platform-admin,vault-admin < password
//	openbastion-cli user disable -authn unix:///run/openbastion/authentication/internal.sock -username alice -reason "left the company"
//	openbastion-cli audit verify-chain -audit unix:///run/openbastion/audit-service/internal.sock
//
// A password is read from standard input, never from an argument (an argument is in the
// process list and the shell history).
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "openbastion-cli:", err)
		os.Exit(1)
	}
}

// client is an http.Client that reaches exactly one peer, which must prove it is `service`, and what
// its URLs begin with: address, or https://<service> for a Unix socket (ADR-0235).
func client(address, service string) (*http.Client, string, error) {
	rt, err := mtls.Setup(mtls.AdminCLI)
	if err != nil {
		return nil, "", err
	}
	if !rt.Enabled() {
		return nil, "", errors.New("INTERNAL_TLS must be required: the internal routes are reached only under the admin-cli identity")
	}
	u, err := rt.Upstream(service, address)
	if err != nil {
		return nil, "", err
	}
	u.Client.Transport = &retryRefused{next: u.Client.Transport, limit: 20 * time.Second}
	return u.Client, u.BaseURL, nil
}

// retryRefused sends a request again while its connection is refused, which is before anything of it is
// sent. On Kubernetes this command is a pod of its own (deploy/helm/admin-cli.sh), and a cluster may apply
// its network policies to a new pod a moment after it starts, not at the same moment in front of each
// instance of the peer: that one connection was taken says nothing of the next.
type retryRefused struct {
	next  http.RoundTripper
	limit time.Duration
}

func (r *retryRefused) RoundTrip(req *http.Request) (*http.Response, error) {
	for deadline := time.Now().Add(r.limit); ; {
		resp, err := r.next.RoundTrip(req)
		if !errors.Is(err, syscall.ECONNREFUSED) || req.URL.Port() == "" || // a Unix socket has no port
			time.Now().After(deadline) || (req.Body != nil && req.GetBody == nil) {
			return resp, err
		}
		select {
		case <-req.Context().Done():
			return nil, err
		case <-time.After(200 * time.Millisecond):
		}
		if req.Body != nil {
			body, bodyErr := req.GetBody()
			if bodyErr != nil {
				return nil, err
			}
			req = req.Clone(req.Context())
			req.Body = body
		}
	}
}

func userCreate(authn, username, display, roles string, stdin io.Reader, stdout io.Writer) error {
	if authn == "" || username == "" || roles == "" {
		return errors.New("user create needs -authn, -username and -roles")
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("user create reads the password from standard input, and it is empty")
	}
	if display == "" {
		display = username
	}
	list := roleList(roles)
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"username": username, "displayName": display, "password": password, "roles": list})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/users", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("user create: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &created)
	fmt.Fprintf(stdout, "user %s created (%s) with roles %s\n", username, created.ID, strings.Join(list, ","))
	return nil
}

// userDisable ends every access of an account, whoever vouches for it (ADR-0229): its tokens, its
// logins under way, its trusted devices and its sessions. Its history and its keys stay.
func userDisable(authn, username, reason string, stdout io.Writer) error {
	if err := userChange(authn, "disable", username, map[string]any{"username": username, "reason": reason}, reason, http.StatusNoContent, nil); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s is disabled: its tokens and its logins are refused, its sessions are being cut\n", username)
	return nil
}

// userEnable lets a disabled account sign in again, with the keys and the second factor it had.
func userEnable(authn, username, reason string, stdout io.Writer) error {
	var out struct {
		Enabled *bool `json:"enabled"`
	}
	if err := userChange(authn, "enable", username, map[string]any{"username": username, "reason": reason}, reason, http.StatusOK, &out); err != nil {
		return err
	}
	switch {
	case out.Enabled == nil:
		return errors.New("user enable: the answer cannot be read")
	case *out.Enabled:
		fmt.Fprintf(stdout, "%s can sign in again; the tokens it had stay refused\n", username)
	default:
		fmt.Fprintf(stdout, "%s was not disabled: nothing was changed\n", username)
	}
	return nil
}

// userSetRoles replaces the roles of a local account. Those of another come from its provider.
func userSetRoles(authn, username, roles, reason string, stdout io.Writer) error {
	list := roleList(roles)
	var out struct {
		Added   []string `json:"added"`
		Removed []string `json:"removed"`
	}
	if err := userChange(authn, "roles", username, map[string]any{"username": username, "roles": list, "reason": reason}, reason, http.StatusOK, &out); err != nil {
		return err
	}
	if len(out.Added)+len(out.Removed) == 0 {
		fmt.Fprintf(stdout, "%s already has these roles: nothing was changed\n", username)
		return nil
	}
	fmt.Fprintf(stdout, "%s: roles added [%s] (from its next login), removed [%s] (at once)\n", username, strings.Join(out.Added, ","), strings.Join(out.Removed, ","))
	return nil
}

// userActivationCode gives a local account a new activation code: its holder chooses a password with it
// (POST /auth/activate). It is shown once, here; the password of now stands until it is used.
func userActivationCode(authn, username, reason string, stdout io.Writer) error {
	var out struct {
		Code      string    `json:"activation_code"`
		ExpiresAt time.Time `json:"activation_code_expires_at"`
	}
	if err := userChange(authn, "activation-code", username, map[string]any{"username": username, "reason": reason}, reason, http.StatusOK, &out); err != nil {
		return err
	}
	if out.Code == "" {
		return errors.New("user activation-code: the answer cannot be read")
	}
	fmt.Fprintf(stdout, "activation code of %s, for one use, until %s:\n%s\n", username, out.ExpiresAt.Format(time.RFC3339), out.Code)
	return nil
}

func userChange(authn, route, username string, body map[string]any, reason string, want int, out any) error {
	name := map[string]string{"disable": "user disable", "enable": "user enable", "roles": "user set-roles", "activation-code": "user activation-code"}[route]
	if authn == "" || username == "" || reason == "" {
		return errors.New(name + " needs -authn, -username and -reason")
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(body)
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/users/"+route, "application/json", bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != want {
		return fmt.Errorf("%s: status %d: %s", name, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return errors.New(name + ": the answer cannot be read")
	}
	return nil
}

func roleList(roles string) []string {
	list := []string{}
	for _, r := range strings.Split(roles, ",") {
		if r = strings.TrimSpace(r); r != "" {
			list = append(list, r)
		}
	}
	return list
}

func verifyChain(audit string, stdout io.Writer) error {
	if audit == "" {
		return errors.New("audit verify-chain needs -audit")
	}
	c, audit, err := client(audit, mtls.AuditService)
	if err != nil {
		return err
	}
	resp, err := c.Get(strings.TrimRight(audit, "/") + "/audit/v1/verify-chain")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the audit chain does not verify: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	fmt.Fprintf(stdout, "the audit chain verifies: %s\n", strings.TrimSpace(string(raw)))
	return nil
}

// mfaEnrollmentCode issues a one-time code with which an account enrolls its second factor
// (ADR-0062): for a local account by its name, for a directory account by its login name — at
// the directory directoryID of IDENTITY_PROVIDERS_FILE when there are several (ADR-0076). The
// code is shown once, here; give it to the user by another channel than the password.
func mfaEnrollmentCode(authn, local, directory, directoryID string, stdout io.Writer) error {
	if authn == "" || (local == "") == (directory == "") {
		return errors.New("mfa enrollment-code needs -authn and one of -local or -directory")
	}
	if directoryID != "" && directory == "" {
		return errors.New("mfa enrollment-code: -directory-id goes with -directory")
	}
	source, name := "local", local
	if directory != "" {
		source, name = "ldap", directory
		if directoryID != "" {
			source = "ldap:" + directoryID
		}
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"source": source, "loginName": name})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/mfa/enrollment-codes", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mfa enrollment-code: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		EnrollmentCode string `json:"enrollmentCode"`
		ExpiresAt      string `json:"expiresAt"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.EnrollmentCode == "" {
		return errors.New("mfa enrollment-code: the answer holds no code")
	}
	fmt.Fprintf(stdout, "enrollment code for %s account %s, valid until %s (shown once):\n%s\n", source, name, out.ExpiresAt, out.EnrollmentCode)
	return nil
}

// authUnlock lifts the lock of a login identifier (ADR-0181 §7): a local one by -username, a
// directory one by -directory, at -directory-id when there are several. The identifier need not be
// an account's: one without an account is locked as any other.
func authUnlock(authn, username, directory, directoryID string, stdout io.Writer) error {
	if authn == "" || (username == "") == (directory == "") {
		return errors.New("auth unlock needs -authn and one of -username or -directory")
	}
	if directoryID != "" && directory == "" {
		return errors.New("auth unlock: -directory-id goes with -directory")
	}
	source, name := "local", username
	if directory != "" {
		source, name = "ldap", directory
		if directoryID != "" {
			source = "ldap:" + directoryID
		}
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"source": source, "loginName": name})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/lockout/clear", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth unlock: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Cleared *bool `json:"cleared"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Cleared == nil {
		return errors.New("auth unlock: the answer cannot be read")
	}
	if *out.Cleared {
		fmt.Fprintf(stdout, "the %s identifier %q is unlocked; its failures are forgotten\n", source, name)
	} else {
		fmt.Fprintf(stdout, "the %s identifier %q had no failure to forget\n", source, name)
	}
	return nil
}

// mfaReset forgets an account's second factor (a lost device); it enrolls again with a new code.
func mfaReset(authn, username string, stdout io.Writer) error {
	if authn == "" || username == "" {
		return errors.New("mfa reset needs -authn and -username")
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"username": username})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/mfa/reset", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("mfa reset: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	fmt.Fprintf(stdout, "the second factor of %s was reset: it enrolls again with a new enrollment code\n", username)
	return nil
}

// mfaKeys lists an account's security keys (ADR-0066): which one to revoke when one is lost.
func mfaKeys(authn, username string, stdout io.Writer) error {
	if authn == "" || username == "" {
		return errors.New("mfa keys needs -authn and -username")
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"username": username})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/mfa/keys", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mfa keys: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return printKeys(raw, username, stdout)
}

// printKeys writes the keys of an account as the Authentication Service listed them: each with its
// kind (ADR-0176) — a passkey signs in without a password, a security key is a second factor only.
func printKeys(raw []byte, username string, stdout io.Writer) error {
	var out struct {
		Keys []struct {
			KeyID, Name, Kind, CreatedAt, LastUsedAt string
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return errors.New("mfa keys: the answer cannot be read")
	}
	if len(out.Keys) == 0 {
		fmt.Fprintf(stdout, "%s has no security key\n", username)
		return nil
	}
	for _, k := range out.Keys {
		last := k.LastUsedAt
		if last == "" {
			last = "never"
		}
		kind := k.Kind
		switch kind {
		case "passkey", "security-key":
		case "":
			kind = "security-key" // a service from before ADR-0176
		default:
			kind = "unknown"
		}
		// The name is its holder's text (ADR-0175): quoted, so that nothing in it drives the terminal.
		fmt.Fprintf(stdout, "%s  %s  name %q  enrolled %s  last used %s\n", k.KeyID, kind, k.Name, k.CreatedAt, last)
	}
	return nil
}

// mfaRevokeKey revokes one security key of an account (ADR-0066); the others stay.
func mfaRevokeKey(authn, username, key string, stdout io.Writer) error {
	if authn == "" || username == "" || key == "" {
		return errors.New("mfa revoke-key needs -authn, -username and -key")
	}
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"username": username, "keyId": key})
	resp, err := c.Post(strings.TrimRight(authn, "/")+"/auth/v1/mfa/revoke-key", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("mfa revoke-key: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	fmt.Fprintf(stdout, "the key %s of %s was revoked; its other keys stay\n", key, username)
	return nil
}
