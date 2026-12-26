package application

// What the Authorization Service writes to the audit (ADR-0225 §9, ADR-0231): the creation and the
// withdrawal of a policy, and their refusal for want of the right. What gives an access, an allow
// created or a deny withdrawn, is written before it is done: no audit, nothing done. What takes one
// away does not wait: its event is owed (ADR-0017, ADR-0229 §10).

import (
	"context"
	"errors"
	"log"
	"maps"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// The changes of the policies, as they appear in the chain.
const (
	ActionPolicyCreated   = "authz.policy_created"
	ActionPolicyWithdrawn = "authz.policy_withdrawn"
)

// owedAuditLease is longer than the client's own timeout, so that no replica sends an event another
// still is.
const owedAuditLease = 15 * time.Second

// AuditEmitter is the port to the Audit Service (POST /audit/v1/emit-event).
type AuditEmitter interface {
	Emit(ctx context.Context, e domain.AuditEvent, success bool) error
}

// ErrAuditUnavailable: nothing was done, because that could not be written first.
var ErrAuditUnavailable = errors.New("the audit cannot be written now: nothing was done")

func creationEvent(p *domain.Policy, actorID string) domain.AuditEvent {
	e := domain.AuditEvent{
		ActorID: actorID, Action: ActionPolicyCreated, ResourceType: "policy", ResourceID: p.ID,
		Details: map[string]string{
			"name": p.Name, "role": p.Role, "effect": string(p.Effect),
			"resource_pattern": p.ResourcePattern, "action_pattern": p.ActionPattern,
		},
	}
	maps.Copy(e.Details, p.Conditions.Details())
	return e
}

// withdrawalEvent says who withdrew p, and why: p is in it whole, since it is no longer in force.
func withdrawalEvent(p *domain.Policy, w domain.Withdrawal) domain.AuditEvent {
	e := creationEvent(p, w.By)
	e.Action, e.Details["reason"] = ActionPolicyWithdrawn, w.Reason
	return e
}

// SendOwedAudit sends the audit events that are due, one at a time, and stops at the first the Audit
// Service does not take: that one is tried again later, behind the others. A replica killed between
// the sending and its note sends it twice.
func (s *AuthorizationService) SendOwedAudit(ctx context.Context) (sent int, err error) {
	for {
		e, due, err := s.policies.NextOwedAudit(ctx, owedAuditLease)
		if err != nil || !due {
			return sent, err
		}
		if err := s.audit.Emit(ctx, e, true); err != nil {
			return sent, err
		}
		if err := s.policies.OwedAuditSent(ctx, e.Seq); err != nil {
			return sent, err
		}
		sent++
	}
}

// RunOwedAudit is SendOwedAudit every second until ctx is done. A failure is logged once per episode.
func (s *AuthorizationService) RunOwedAudit(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		sent, err := s.SendOwedAudit(ctx)
		switch {
		case err != nil && !failing:
			log.Printf("authorization: an audit event that is owed could not be sent; it is kept and sent again (logged once until one is taken): %v", err)
			failing = true
		case err == nil && sent > 0 && failing:
			log.Printf("authorization: the audit events that were owed are sent again")
			failing = false
		}
	}
}
