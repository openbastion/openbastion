package application

import (
	"context"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	shadowAuditOutboxInterval    = 2 * time.Second
	shadowAuditOutboxLease       = 30 * time.Second
	shadowAuditOutboxBatch       = 50
	shadowAuditOutboxPassTimeout = 25 * time.Second
)

// ShadowAuditOutboxDispatcher delivers at least once the audit owed after a transition: the end of an
// observation (ADR-0205) and the end of a takeover (ADR-0206), which share session_shadow_audit_outbox.
// State mutation and enqueue are one PostgreSQL transaction; the network call happens only after
// the lease transaction has committed, so Audit Service latency never holds session row locks.
type ShadowAuditOutboxDispatcher struct {
	store domain.ShadowAuditOutboxRepository
	audit AuditEmitter
	now   func() time.Time
}

func NewShadowAuditOutboxDispatcher(store domain.ShadowAuditOutboxRepository, sessions domain.SessionRepository, audit AuditEmitter) *ShadowAuditOutboxDispatcher {
	return &ShadowAuditOutboxDispatcher{store: store, audit: AuditWithParties(sessions, audit), now: time.Now}
}

func (d *ShadowAuditOutboxDispatcher) WithClock(now func() time.Time) *ShadowAuditOutboxDispatcher {
	if now != nil {
		d.now = now
	}
	return d
}

func (d *ShadowAuditOutboxDispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(shadowAuditOutboxInterval)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, shadowAuditOutboxPassTimeout)
		err := d.Drain(passCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("session-broker: Shadow audit outbox drain failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *ShadowAuditOutboxDispatcher) Drain(ctx context.Context) error {
	if d.store == nil || d.audit == nil {
		return domain.ErrUnavailable
	}
	now := d.now().UTC()
	events, err := d.store.ClaimShadowAuditEvents(ctx, now, shadowAuditOutboxLease, shadowAuditOutboxBatch)
	if err != nil {
		return err
	}
	for _, event := range events {
		details := make(map[string]string, len(event.Details)+1)
		for key, value := range event.Details {
			details[key] = value
		}
		details["outbox_event_id"] = event.ID
		if err := d.audit.EmitEventWithDetails(ctx, event.ActorID, event.Action, event.ResourceType, event.ResourceID, details, event.Success); err != nil {
			delay := time.Duration(1<<min(event.Attempts, 8)) * time.Second
			if delay > 5*time.Minute {
				delay = 5 * time.Minute
			}
			if retryErr := d.store.RetryShadowAuditEvent(ctx, event.ID, event.LeaseToken, now.Add(delay)); retryErr != nil {
				log.Printf("session-broker: Shadow audit outbox retry scheduling failed for event %s: %v", event.ID, retryErr)
			}
			continue
		}
		if err := d.store.CompleteShadowAuditEvent(ctx, event.ID, event.LeaseToken); err != nil {
			log.Printf("session-broker: Shadow audit outbox completion failed for event %s: %v", event.ID, err)
		}
	}
	return nil
}
