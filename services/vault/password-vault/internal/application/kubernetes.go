package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

var (
	// ErrNotKubernetes: a Kubernetes setting on an account of another protocol (ADR-0238).
	ErrNotKubernetes = errors.New("the account does not open a shell in a Kubernetes pod")
	// ErrBadClusterAddress: where the API server is, not how to reach a page of it.
	ErrBadClusterAddress = errors.New("the target of a Kubernetes account is the address and port of the API server (host:6443), without scheme nor path")
)

// KubernetesNodeAccessAction is the right to let the sessions of an account enter a container that
// reaches its node: leaving such a container is taking the machine.
const KubernetesNodeAccessAction = "vault:account:kubernetes-node-access"

// KubernetesCredentialType is what the Vault says a Kubernetes account's secret is.
const KubernetesCredentialType = "kubernetes-token"

func checkKubernetes(in *OnboardInput) error {
	if in.Kubernetes == nil {
		return fmt.Errorf("%w: the kubernetes settings are missing", kubetarget.ErrInvalid)
	}
	if in.Kubernetes.NodeAccess {
		return fmt.Errorf("%w: access to the node is granted after the account is created, under its own right", kubetarget.ErrInvalid)
	}
	target, err := in.Kubernetes.Normalized()
	if err != nil {
		return err
	}
	in.Kubernetes = &target
	if err := checkClusterAddress(in.TargetHost); err != nil {
		return err
	}
	return kubetarget.CheckToken(in.InitialSecret)
}

func checkClusterAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return ErrBadClusterAddress
	}
	if _, err := NormalizeTargetDomain(host); err != nil {
		return ErrBadClusterAddress
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return ErrBadClusterAddress
	}
	return nil
}

// SetKubernetesAuthority pins, or pins again, the authority and the name of an account's cluster:
// whoever does decides which server receives the token.
func (s *VaultService) SetKubernetesAuthority(ctx context.Context, actorID string, actorRoles []string, accountID, authority, serverName string) (kubetarget.Target, error) {
	return s.setKubernetes(ctx, actorID, actorRoles, accountID, "vault:account:pin", "vault.kubernetes_authority_set",
		func(t kubetarget.Target) map[string]string {
			return map[string]string{"server_name": t.ServerName, "authority_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(t.Authority)))}
		},
		func(t *kubetarget.Target) { t.Authority, t.ServerName = authority, serverName },
		func(t kubetarget.Target) error {
			return s.accounts.SetKubernetesAuthority(ctx, accountID, t.Authority, t.ServerName)
		})
}

// SetKubernetesNodeAccess says whether the sessions of an account may enter a container that reaches
// its node (ADR-0238 §10).
func (s *VaultService) SetKubernetesNodeAccess(ctx context.Context, actorID string, actorRoles []string, accountID string, allowed bool) (kubetarget.Target, error) {
	return s.setKubernetes(ctx, actorID, actorRoles, accountID, KubernetesNodeAccessAction, "vault.kubernetes_node_access_set",
		func(kubetarget.Target) map[string]string {
			return map[string]string{"allowed": strconv.FormatBool(allowed)}
		},
		func(t *kubetarget.Target) { t.NodeAccess = allowed },
		func(t kubetarget.Target) error {
			return s.accounts.SetKubernetesNodeAccess(ctx, accountID, t.NodeAccess)
		})
}

// setKubernetes changes the target of an account: the right, then the audit event, then the change,
// which holds for the next connections.
func (s *VaultService) setKubernetes(ctx context.Context, actorID string, actorRoles []string, accountID, right, event string, details func(kubetarget.Target) map[string]string, change func(*kubetarget.Target), store func(kubetarget.Target) error) (kubetarget.Target, error) {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, right); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitWithDetails(ctx, actorID, event, accountID, nil, false); auditErr != nil {
				return kubetarget.Target{}, fmt.Errorf("%w: cannot audit the refused change: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return kubetarget.Target{}, err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return kubetarget.Target{}, err
	}
	if a.DisabledAt != nil {
		return kubetarget.Target{}, domain.ErrNotFound
	}
	if a.Protocol != domain.ProtocolKubernetes || a.Kubernetes == nil {
		return kubetarget.Target{}, ErrNotKubernetes
	}
	target := *a.Kubernetes.Clone()
	change(&target)
	if target, err = target.Normalized(); err != nil {
		return kubetarget.Target{}, err
	}
	if err := s.emitWithDetails(ctx, actorID, event, accountID, details(target), true); err != nil {
		return kubetarget.Target{}, fmt.Errorf("%w (the account was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := store(target); err != nil {
		return kubetarget.Target{}, err
	}
	log.Printf("password-vault: %s on account %s by %s", event, accountID, actorID)
	return target, nil
}

// emitWithDetails writes an event of an account, with its details when the emitter carries any.
func (s *VaultService) emitWithDetails(ctx context.Context, actorID, action, accountID string, details map[string]string, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, action, "account", accountID, details, success)
	}
	return s.audit.EmitEvent(ctx, actorID, action, "account", accountID, success)
}
