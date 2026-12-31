package application

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// A user's own activity (ADR-0163): the events of the verified history whose actor is the user,
// and the refused logins under the user's login name, projected to six fields. It is read on the
// same verified history as the privileged-activity report (ADR-0160 §2): a history that does not
// verify serves nothing, never part of it.
const (
	// MaxMyActivityPeriod and MaxMyActivityEvents are ADR-0163 §3's bounds.
	MaxMyActivityPeriod = 31 * 24 * time.Hour
	MaxMyActivityEvents = 200
	// MaxConcurrentMyActivities is how many of these reads one Audit Service computes at once.
	// Each reads and verifies all its period holds: one more is refused rather
	// than queued. A starting value, reversible, beside the reports' own limit, so that a page
	// visited by many users cannot keep an auditor's report waiting, nor the reverse.
	MaxConcurrentMyActivities = 2

	// loginRefusedAction is what the Authentication Service writes for a refused login: an empty
	// actor, the typed name as the resource (services/access/authentication, audit.go).
	loginRefusedAction       = "auth.login_refused"
	loginRefusedResourceType = "login"
	// maxLoginNameLength is the longest name the Authentication Service writes for a refusal.
	maxLoginNameLength = 256
)

var (
	ErrInvalidMyActivityPeriod = errors.New("invalid activity period")
	ErrInvalidMyActivityReader = errors.New("invalid activity reader")
	ErrMyActivityBusy          = errors.New("too many activity reads at once")
)

// MyActivityEvent is one event as its user may read it (ADR-0163 §2): never its details, which
// may name an address, a ticket or another person.
type MyActivityEvent struct {
	ID           string    `json:"id"`
	At           time.Time `json:"at"`
	Action       string    `json:"action"`
	Result       string    `json:"result"` // "success" or "failure"
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
}

// MyActivity is the newest events of [From, To) first, at most MaxMyActivityEvents of them;
// Truncated says the period holds more.
type MyActivity struct {
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	AsOf      time.Time         `json:"as_of"`
	Events    []MyActivityEvent `json:"events"`
	Truncated bool              `json:"truncated"`
}

// MyActivity reads the activity of actorID over [from, to). loginName, when given, adds the
// refused logins under exactly that name. Both come from the Gateway's verified token, never
// from the user's request (ADR-0163 §1). The read is not written to the chain (§1).
func (s *AuditService) MyActivity(ctx context.Context, actorID, loginName string, from, to time.Time) (*MyActivity, error) {
	if actorID == "" || checkID("actor_id", actorID, true) != nil || !validLoginName(loginName) {
		return nil, ErrInvalidMyActivityReader
	}
	// As for a report (ADR-0160): the clock is read under the append lock, truncated as event
	// stamps are, so that a period ending by asOf cannot gain an event after it is read.
	s.mu.Lock()
	asOf := s.now().UTC().Truncate(time.Microsecond)
	s.mu.Unlock()
	from, to = from.UTC(), to.UTC()
	if from.IsZero() || to.IsZero() || !from.Before(to) || to.After(asOf) || to.Sub(from) > MaxMyActivityPeriod {
		return nil, ErrInvalidMyActivityPeriod
	}
	if s.myActivities.Add(1) > MaxConcurrentMyActivities {
		s.myActivities.Add(-1)
		return nil, ErrMyActivityBusy
	}
	defer s.myActivities.Add(-1)

	// One more than what is served says that there are more.
	events := newest[MyActivityEvent]{keep: MaxMyActivityEvents + 1}
	if err := s.readPeriod(ctx, from, to, func(e *domain.Event) {
		if e.Timestamp.Before(from) || !e.Timestamp.Before(to) {
			return
		}
		// loginName != "": a caller without a login name matches no refusal. The chain holds no
		// event without a resource (checkID), so this is defence in depth, not a reachable case.
		mine := e.ActorID == actorID ||
			(loginName != "" && e.ActorID == "" && e.Action == loginRefusedAction && e.ResourceType == loginRefusedResourceType && e.ResourceID == loginName)
		if !mine {
			return
		}
		result := "failure"
		if e.Success {
			result = "success"
		}
		events.add(MyActivityEvent{ID: e.ID, At: e.Timestamp.UTC(), Action: e.Action, Result: result, ResourceType: e.ResourceType, ResourceID: e.ResourceID})
	}); err != nil {
		return nil, fmt.Errorf("before the activity read: %w", err)
	}
	return &MyActivity{From: from, To: to, AsOf: asOf, Events: events.from(0, MaxMyActivityEvents), Truncated: events.total > MaxMyActivityEvents}, nil
}

// validLoginName admits what a token's username can be: empty (no refused logins are matched),
// or a bounded, printable name.
func validLoginName(name string) bool {
	if len(name) > maxLoginNameLength || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
