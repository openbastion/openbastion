package application

import (
	"context"
	"fmt"
	"maps"
	"regexp"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// requestIDDetail is where the signed event names the request that wrote it (ADR-0247): the store's
// table of requests is not signed, and a row of it alone acknowledges nothing.
const requestIDDetail = "request_id"

var eventRequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// EventRequestStore writes one event per emitter and request.
type EventRequestStore interface {
	// AppendOnce appends e, its detection if any, and the request, in one transaction. If this
	// emitter's request is already known, nothing is written and earlierID is what it is bound to.
	AppendOnce(ctx context.Context, e *domain.Event, requestID string, detection *domain.Detection) (written bool, earlierID string, err error)
	// DetectionSource reads one event, nil if the chain no longer holds it.
	DetectionSource(ctx context.Context, id string) (*domain.Event, error)
}

// EmitEventOnce is EmitEventAsWithDetails for an emitter that may send the same event again, its
// answer lost: the event is written once per emitter and requestID, 32 lowercase hexadecimal digits,
// and alerts once. A request already used for something else is domain.ErrEventRequestConflict.
func (s *AuditService) EmitEventOnce(ctx context.Context, requestID, emitter, actorID, action, resourceType, resourceID string, details map[string]string, success bool) (*domain.Event, error) {
	if !eventRequestID.MatchString(requestID) {
		return nil, fmt.Errorf("%w: request_id must be 32 lowercase hexadecimal digits", domain.ErrInvalidEvent)
	}
	if _, taken := details[requestIDDetail]; taken {
		return nil, fmt.Errorf("%w: details may not hold %s beside the request's own", domain.ErrInvalidEvent, requestIDDetail)
	}
	named := make(map[string]string, len(details)+1)
	maps.Copy(named, details)
	named[requestIDDetail] = requestID
	return s.emit(ctx, requestID, emitter, actorID, action, resourceType, resourceID, named, success)
}

// appendOnce writes e unless its emitter's request already did: earlier is then that event, checked
// against its own signature and against what is asked now.
func (s *AuditService) appendOnce(ctx context.Context, e *domain.Event, requestID string, detection *domain.Detection) (earlier *domain.Event, err error) {
	store, ok := s.store.(EventRequestStore)
	if !ok {
		return nil, fmt.Errorf("the audit store does not recognise a request sent again")
	}
	written, id, err := store.AppendOnce(ctx, e, requestID, detection)
	if err != nil || written {
		return nil, err
	}
	if earlier, err = store.DetectionSource(ctx, id); err != nil {
		return nil, err
	}
	if earlier == nil {
		return nil, fmt.Errorf("%w: its event is not in the chain", domain.ErrEventRequestConflict)
	}
	if err := s.verifyEvents([]*domain.Event{earlier}, earlier.PrevHash, earlier.HashVersion); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrEventRequestConflict, err)
	}
	if earlier.Emitter != e.Emitter || earlier.ActorID != e.ActorID || earlier.Action != e.Action || earlier.ResourceType != e.ResourceType ||
		earlier.ResourceID != e.ResourceID || earlier.Success != e.Success || !maps.Equal(earlier.Details, e.Details) {
		return nil, fmt.Errorf("%w: it wrote another event", domain.ErrEventRequestConflict)
	}
	return earlier, nil
}
