package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The reevaluation of open sessions (ADR-0223): the sweep.

// The pace of the sweep and how long a session outlives an outage: SESSION_REEVALUATION_SECONDS and
// SESSION_REEVALUATION_GRACE_SECONDS. There is no value for "never".
const (
	DefaultReevaluationInterval = 60 * time.Second
	MinReevaluationInterval     = 10 * time.Second
	MaxReevaluationInterval     = time.Hour
	DefaultReevaluationGrace    = 5 * time.Minute
	MinReevaluationGrace        = time.Minute
	MaxReevaluationGrace        = time.Hour
)

const (
	reevaluationWorkers = 16
	reevaluationBatch   = 2 * reevaluationWorkers
	// reevaluationRetry is how soon a session whose questions had no answer is asked about again,
	// and one that could not be cut is tried again: well under the shortest grace.
	reevaluationRetry = 10 * time.Second
	// reevaluationRevokeTimeout bounds the cut at the proxies, which wait for connections to close.
	reevaluationRevokeTimeout = 15 * time.Second
	reevaluationAuditTimeout  = 5 * time.Second
	// reevaluationLease is longer than a batch may last, every question and every proxy hanging. It is
	// also what the sessions of a replica that died wait, at most, on top of their interval.
	reevaluationLease = 90 * time.Second
	// reevaluationOwed is how long an event is left to the replica that made it, before any sweep
	// takes it over: longer than that replica takes to write it.
	reevaluationOwed = 30 * time.Second
	// reevaluationGap is the least time between a sweep and one that a change asks for: a burst of reported changes is one sweep.
	reevaluationGap = time.Second
)

// AuditActionReevaluationUnavailable is the alert of an outage: open sessions can no longer be
// reevaluated. A system action, written when the first of them has no answer.
const AuditActionReevaluationUnavailable = "session.reevaluation_unavailable"

type reevaluation struct {
	repo            domain.ReevaluationRepository
	interval, grace time.Duration

	held, revoked, unavailable, unanswered, uncut atomic.Uint64
	reported, replayed                            atomic.Uint64
	waiting                                       atomic.Int64
	lagSeconds                                    atomic.Int64

	wake chan struct{} // a change was reported to this replica
}

// WithReevaluation sets where the sweep keeps its dates, its interval and its grace. A duration out
// of bounds is the default: a Broker built by hand is not one that never asks again.
func (s *SessionBrokerService) WithReevaluation(repo domain.ReevaluationRepository, interval, grace time.Duration) *SessionBrokerService {
	if interval < MinReevaluationInterval || interval > MaxReevaluationInterval {
		interval = DefaultReevaluationInterval
	}
	if grace < MinReevaluationGrace || grace > MaxReevaluationGrace {
		grace = DefaultReevaluationGrace
	}
	s.reevaluation = &reevaluation{repo: repo, interval: interval, grace: grace, wake: make(chan struct{}, 1)}
	return s
}

// tick is how often the sweep looks for what is due. It is taken off the next date, so that a
// session is reevaluated an interval after the last time at most, not an interval and a tick.
func (r *reevaluation) tick() time.Duration {
	return min(r.interval/10, 5*time.Second)
}

// RequestReevaluation takes a change another service reports (ADR-0223 §4): the sessions it concerns
// are asked about at once, by the sweep and its questions. It decides nothing.
func (s *SessionBrokerService) RequestReevaluation(ctx context.Context, change domain.AccessChange) error {
	r := s.reevaluation
	if r == nil {
		return errors.New("the reevaluation of sessions is not configured")
	}
	recorded, err := r.repo.RequestReevaluation(ctx, s.clock(), change)
	if err != nil {
		return err
	}
	if !recorded {
		r.replayed.Add(1)
		return nil
	}
	r.reported.Add(1)
	select {
	case r.wake <- struct{}{}:
	default: // a sweep is already asked for
	}
	return nil
}

// ReevaluateDue reevaluates every active session that is due, and cuts those whose right is gone, or
// that nobody could answer for since longer than the grace (break-glass excepted: it exists for
// outages, and yields to a refusal only). Then it writes the events an earlier sweep still owes: the
// audit never delays a cut. A session that fails does not hold up the others; the error is the first.
func (s *SessionBrokerService) ReevaluateDue(ctx context.Context) error {
	r := s.reevaluation
	if r == nil {
		return errors.New("the reevaluation of sessions is not configured")
	}
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	// One that is due again already, for a change reported meanwhile, waits for the next sweep: changes
	// that never stop do not hold back what follows.
	asked, again := map[string]bool{}, false
	for !again {
		due, err := r.repo.ClaimReevaluations(ctx, s.clock(), r.interval, reevaluationLease, reevaluationBatch)
		if err != nil {
			keep(err)
			break
		}
		keep(s.reevaluateBatch(ctx, due))
		if len(due) < reevaluationBatch {
			break
		}
		for _, d := range due {
			again = again || asked[d.Session.ID]
			asked[d.Session.ID] = true
		}
	}
	keep(s.writeOwedTerminations(ctx))
	keep(s.writeOwedAlerts(ctx))
	oldest, waiting, err := r.repo.ReevaluationBacklog(ctx)
	keep(err)
	if err == nil {
		lag := time.Duration(0)
		if !oldest.IsZero() {
			lag = max(0, s.clock().Sub(oldest))
		}
		r.waiting.Store(int64(waiting))
		r.lagSeconds.Store(int64(lag / time.Second))
	}
	return first
}

func (s *SessionBrokerService) reevaluateBatch(ctx context.Context, due []domain.DueReevaluation) error {
	q := s.newQuestions()
	work := make(chan domain.DueReevaluation)
	errs := make([]error, reevaluationWorkers)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range work {
				if err := s.reevaluate(ctx, q, d); err != nil && errs[i] == nil {
					errs[i] = fmt.Errorf("session %s: %w", d.Session.ID, err)
				}
			}
		}()
	}
	for _, d := range due {
		work <- d
	}
	close(work)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *SessionBrokerService) reevaluate(ctx context.Context, q *questions, d domain.DueReevaluation) error {
	r, sess := s.reevaluation, d.Session
	right, err := q.revocation(ctx, sess, sess.Access)
	cause := right.cause
	now := s.clock()
	switch {
	case cause != "":
		return s.cut(ctx, d, domain.EndAccessRevoked, cause)
	case err == nil:
		r.held.Add(1)
		return r.repo.ReevaluationAnswered(ctx, sess.ID, d.Change, now, now.Add(r.interval-r.tick()))
	}
	r.unanswered.Add(1)
	dependency := "unknown"
	if u := (*unanswered)(nil); errors.As(err, &u) {
		dependency = u.dependency
	}
	// Recorded before anything else: the grace runs from the first failure, whatever follows.
	alert, saveErr := r.repo.ReevaluationUnanswered(ctx, sess.ID, now, now.Add(min(reevaluationRetry, r.interval)), now.Add(reevaluationOwed))
	if saveErr != nil {
		return saveErr
	}
	if alert {
		log.Printf("session-broker: open sessions can no longer be reevaluated (%v): ordinary ones are cut after %s without an answer", err, r.grace)
		// Owed until written: a failure here waits for a later sweep.
		if alertErr := s.writeAlert(ctx, sess.ID, dependency); alertErr != nil {
			return alertErr
		}
	}
	if !sess.BreakGlass && !d.FirstFailedAt.IsZero() && now.Sub(d.FirstFailedAt) >= r.grace {
		return s.cut(ctx, d, domain.EndReevaluationUnavailable, dependency)
	}
	return nil
}

// cut ends the session of d by ADR-0018's path: every proxy instance first, the record next, the event last. A
// proxy that does not confirm leaves the session active and due again soon.
func (s *SessionBrokerService) cut(ctx context.Context, d domain.DueReevaluation, reason, cause string) error {
	r, sess := s.reevaluation, d.Session
	revokeCtx, cancel := context.WithTimeout(ctx, reevaluationRevokeTimeout)
	defer cancel()
	if err := s.proxy.RevokeSession(revokeCtx, sess.Protocol, sess.ID, sess.ExpiresAt.Sub(s.clock())+RevocationMargin); err != nil {
		r.uncut.Add(1)
		return errors.Join(fmt.Errorf("its right is gone (%s) and it is not cut yet: %w", reason, err),
			r.repo.PostponeReevaluation(ctx, sess.ID, s.clock().Add(min(reevaluationRetry, r.interval))))
	}
	now := s.clock()
	ended, err := r.repo.TerminateReevaluated(ctx, sess.ID, reason, cause, d.Change, now, now.Add(reevaluationOwed))
	if err != nil || ended == nil { // nil: it ended otherwise, and that end has its own event
		return err
	}
	if reason == domain.EndAccessRevoked {
		r.revoked.Add(1)
	} else {
		r.unavailable.Add(1)
	}
	log.Printf("session-broker: session %s was cut by its reevaluation: %s (%s)", ended.ID, reason, cause)
	s.afterUse(ended, now)
	return s.writeTermination(ctx, domain.OwedTermination{SessionID: ended.ID, Protocol: ended.Protocol, Reason: reason, Cause: cause, Change: d.Change})
}

func (s *SessionBrokerService) writeTermination(ctx context.Context, o domain.OwedTermination) error {
	ctx, cancel := context.WithTimeout(ctx, reevaluationAuditTimeout)
	defer cancel()
	details := protocolDetail(o.Protocol)
	details["reason"], details["cause"] = o.Reason, o.Cause
	if id := domain.ExplainedBy(o.Change, o.Cause); id != "" {
		details["cause_event_id"] = id
	}
	if err := s.emitAudit(ctx, "", "session.terminate", "session", o.SessionID, details, true); err != nil {
		return fmt.Errorf("its end is not in the audit yet: %w", err)
	}
	return s.reevaluation.repo.MarkTerminationAudited(ctx, o.SessionID)
}

func (s *SessionBrokerService) writeOwedTerminations(ctx context.Context) error {
	now := s.clock()
	owed, err := s.reevaluation.repo.ClaimOwedTerminations(ctx, now, now.Add(reevaluationOwed), reevaluationBatch)
	if err != nil {
		return err
	}
	for _, o := range owed {
		if err := s.writeTermination(ctx, o); err != nil {
			return err // the audit is down: the others wait too
		}
	}
	return nil
}

func (s *SessionBrokerService) writeAlert(ctx context.Context, sessionID, dependency string) error {
	ctx, cancel := context.WithTimeout(ctx, reevaluationAuditTimeout)
	defer cancel()
	details := map[string]string{"grace_seconds": fmt.Sprint(int(s.reevaluation.grace / time.Second))}
	if dependency != "" {
		details["dependency"] = dependency
	}
	if err := s.emitAudit(ctx, "", AuditActionReevaluationUnavailable, "session", sessionID, details, false); err != nil {
		return fmt.Errorf("the alert of the outage is not in the audit yet: %w", err)
	}
	return s.reevaluation.repo.MarkReevaluationAlerted(ctx, sessionID)
}

func (s *SessionBrokerService) writeOwedAlerts(ctx context.Context) error {
	now := s.clock()
	owed, err := s.reevaluation.repo.ClaimReevaluationAlerts(ctx, now, now.Add(reevaluationOwed), reevaluationBatch)
	if err != nil {
		return err
	}
	for _, id := range owed {
		if err := s.writeAlert(ctx, id, ""); err != nil {
			return err
		}
	}
	return nil
}

// RunReevaluation sweeps until ctx is done: at each tick, and when a change is reported. A failure is logged once per episode.
func (s *SessionBrokerService) RunReevaluation(ctx context.Context) {
	ticker := time.NewTicker(s.reevaluation.tick())
	defer ticker.Stop()
	failing, last := false, time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.reevaluation.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(reevaluationGap - time.Since(last)):
			}
		}
		err := s.ReevaluateDue(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failing:
			log.Printf("session-broker: the reevaluation of open sessions is failing, it is tried again (logged once until it works again): %v", err)
		case err == nil && failing:
			log.Printf("session-broker: the reevaluation of open sessions works again")
		}
		failing, last = err != nil, time.Now()
	}
}

// WriteReevaluationMetrics writes this replica's sweep in the Prometheus text format (ADR-0223 §8):
// a session still permitted is counted here and nowhere else.
func (s *SessionBrokerService) WriteReevaluationMetrics(w io.Writer) {
	r := s.reevaluation
	if r == nil {
		return
	}
	const total = "openbastion_session_reevaluations_total"
	_, _ = fmt.Fprintf(w, "# HELP %s Reevaluations of open sessions, by outcome.\n# TYPE %s counter\n", total, total)
	for _, o := range []struct {
		name string
		n    *atomic.Uint64
	}{{"permitted", &r.held}, {domain.EndAccessRevoked, &r.revoked}, {domain.EndReevaluationUnavailable, &r.unavailable}, {"unanswered", &r.unanswered}, {"proxy_not_confirmed", &r.uncut}} {
		_, _ = fmt.Fprintf(w, "%s{outcome=%q} %d\n", total, o.name, o.n.Load())
	}
	const requests = "openbastion_session_reevaluation_requests_total"
	_, _ = fmt.Fprintf(w, "# HELP %s Changes of access reported by other services.\n# TYPE %s counter\n%s{outcome=\"recorded\"} %d\n%s{outcome=\"replayed\"} %d\n",
		requests, requests, requests, r.reported.Load(), requests, r.replayed.Load())
	for _, g := range []struct {
		name, help string
		v          int64
	}{
		{"openbastion_session_reevaluation_lag_seconds", "How late the longest due reevaluation is.", r.lagSeconds.Load()},
		{"openbastion_sessions_in_reevaluation_grace", "Open sessions whose right nobody can confirm.", r.waiting.Load()},
	} {
		_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %d\n", g.name, g.help, g.name, g.name, g.v)
	}
}
