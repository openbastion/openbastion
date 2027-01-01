package application

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// loginClockSkew is how far the clock of a target may be from this one.
const loginClockSkew = 2 * time.Minute

// HostLogin is a login a Security Agent saw on a host, whose certificate names a session (ADR-0251 (b)).
type HostLogin struct {
	SessionID string
	Site      string
	Addresses []string // of the host, without a port, as its accounts name them
	Account   string   // it was opened as
	At        time.Time
}

// RecogniseLogin says whether that login is the session it claims to be: one that exists, on this host, as
// this account, and that was open then. why, empty if it is, is one word of the contract. An error is not
// an answer: nobody knows.
func (s *SessionBrokerService) RecogniseLogin(ctx context.Context, l HostLogin) (why string, err error) {
	sess, err := s.sessions.Get(ctx, l.SessionID)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
		return "unknown_session", nil // a row whose MAC does not verify proves no session
	}
	if err != nil {
		return "", fmt.Errorf("%w (reading the session: %v)", domain.ErrUnavailable, err)
	}
	if sess.Protocol != "ssh" {
		return "unknown_session", nil
	}
	from, until := sess.CreatedAt, sess.ExpiresAt
	if sess.DecidedAt != nil {
		from = *sess.DecidedAt
	}
	if sess.TerminatedAt != nil && sess.TerminatedAt.Before(until) {
		until = *sess.TerminatedAt
	}
	if sess.Status == domain.StatusPendingApproval || sess.Status == domain.StatusDenied || l.At.Before(from.Add(-loginClockSkew)) || l.At.After(until.Add(loginClockSkew)) {
		return "not_open", nil
	}
	target, account, site, err := s.accounts.GetAccount(ctx, sess.PrivilegedAccountID)
	if errors.Is(err, domain.ErrAccountNotFound) {
		return "account_gone", nil
	}
	if err != nil {
		return "", fmt.Errorf("%w (asking the Vault for the account: %v)", domain.ErrUnavailable, err)
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		host = target
	}
	host = strings.ToLower(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	if site != l.Site || !slices.Contains(l.Addresses, host) {
		return "other_host", nil
	}
	if account != l.Account {
		return "other_account", nil
	}
	return "", nil
}
