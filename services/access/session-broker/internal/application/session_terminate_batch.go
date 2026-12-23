package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The bounds of one batch of terminations (ADR-0224 §1, §5). MaxTerminationReasonBytes is what the
// Audit Service takes for one detail (ADR-0025).
const (
	MaxTerminateBatch         = 50
	MinTerminationReason      = 10 // characters, once trimmed
	MaxTerminationReasonBytes = 256
	maxTerminateIDBytes       = 128
	terminateConcurrency      = 8
)

// batchTiming bounds the work of a batch: a session not begun within start is not begun, each one
// begun has item, of which revoke for the proxies. start+item is the 60 s of ADR-0224 §5.
type batchTiming struct{ start, item, revoke time.Duration }

var defaultBatchTiming = batchTiming{start: 30 * time.Second, item: 30 * time.Second, revoke: 15 * time.Second}

// ErrInvalidTerminateBatch: the batch is refused whole, nothing was ended.
var ErrInvalidTerminateBatch = errors.New("invalid batch of terminations")

// errBatchOutOfTime is why a session of a batch was not begun.
var errBatchOutOfTime = errors.New("the batch ran out of time before this session")

// TerminationOutcome is what became of one session of a batch.
type TerminationOutcome string

const (
	OutcomeTerminated  TerminationOutcome = "terminated"
	OutcomeForbidden   TerminationOutcome = "forbidden"
	OutcomeNotFound    TerminationOutcome = "not_found"
	OutcomeNotActive   TerminationOutcome = "not_active"
	OutcomeUnavailable TerminationOutcome = "unavailable"
)

// TerminationResult is the outcome for one session. Err is for this process's log, never for a client.
type TerminationResult struct {
	SessionID string
	Outcome   TerminationOutcome
	Err       error
}

// WithTerminateBatchTiming replaces the bounds of a batch's work; for tests.
func (s *SessionBrokerService) WithTerminateBatchTiming(start, item, revoke time.Duration) *SessionBrokerService {
	s.batchTiming = batchTiming{start: start, item: item, revoke: revoke}
	return s
}

// TerminateSessions ends up to MaxTerminateBatch sessions, each by the rules of TerminateSession and
// whatever becomes of the others (ADR-0224). The results are in the order of ids. The batch goes on
// when the caller goes away: a person who closes the page does not leave half of an incident open.
func (s *SessionBrokerService) TerminateSessions(ctx context.Context, ids []string, callerID string, actorRoles []string, reason string) (string, []TerminationResult, error) {
	if callerID == "" {
		return "", nil, fmt.Errorf("%w: ending sessions needs an authenticated user", domain.ErrForbidden)
	}
	reason, err := checkTerminateBatch(ids, reason)
	if err != nil {
		return "", nil, err
	}
	batchID := randomID("batch")
	timing := s.batchTiming
	if timing == (batchTiming{}) {
		timing = defaultBatchTiming
	}
	ctx = context.WithoutCancel(ctx)
	startBy := time.Now().Add(timing.start)

	results := make([]TerminationResult, len(ids))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(terminateConcurrency, len(ids)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				err := errBatchOutOfTime
				if time.Now().Before(startBy) {
					itemCtx, cancel := context.WithTimeout(ctx, timing.item)
					_, err = s.terminateSession(itemCtx, ids[i], callerID, actorRoles,
						map[string]string{"reason": reason, "batch_id": batchID}, timing.revoke)
					cancel()
				}
				results[i] = TerminationResult{SessionID: ids[i], Outcome: terminationOutcome(err), Err: err}
			}
		}()
	}
	for i := range ids {
		next <- i
	}
	close(next)
	wg.Wait()
	return batchID, results, nil
}

// terminationOutcome says of an error what DELETE /sessions/{id} says with a status. Anything not
// known to be about the caller or the state is unavailable: nothing is claimed about the session.
func terminationOutcome(err error) TerminationOutcome {
	switch {
	case err == nil:
		return OutcomeTerminated
	case errors.Is(err, domain.ErrNotFound):
		return OutcomeNotFound
	case errors.Is(err, domain.ErrForbidden):
		return OutcomeForbidden
	case errors.Is(err, domain.ErrConflict):
		return OutcomeNotActive
	}
	return OutcomeUnavailable
}

// checkTerminateBatch refuses a batch out of its bounds, and gives the reason trimmed.
func checkTerminateBatch(ids []string, reason string) (string, error) {
	if len(ids) == 0 || len(ids) > MaxTerminateBatch {
		return "", fmt.Errorf("%w: sessionIds must hold 1 to %d sessions", ErrInvalidTerminateBatch, MaxTerminateBatch)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > maxTerminateIDBytes {
			return "", fmt.Errorf("%w: a session identifier is 1 to %d bytes", ErrInvalidTerminateBatch, maxTerminateIDBytes)
		}
		if seen[id] {
			return "", fmt.Errorf("%w: a session is named twice", ErrInvalidTerminateBatch)
		}
		seen[id] = true
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) < MinTerminationReason || len(reason) > MaxTerminationReasonBytes ||
		!utf8.ValidString(reason) || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: reason must be at least %d characters and at most %d bytes, without control characters",
			ErrInvalidTerminateBatch, MinTerminationReason, MaxTerminationReasonBytes)
	}
	return reason, nil
}
