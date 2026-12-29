package application

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// ErrNoShell: only a proxy that relays a shell applies a command policy.
var ErrNoShell = errors.New("a command policy is for SSH and Kubernetes accounts only")

func opensShell(protocol string) bool { return protocol == "ssh" || protocol == "kubernetes" }

// SetCommandPolicy stores which commands of a shell are permitted, signalled or refused (ADR-0228).
// The authorization decision and the audit event precede the change; a session that is already
// connected keeps the policy it was connected with.
func (s *VaultService) SetCommandPolicy(ctx context.Context, actorID string, actorRoles []string, accountID string, policy cmdpolicy.Policy) (cmdpolicy.Policy, error) {
	normalized, err := policy.Normalized()
	if err != nil {
		return cmdpolicy.Policy{}, err
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:command-policy"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitCommandPolicyAudit(ctx, actorID, accountID, normalized, false); auditErr != nil {
				return cmdpolicy.Policy{}, fmt.Errorf("%w: cannot audit the refused command policy change: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return cmdpolicy.Policy{}, err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return cmdpolicy.Policy{}, err
	}
	if a.DisabledAt != nil {
		return cmdpolicy.Policy{}, domain.ErrNotFound
	}
	if !opensShell(a.Protocol) {
		return cmdpolicy.Policy{}, ErrNoShell
	}
	if err := s.emitCommandPolicyAudit(ctx, actorID, accountID, normalized, true); err != nil {
		return cmdpolicy.Policy{}, fmt.Errorf("%w (the command policy was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetCommandPolicy(ctx, accountID, normalized); err != nil {
		return cmdpolicy.Policy{}, err
	}
	log.Printf("password-vault: account %s command policy set by %s (%d rules)", accountID, actorID, len(normalized.Rules))
	return normalized, nil
}

// TryCommandPolicy says what the proxy would do with these lines under a policy, stored or not. It
// changes nothing, and the lines, which may hold a secret, are neither kept nor logged. It asks for the
// right to set the policy: the lines are read with some effort.
func (s *VaultService) TryCommandPolicy(ctx context.Context, actorRoles []string, accountID string, policy cmdpolicy.Policy, lines []string) ([]judge.Tried, error) {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:command-policy"); err != nil {
		return nil, err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if a.DisabledAt != nil {
		return nil, domain.ErrNotFound
	}
	if !opensShell(a.Protocol) {
		return nil, ErrNoShell
	}
	return judge.Try(policy, lines)
}

func (s *VaultService) emitCommandPolicyAudit(ctx context.Context, actorID, accountID string, policy cmdpolicy.Policy, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	digest, err := policy.Digest()
	if err != nil {
		return err
	}
	details := map[string]string{
		"rule_count":    strconv.Itoa(len(policy.Rules)),
		"policy_sha256": digest,
	}
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, "vault.command_policy_set", "account", accountID, details, success)
	}
	// Test and legacy emitters may expose only the basic event contract; production AuditHTTPClient
	// implements the detailed path so the policy digest is covered by the signed chain event.
	return s.audit.EmitEvent(ctx, actorID, "vault.command_policy_set", "account", accountID, success)
}
