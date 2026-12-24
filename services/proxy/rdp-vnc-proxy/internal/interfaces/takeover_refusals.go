package interfaces

import (
	"context"
	"log"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

const takeoverRefusalAuditTimeout = 3 * time.Second

// TakeoverRefusalAuditor writes session.takeover_input_refused (ADR-0206).
type TakeoverRefusalAuditor interface {
	AuditTakeoverInputRefused(ctx context.Context, refusal infrastructure.TakeoverInputRefusal) error
}

// takeoverRefusals audits the inputs refused during a takeover. The refusal never waits for it and
// never depends on it: the input is already dropped.
//
// In exclusive mode everything the requester does is refused, every mouse move included. Each kind
// of input of each takeover is therefore written once, then at most once a minute.
type takeoverRefusals struct {
	auditor TakeoverRefusalAuditor
	hub     *infrastructure.TakeoverInputHub
	budget  *refusalbudget.Budget
}

func newTakeoverRefusals(auditor TakeoverRefusalAuditor, hub *infrastructure.TakeoverInputHub) *takeoverRefusals {
	return &takeoverRefusals{auditor: auditor, hub: hub, budget: refusalbudget.New(1, 1)}
}

func (r *takeoverRefusals) refused(ctx context.Context, refusal infrastructure.TakeoverInputRefusal) {
	if r == nil || r.auditor == nil {
		return
	}
	// The kind and the reason come from closed lists: the keys of one takeover are few.
	key := refusal.SessionID + "\x00" + refusal.RequestID + "\x00" + refusal.ActorKind + "\x00" + refusal.InputKind + "\x00" + refusal.Reason
	if write, _ := r.budget.Take(key); !write {
		return
	}
	// The end of the session or of the channel, often what follows a refusal, does not cancel its
	// audit. It is written aside so that a slow audit holds up neither the other actor nor the
	// restitution.
	ctx = context.WithoutCancel(ctx)
	go func() {
		auditCtx, cancel := context.WithTimeout(ctx, takeoverRefusalAuditTimeout)
		err := r.auditor.AuditTakeoverInputRefused(auditCtx, refusal)
		cancel()
		if err == nil {
			return
		}
		log.Printf("rdp-vnc-proxy: refused takeover input of session %s not audited, ending the takeover: %v", refusal.SessionID, err)
		endCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		r.hub.AuditLost(endCtx, refusal.SessionID, refusal.RequestID)
	}()
}

// WithTakeoverRefusalAudit audits the inputs refused during a takeover. After WithTakeoverHub.
func (s *HTTPServer) WithTakeoverRefusalAudit(auditor TakeoverRefusalAuditor) *HTTPServer {
	if s.takeoverHub != nil && auditor != nil {
		s.takeoverRefusals = newTakeoverRefusals(auditor, s.takeoverHub)
	}
	return s
}
