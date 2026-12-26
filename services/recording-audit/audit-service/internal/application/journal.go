package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// The audit journal (ADR-0212): the events of the verified history, projected to an allowlist of
// fields, read one bounded page at a time. As for the privileged-activity report (ADR-0160), a
// history that does not verify serves nothing, and who read is written to the chain first.
const (
	// JournalVersion names the allowlist of JournalEvent and JournalEventDetail: a field added or
	// removed is a new one. 2 adds the reason and the batch of a termination (ADR-0224 §8), 3 who
	// opened a session for somebody else, and for whom (ADR-0207 §11).
	JournalVersion = 3
	// MaxJournalPeriod and MaxJournalPageSize are ADR-0212 §1's bounds.
	MaxJournalPeriod   = 31 * 24 * time.Hour
	MaxJournalPageSize = 100
	// MaxJournalPage bounds the page number, so that a page's offset cannot overflow.
	MaxJournalPage = 1_000_000
	// MaxConcurrentJournalReads is how many of these reads one Audit Service computes at once.
	// Each reads and verifies the whole history: one more is refused, not queued. A starting
	// value, reversible, apart from the reports' and the users' own limits.
	MaxConcurrentJournalReads = 2

	JournalServedAction      = "audit.journal.served"
	JournalEventServedAction = "audit.journal.event_served"
	journalResourceType      = "audit_journal"
	journalResourceID        = "all"
	journalEventResourceType = "audit_event"
	sessionTerminateAction   = "session.terminate"
)

var (
	ErrInvalidJournalPeriod = errors.New("invalid journal period")
	ErrInvalidJournalQuery  = errors.New("invalid journal query")
	ErrJournalBusy          = errors.New("too many journal reads at once")
	ErrJournalEventNotFound = errors.New("no such event")
)

// JournalQuery is what a reader asks. From and To may be zero: To is then the service's clock,
// and From is MaxJournalPeriod before To. Actor and Action, when given, match exactly.
type JournalQuery struct {
	ReaderID string
	Actor    string
	Action   string
	From, To time.Time
	Page     int
	PageSize int
}

// JournalEvent is one event as the journal serves it: the allowlist of JournalVersion. Never the
// details, which hold tickets, notes, addresses and names; four are in JournalEventDetail.
type JournalEvent struct {
	ID           string    `json:"id"`
	At           time.Time `json:"at"`
	ActorID      string    `json:"actor_id"` // empty for a system action
	Action       string    `json:"action"`
	Result       string    `json:"result"` // "success" or "failure"
	ResourceType string    `json:"resource_type"`
	// ResourceID is empty when it is withheld (ResourceWithheld).
	ResourceID       string `json:"resource_id"`
	ResourceWithheld bool   `json:"resource_withheld"`
	Emitter          string `json:"emitter"` // empty for an event older than ADR-0027
}

// JournalPage is one page of the events of [From, To), the newest first. The window is closed:
// asking the next page with this From and To reads the same events, whatever was appended since —
// the read of this page included.
type JournalPage struct {
	Version  int            `json:"version"`
	From     time.Time      `json:"from"`
	To       time.Time      `json:"to"`
	AsOf     time.Time      `json:"as_of"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
	Total    int            `json:"total"`
	Events   []JournalEvent `json:"events"`
}

// JournalEventDetail is one event with the hash the chain holds for it: what is compared with an
// archive or a report's last_event_hash. It is not a verdict (ADR-0119).
type JournalEventDetail struct {
	Version   int          `json:"version"`
	Event     JournalEvent `json:"event"`
	Signature []byte       `json:"signature"` // base64 in JSON
	// TerminationReason and TerminationBatchID are those of a session ended with others (ADR-0224),
	// empty for any other event.
	TerminationReason  string `json:"termination_reason,omitempty"`
	TerminationBatchID string `json:"termination_batch_id,omitempty"`
	// RequestedBy and OnBehalfOf are those of a session opened for somebody else (ADR-0207), empty
	// for any other event.
	RequestedBy string `json:"requested_by,omitempty"`
	OnBehalfOf  string `json:"on_behalf_of,omitempty"`
}

// Journal reads one page, writes who read it to the chain, and only then returns it.
func (s *AuditService) Journal(ctx context.Context, q JournalQuery) (*JournalPage, error) {
	if checkID("actor_id", q.ReaderID, true) != nil || checkID("actor", q.Actor, false) != nil ||
		q.Action != "" && checkName("action", q.Action, true) != nil ||
		q.Page < 1 || q.Page > MaxJournalPage || q.PageSize < 1 || q.PageSize > MaxJournalPageSize {
		return nil, ErrInvalidJournalQuery
	}
	// As for a report (ADR-0160): the clock is read under the append lock, truncated as event
	// stamps are, so that a window ending by asOf cannot gain an event after it is read.
	s.mu.Lock()
	asOf := s.now().UTC().Truncate(time.Microsecond)
	s.mu.Unlock()
	from, to := q.From.UTC(), q.To.UTC()
	if q.To.IsZero() {
		to = asOf
	}
	if q.From.IsZero() {
		from = to.Add(-MaxJournalPeriod)
	}
	if !from.Before(to) || to.After(asOf) || to.Sub(from) > MaxJournalPeriod {
		return nil, ErrInvalidJournalPeriod
	}
	release, err := s.takeJournalSlot()
	if err != nil {
		return nil, err
	}
	defer release()

	all, _, _, err := s.verifiedHistory(ctx)
	if err != nil {
		return nil, fmt.Errorf("before the journal read: %w", err)
	}
	out := &JournalPage{Version: JournalVersion, From: from, To: to, AsOf: asOf, Page: q.Page, PageSize: q.PageSize, Events: []JournalEvent{}}
	first := (q.Page - 1) * q.PageSize
	// The history is in chain order: read from its end, the newest first.
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		if e.Timestamp.Before(from) || !e.Timestamp.Before(to) ||
			q.Actor != "" && e.ActorID != q.Actor || q.Action != "" && e.Action != q.Action {
			continue
		}
		if out.Total >= first && len(out.Events) < q.PageSize {
			out.Events = append(out.Events, journalEvent(e))
		}
		out.Total++
	}

	details := map[string]string{
		"from": from.Format(time.RFC3339Nano), "to": to.Format(time.RFC3339Nano),
		"page": strconv.Itoa(q.Page), "page_size": strconv.Itoa(q.PageSize),
		"events_served": strconv.Itoa(len(out.Events)), "events_total": strconv.Itoa(out.Total),
	}
	if q.Actor != "" {
		details["filter_actor"] = q.Actor
	}
	if q.Action != "" {
		details["filter_action"] = q.Action
	}
	if _, err := s.EmitEventAsWithDetails(ctx, selfEmitter, q.ReaderID, JournalServedAction, journalResourceType, journalResourceID, details, true); err != nil {
		return nil, fmt.Errorf("recording the read of the journal: %w", err)
	}
	return out, nil
}

// JournalEventByID reads one event, whatever its age, under the same rules as a page.
func (s *AuditService) JournalEventByID(ctx context.Context, readerID, eventID string) (*JournalEventDetail, error) {
	if checkID("actor_id", readerID, true) != nil || checkID("event_id", eventID, true) != nil {
		return nil, ErrInvalidJournalQuery
	}
	release, err := s.takeJournalSlot()
	if err != nil {
		return nil, err
	}
	defer release()

	all, _, _, err := s.verifiedHistory(ctx)
	if err != nil {
		return nil, fmt.Errorf("before the journal read: %w", err)
	}
	for _, e := range all {
		if e.ID != eventID {
			continue
		}
		out := &JournalEventDetail{Version: JournalVersion, Event: journalEvent(e), Signature: e.Hash}
		// Both or neither: the reason alone is another event's, a reevaluation's (ADR-0223).
		if reason, batch := e.Details["reason"], e.Details["batch_id"]; e.Action == sessionTerminateAction && reason != "" && batch != "" {
			out.TerminationReason, out.TerminationBatchID = reason, batch
		}
		// Both or neither here too: other events name a requester alone.
		if by, of := e.Details["requested_by"], e.Details["on_behalf_of"]; by != "" && of != "" &&
			(strings.HasPrefix(e.Action, "session.") || strings.HasPrefix(e.Action, "workflow.")) {
			out.RequestedBy, out.OnBehalfOf = by, of
		}
		if _, err := s.EmitEventAs(ctx, selfEmitter, readerID, JournalEventServedAction, journalEventResourceType, eventID, true); err != nil {
			return nil, fmt.Errorf("recording the read of an event: %w", err)
		}
		return out, nil
	}
	return nil, ErrJournalEventNotFound
}

func (s *AuditService) takeJournalSlot() (release func(), err error) {
	if s.journalReads.Add(1) > MaxConcurrentJournalReads {
		s.journalReads.Add(-1)
		return nil, ErrJournalBusy
	}
	return func() { s.journalReads.Add(-1) }, nil
}

// journalEvent is the allowlist. The resource of a "login" event is what someone typed in the
// login field, sometimes a password typed there by mistake: it is withheld, and said to be.
func journalEvent(e *domain.Event) JournalEvent {
	out := JournalEvent{
		ID: e.ID, At: e.Timestamp.UTC(), ActorID: e.ActorID, Action: e.Action, Result: "failure",
		ResourceType: e.ResourceType, ResourceID: e.ResourceID, Emitter: e.Emitter,
	}
	if e.Success {
		out.Result = "success"
	}
	if e.ResourceType == loginRefusedResourceType {
		out.ResourceID, out.ResourceWithheld = "", true
	}
	return out
}
