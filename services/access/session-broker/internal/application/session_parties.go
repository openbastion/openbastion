package application

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The two identities of a session one person opened for another, in the details of its events
// (ADR-0207 §11).
const (
	DetailRequestedBy = "requested_by"
	DetailOnBehalfOf  = "on_behalf_of"
)

// partiesAudit adds both identities to every event about such a session, wherever it is written
// from: an event that forgot them would name one person where two answer for the access. The actor is
// left as it is, and so is every event of an ordinary session.
type partiesAudit struct {
	next     AuditEmitter
	sessions domain.SessionRepository
}

// AuditWithParties wraps the audit of whatever writes events about the sessions of store.
func AuditWithParties(store domain.SessionRepository, next AuditEmitter) AuditEmitter {
	if store == nil || next == nil {
		return next
	}
	if wrapped, ok := next.(*partiesAudit); ok {
		return wrapped
	}
	return &partiesAudit{next: next, sessions: store}
}

// withParties says whose session ctx is opening: its events are written before its row is.
func withParties(ctx context.Context, sess *domain.Session) context.Context {
	return context.WithValue(ctx, partiesKey{}, *sess)
}

type partiesKey struct{}

func (p *partiesAudit) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error {
	return p.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, nil, success)
}

func (p *partiesAudit) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	if resourceType == "session" && resourceID != "" {
		requestedBy, onBehalfOf, err := p.parties(ctx, resourceID)
		if err != nil {
			// Not written without them: whatever waits for this event waits, or is refused.
			return fmt.Errorf("naming the parties of session %s in its event: %w", resourceID, err)
		}
		if onBehalfOf != "" {
			named := maps.Clone(details)
			if named == nil {
				named = map[string]string{}
			}
			named[DetailRequestedBy], named[DetailOnBehalfOf] = requestedBy, onBehalfOf
			details = named
		}
	}
	if len(details) == 0 {
		return p.next.EmitEvent(ctx, actorID, action, resourceType, resourceID, success)
	}
	return p.next.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, details, success)
}

func (p *partiesAudit) parties(ctx context.Context, sessionID string) (requestedBy, onBehalfOf string, err error) {
	if sess, ok := ctx.Value(partiesKey{}).(domain.Session); ok && sess.ID == sessionID {
		return sess.RequesterID, sess.OnBehalfOf, nil
	}
	requestedBy, onBehalfOf, err = p.sessions.SessionParties(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", "", nil // a refused request leaves an event and no row
	}
	return requestedBy, onBehalfOf, err
}
