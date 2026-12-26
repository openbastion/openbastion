package application

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	shadowAuditOutboxInterval    = 2 * time.Second
	shadowAuditOutboxLease       = 30 * time.Second
	shadowAuditOutboxBatch       = 50
	shadowAuditOutboxPassTimeout = 25 * time.Second
	shadowAuditOutboxRecord      = 5 * time.Second
)

// ShadowAuditOutboxDispatcher delivers at least once the audit owed after a transition: the
// requester's answer and the end, of an observation (ADR-0205) and of a takeover (ADR-0206), which share
// session_shadow_audit_outbox.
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
		_ = d.deliver(ctx, event, now) // scheduled again when it fails
	}
	return nil
}

// deliver writes one leased event to the journal, or schedules it again and says why.
func (d *ShadowAuditOutboxDispatcher) deliver(ctx context.Context, event domain.ShadowAuditOutboxEvent, now time.Time) error {
	details := make(map[string]string, len(event.Details)+1)
	for key, value := range event.Details {
		details[key] = value
	}
	details["outbox_event_id"] = event.ID
	err := d.audit.EmitEventWithDetails(ctx, event.ActorID, event.Action, event.ResourceType, event.ResourceID, details, event.Success)
	// Whoever waits for this event may leave once it is written: what is said of it here must still be
	// recorded, or it would be written again.
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), shadowAuditOutboxRecord)
	defer cancel()
	if err != nil {
		delay := time.Duration(1<<min(event.Attempts, 8)) * time.Second
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
		if retryErr := d.store.RetryShadowAuditEvent(record, event.ID, event.LeaseToken, now.Add(delay)); retryErr != nil {
			log.Printf("session-broker: Shadow audit outbox retry scheduling failed for event %s: %v", event.ID, retryErr)
		}
		return err
	}
	if err := d.store.CompleteShadowAuditEvent(record, event.ID, event.LeaseToken); err != nil {
		log.Printf("session-broker: Shadow audit outbox completion failed for event %s: %v", event.ID, err)
	}
	return nil
}

// auditSettleLimit is how long a start waits for the journal to hold what it is owed about the session.
const auditSettleLimit = 5 * time.Second

// settleAudit has the journal hold everything it is owed about a session, or fails: what somebody
// answered is written before what it allows, and an approval the journal does not hold opens nothing.
// repo is the repository the service works on, which owes these events.
func settleAudit(ctx context.Context, repo any, audit AuditEmitter, now func() time.Time, sessionID string) error {
	store, ok := repo.(domain.ShadowAuditOutboxRepository)
	if !ok {
		return domain.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, auditSettleLimit)
	defer cancel()
	d := &ShadowAuditOutboxDispatcher{store: store, audit: audit, now: now}
	for {
		at := now().UTC()
		events, elsewhere, err := store.ClaimSessionAuditEvents(ctx, sessionID, at, shadowAuditOutboxLease)
		if err != nil {
			return fmt.Errorf("%w: reading what the audit is owed about the session: %v", domain.ErrUnavailable, err)
		}
		for _, event := range events {
			if failed := d.deliver(ctx, event, at); failed != nil && err == nil {
				err = failed
			}
		}
		if err != nil {
			return fmt.Errorf("%w: writing what the audit is owed about the session: %v", domain.ErrUnavailable, err)
		}
		if elsewhere == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: another Broker holds what the audit is owed about the session", domain.ErrUnavailable)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
