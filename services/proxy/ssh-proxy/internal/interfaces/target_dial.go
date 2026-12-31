package interfaces

import (
	"context"
	"errors"
	"log"
	"net"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
)

// targetRefusalAuditTimeout bounds the writing of a refusal, which stands whatever it comes to.
const targetRefusalAuditTimeout = 2 * time.Second

// TargetRefusalAuditor writes session.target_refused (ADR-0222).
type TargetRefusalAuditor interface {
	AuditTargetRefused(ctx context.Context, actorID, sessionID string, details map[string]string) error
}

func (s *SSHServer) targets() *targetdial.Dialer {
	if s.Targets == nil {
		return &targetdial.Dialer{}
	}
	return s.Targets
}

// dialTarget opens the connection of a shell, a web terminal or a browser SFTP to the session's
// target. Its error is for the log alone.
func (s *SSHServer) dialTarget(ctx context.Context, pending *infrastructure.PendingSession) (net.Conn, error) {
	if !pending.ExpiresAt.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, pending.ExpiresAt)
		defer cancel()
	}
	if pending.Site != "" {
		return s.dialSite(ctx, pending)
	}
	conn, err := s.targets().DialContext(ctx, "tcp", pending.TargetHost)
	if err == nil {
		return conn, nil
	}
	log.Printf("ssh-proxy: session %s: the target was not connected to: %v", pending.SessionID, err)
	var refused *targetdial.RefusedError
	if errors.As(err, &refused) && s.TargetAudit != nil {
		details := refused.RefusalDetails()
		details["protocol"] = "ssh"
		if pending.AccountID != "" {
			details["account_id"] = pending.AccountID
		}
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), targetRefusalAuditTimeout)
		defer cancel()
		if auditErr := s.TargetAudit.AuditTargetRefused(auditCtx, pending.ActorID, pending.SessionID, details); auditErr != nil {
			log.Printf("ssh-proxy: session %s: the refusal of its target's address is not on the audit trail: %v", pending.SessionID, auditErr)
		}
	}
	return nil, err
}

// SiteDialer opens a connection to a target of a remote site (ADR-0250).
type SiteDialer interface {
	Dial(ctx context.Context, in agentlink.TunnelRequest) (net.Conn, error)
}

// dialSite goes through the agents of the site, or not at all: the address is the site's, and may be
// another machine's here. The agent judges it, and Agent Control writes the refusal.
func (s *SSHServer) dialSite(ctx context.Context, pending *infrastructure.PendingSession) (net.Conn, error) {
	if s.Sites == nil {
		return nil, &siteError{errors.New("this proxy has no Agent Control")}
	}
	conn, err := s.Sites.Dial(ctx, agentlink.TunnelRequest{Site: pending.Site, Address: pending.TargetHost, SessionID: pending.SessionID, ActorID: pending.ActorID, AccountID: pending.AccountID})
	if err != nil {
		log.Printf("ssh-proxy: session %s: the target was not connected to through site %s: %v", pending.SessionID, pending.Site, err)
		return nil, &siteError{err}
	}
	return conn, nil
}

type siteError struct{ error }

func (e *siteError) Unwrap() error { return e.error }

// siteUnreachable: the connection to the target was not even tried.
func siteUnreachable(err error) bool {
	if !errors.As(err, new(*siteError)) {
		return false
	}
	var said *agentlink.TunnelError
	return !errors.As(err, &said) || said.Code != agentlink.CodeTargetRefused && said.Code != agentlink.CodeTargetUnreachable
}

func unreachableMessage(err error) string {
	if siteUnreachable(err) {
		return siteUnreachableMessage
	}
	return targetUnreachableMessage
}

// unavailableReason is the same for a browser.
func unavailableReason(err error) string {
	if siteUnreachable(err) {
		return "site unavailable"
	}
	return "target unavailable"
}
