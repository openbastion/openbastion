package infrastructure

// Setting and verifying a password on an SSH target (ADR-0037).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/hostkey"
	"github.com/openbastion/openbastion/pkg/securemem"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// SSHTargetChanger is application.TargetChanger over SSH, with password authentication.
//
// The target must present its pinned host key (ADR-0039) before any secret is sent.
type SSHTargetChanger struct {
	Timeout time.Duration // per connection; 15 s when zero
	// Policy is what a target's address may be (ADR-0222); the zero value is the strict default.
	Policy targetdial.Policy
	// Sites reaches the targets of remote sites (ADR-0250); nil: none is.
	Sites agentlink.SiteDialer
}

func (c SSHTargetChanger) dial(ctx context.Context, target application.RotationTarget, user string, secret []byte) (*ssh.Client, error) {
	trust, err := hostkey.Parse(target.HostKey)
	if err != nil {
		return nil, fmt.Errorf("no usable pinned host key for %s: %w", target.Host, err)
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	d := targetdial.Dialer{Policy: c.Policy, Timeout: timeout}
	conn, err := agentlink.Through(d.DialContext, c.Sites, agentlink.TunnelRequest{Site: target.Site, Purpose: agentlink.PurposeRotation,
		AccountID: target.AccountID, ActorID: target.ActorID})(ctx, "tcp", target.Host)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	// x/crypto/ssh's password AuthMethod requires an immutable string. Keep this
	// unavoidable transient copy scoped to the handshake and drop every reference
	// immediately afterwards; the original byte slice remains owned by the caller.
	password := string(secret)
	authMethods := []ssh.AuthMethod{ssh.Password(password)}
	cfg := &ssh.ClientConfig{User: user, Auth: authMethods, Timeout: timeout}
	// The pinned key, or a certificate of the pinned authority for its name (ADR-0039, ADR-0048):
	// what the proxy checks too, by the same code.
	trust.Configure(cfg, nil)
	sc, chans, reqs, err := ssh.NewClientConn(conn, target.Host, cfg)
	cfg.Auth = nil
	authMethods = nil
	password = ""
	runtime.KeepAlive(secret)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sc, chans, reqs), nil
}

// SetPassword runs chpasswd on target as admin — through `sudo -S` when admin is not root, the
// admin's secret first on standard input — with "user:newSecret" as its only input line. The
// secret never appears on a command line. Its errors say whether anything was sent (ADR-0127); the
// connection is cut when ctx ends, so a target that never answers holds nothing.
func (c SSHTargetChanger) SetPassword(ctx context.Context, target application.RotationTarget, admin string, adminSecret []byte, user string, newSecret []byte) error {
	client, err := c.dial(ctx, target, admin, adminSecret)
	if err != nil {
		return fmt.Errorf("%w: the reconciliation account cannot log in to %s: %w", domain.ErrTargetUnreached, target.Host, err)
	}
	defer client.Close()
	defer context.AfterFunc(ctx, func() { _ = client.Close() })()
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrTargetUnreached, err)
	}
	defer session.Close()
	capacity := len(adminSecret) + len(user) + len(newSecret) + 3
	payload := make([]byte, 0, capacity)
	defer securemem.Zero(payload)
	cmd := "chpasswd"
	if admin != "root" {
		cmd = "sudo -S -p '' chpasswd"
		payload = append(payload, adminSecret...)
		payload = append(payload, '\n')
	}
	payload = append(payload, user...)
	payload = append(payload, ':')
	payload = append(payload, newSecret...)
	payload = append(payload, '\n')
	session.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	defer func() { securemem.Zero(stderr.Bytes()) }()
	session.Stderr = &stderr
	// The remote diagnostic is not needed to identify the failed operation and could echo input on a
	// misconfigured target. Keep it out of the error path.
	if err := session.Start(cmd); err != nil { // standard input is only read once the command started
		return fmt.Errorf("%w: chpasswd did not start on %s: %w", domain.ErrTargetUnreached, target.Host, err)
	}
	err = session.Wait()
	var exited *ssh.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exited):
		return fmt.Errorf("%w: chpasswd on %s: %w", domain.ErrTargetCommandFailed, target.Host, err)
	default:
		return fmt.Errorf("the answer of chpasswd on %s was lost: %w", target.Host, err)
	}
}

// Verify logs in to target as user with secret.
func (c SSHTargetChanger) Verify(ctx context.Context, target application.RotationTarget, user string, secret []byte) error {
	client, err := c.dial(ctx, target, user, secret)
	if err != nil {
		return err
	}
	return client.Close()
}
