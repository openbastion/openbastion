package application

// Taking a policy out of force (ADR-0231). Withdrawing an allow takes an access away: it waits for
// nothing. Withdrawing a deny gives one back: its author proves again who they are, for this policy and
// this reason, and the audit has it before it is done.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// PolicyWithdrawAction is asked for on PolicyAdminResource, with PolicyCreateAction: withdrawing a deny
// gives as much as creating an allow.
const PolicyWithdrawAction = "authz:policy:withdraw"

// MinReason (characters) and domain.MaxTextBytes bound a reason, as those of ADR-0224 and ADR-0229.
const MinReason = 10

var (
	ErrInvalidReason = fmt.Errorf("the reason must be at least %d characters and at most %d bytes, without control characters", MinReason, domain.MaxTextBytes)
	// ErrWithdrawalLocksOut: whoever withdraws keeps both rights, so somebody always has them.
	ErrWithdrawalLocksOut = errors.New("this withdrawal would take away your own right to create or withdraw policies")
	// ErrNoProofVerifier: nothing here can check a second factor.
	ErrNoProofVerifier = errors.New("no service checks the second factor")
)

// ProofVerifier is the port to the Authentication Service (POST /auth/v1/internal/policy-proof). proof
// is the answer of the actor to an earlier challenge, nil at first. Nil: proved, once, for this actor
// and this withdrawal, or the creation of exactly this policy (ADR-0232). Else a *ProofRequiredError, a
// *ProofRefusedError or a *ProofLockedError, or a failure.
type ProofVerifier interface {
	Prove(ctx context.Context, w domain.Withdrawal, proof []byte) error
	ProveCreation(ctx context.Context, actorID string, p domain.Policy, proof []byte) error
}

// ProofRequiredError: nothing was done; the same request does it with an answer to Challenge.
type ProofRequiredError struct {
	Challenge string
	ExpiresIn int // seconds
	Factors   []string
	WebAuthn  []byte
}

func (e *ProofRequiredError) Error() string { return "this needs a second factor" }

// NoSecondFactorHere is the Word of a ProofRefusedError when the installation has no second factor.
const NoSecondFactorHere = "second_factor_unavailable"

// ProofRefusedError: the second factor is missing or was refused; Word says which.
type ProofRefusedError struct{ Word string }

func (e *ProofRefusedError) Error() string { return "the second factor: " + e.Word }

// ProofLockedError: too many of the actor's proofs were refused (ADR-0181).
type ProofLockedError struct{ RetryAfter time.Duration }

func (e *ProofLockedError) Error() string { return "the second factor is locked" }

// WithProofs sets who checks the second factor of what gives an access.
func (s *AuthorizationService) WithProofs(v ProofVerifier) *AuthorizationService {
	s.proofs = v
	return s
}

// holds reports whether roles have every one of actions on the policies themselves.
func holds(inForce []*domain.Policy, roles []string, actions ...string) bool {
	mine := ofRoles(inForce, roles)
	return !slices.ContainsFunc(actions, func(action string) bool { return !decide(mine, PolicyAdminResource, action, domain.Facts{}).Allowed })
}

// withdrawable is the policy id, if whoever holds roles may withdraw it from inForce, and what stays.
// The right comes first: who does not have it learns nothing of what exists.
func withdrawable(inForce []*domain.Policy, roles []string, id string) (p *domain.Policy, rest []*domain.Policy, err error) {
	at := slices.IndexFunc(inForce, func(p *domain.Policy) bool { return p.ID == id })
	if at >= 0 {
		p, rest = inForce[at], slices.Delete(slices.Clone(inForce), at, at+1)
	}
	switch {
	case !holds(inForce, roles, PolicyCreateAction, PolicyWithdrawAction):
		err = fmt.Errorf("%w: withdrawing a policy needs %s and %s on %s", ErrAccessDenied, PolicyWithdrawAction, PolicyCreateAction, PolicyAdminResource)
	case p == nil:
		err = domain.ErrNoSuchPolicy
	case !holds(rest, roles, PolicyCreateAction, PolicyWithdrawAction):
		err = ErrWithdrawalLocksOut
	}
	return p, rest, err
}

// WithdrawPolicy takes the policy id out of force and returns it.
func (s *AuthorizationService) WithdrawPolicy(ctx context.Context, actor Actor, id, reason string, proof []byte) (*domain.Policy, error) {
	w := domain.Withdrawal{PolicyID: id, By: actor.ID, Reason: strings.TrimSpace(reason)}
	if utf8.RuneCountInString(w.Reason) < MinReason || !domain.ValidText(w.Reason) {
		return nil, ErrInvalidReason
	}
	inForce, err := s.policies.All(ctx)
	if err != nil {
		return nil, err
	}
	p, _, err := withdrawable(inForce, actor.Roles, id)
	if err != nil {
		if errors.Is(err, ErrAccessDenied) {
			details := map[string]string{"reason": w.Reason}
			if domain.ValidText(id) {
				details["policy_id"] = id
			}
			refused := domain.AuditEvent{ActorID: actor.ID, Action: ActionPolicyWithdrawn, ResourceType: "policy", ResourceID: PolicyAdminResource, Details: details}
			if auditErr := s.audit.Emit(ctx, refused, false); auditErr != nil {
				log.Printf("authorization: a refused withdrawal of a policy could not be written to the audit: %v", auditErr)
			}
		}
		return nil, err
	}
	// Asked again behind the lock of the store: the rights and the policy may be gone since.
	still := func(inForce []*domain.Policy) error {
		_, _, err := withdrawable(inForce, actor.Roles, id)
		return err
	}
	event := withdrawalEvent(p, w)
	if p.Effect == domain.EffectAllow {
		return p, s.policies.WithdrawOwing(ctx, w, still, event)
	}
	// Anything that is not an allow is taken for what gives an access back.
	if s.proofs == nil {
		return nil, ErrNoProofVerifier
	}
	if err := s.proofs.Prove(ctx, w, proof); err != nil {
		return nil, err
	}
	return p, s.policies.Withdraw(ctx, w, still, func() error {
		if err := s.audit.Emit(ctx, event, true); err != nil {
			return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
		}
		return nil
	})
}
