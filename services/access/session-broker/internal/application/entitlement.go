package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// UserDirectory is the port to Authentication's authorization context (ADR-0138, ADR-0223): whether
// a user exists, is active, and the roles they hold now.
type UserDirectory interface {
	GetUserAuthorization(ctx context.Context, userID string) (domain.UserAuthorization, error)
}

// questionTimeout bounds one question of a reevaluation: a service that hangs is one that does not
// answer.
const questionTimeout = 3 * time.Second

// unanswered is a question nobody answered: not a yes, and not a no either.
type unanswered struct {
	dependency string
	err        error
}

func (u *unanswered) Error() string { return u.dependency + ": " + u.err.Error() }
func (u *unanswered) Unwrap() error { return u.err }

// questions asks each question once, for one connection or one batch of the sweep: the sessions of
// one user, or on one account, share its answer. It is not a cache: it lives no longer than that.
type questions struct {
	s  *SessionBrokerService
	mu sync.Mutex
	m  map[string]*answer
}

type answer struct {
	once sync.Once
	user domain.UserAuthorization
	yes  bool
	err  error

	decision AccessDecision // of access
}

func (s *SessionBrokerService) newQuestions() *questions {
	return &questions{s: s, m: map[string]*answer{}}
}

func (q *questions) ask(ctx context.Context, dependency, key string, f func(context.Context, *answer) error) *answer {
	q.mu.Lock()
	a := q.m[dependency+"\x00"+key]
	if a == nil {
		a = &answer{}
		q.m[dependency+"\x00"+key] = a
	}
	q.mu.Unlock()
	a.once.Do(func() {
		ctx, cancel := context.WithTimeout(ctx, questionTimeout)
		defer cancel()
		if err := f(ctx, a); err != nil {
			a.err = &unanswered{dependency, err}
		}
	})
	return a
}

func (q *questions) user(ctx context.Context, id string) *answer {
	return q.ask(ctx, "authentication", id, func(ctx context.Context, a *answer) (err error) {
		if q.s.users == nil {
			return errors.New("no user directory")
		}
		a.user, err = q.s.users.GetUserAuthorization(ctx, id)
		return err
	})
}

// account asks whether the account exists and is enabled: the Vault says "not found" of both. An
// account whose pin was withdrawn, or that no session opens with, exists: connect says so itself.
func (q *questions) account(ctx context.Context, id string) *answer {
	return q.ask(ctx, "password-vault", id, func(ctx context.Context, a *answer) error {
		_, _, err := q.s.accounts.CheckAccount(ctx, id)
		switch {
		case errors.Is(err, domain.ErrAccountNotFound):
			return nil
		case err == nil, errors.Is(err, domain.ErrAccountNotPinned), errors.Is(err, domain.ErrAccountTLSNotPinned), errors.Is(err, domain.ErrAccountCreator), errors.Is(err, domain.ErrUnsupportedProtocol):
			a.yes = true
			return nil
		}
		return err
	})
}

func (q *questions) access(ctx context.Context, known accesscontext.Facts, roles []string, resource, action string) *answer {
	key := action + "\x00" + resource + "\x00" + fmt.Sprint(known) + "\x00" + strings.Join(roles, "\x00")
	return q.ask(ctx, "authorization", key, func(ctx context.Context, a *answer) (err error) {
		a.decision, err = q.s.authz.CheckAccessUnder(ctx, known, roles, resource, action)
		a.yes = a.decision.Allowed
		return err
	})
}

// ruling is what the questions about a session come to.
type ruling struct {
	cause          string   // the right that is gone; empty, none is known to be
	waived         []string // the conditions of the ordinary access an emergency does without
	AccessDecision          // of the action the session rests on, when nothing is gone
}

// revocation asks again, now, what was asked when sess was opened (ADR-0223 §1): its holder, its
// account, the right to the session, and each capability it was granted. known is what the conditions of
// access are judged on (ADR-0236). err is a question that had no answer. A right that is gone is said
// whatever else had no answer: a refusal is not hidden by an outage.
func (q *questions) revocation(ctx context.Context, sess *domain.Session, known domain.AccessContext) (r ruling, err error) {
	account := q.account(ctx, sess.PrivilegedAccountID)
	if account.err == nil && !account.yes {
		r.cause = domain.CauseAccountDisabled
		return r, nil
	}
	user := q.user(ctx, sess.Holder())
	if user.err != nil {
		return r, user.err // without the roles there is nothing to ask Authorization
	}
	if !user.user.Exists || !user.user.Active {
		r.cause = domain.CauseUserInactive
		return r, nil
	}
	roles := slices.Clone(user.user.Roles)
	slices.Sort(roles)
	err = account.err
	id := sess.PrivilegedAccountID
	for _, right := range []struct {
		held             bool
		resource, action string
		cause            string
	}{
		{true, "vault:account:" + id, "session:create", domain.CausePolicy},
		{sess.BreakGlass, BreakGlassResourcePrefix + id, "session:breakglass", domain.CausePolicy},
		{sess.SSHTunnelAllowed, SSHTunnelResourcePrefix + id, "session:tunnel:open", domain.CauseCapability},
		{sess.ClipboardToTarget, ClipboardToTargetResourcePrefix + id, "session:clipboard", domain.CauseCapability},
		{sess.ClipboardFromTarget, ClipboardFromTargetResourcePrefix + id, "session:clipboard", domain.CauseCapability},
	} {
		if !right.held {
			continue
		}
		ordinary := right.action == "session:create"
		facts := accesscontext.Facts{}
		if ordinary || right.action == "session:breakglass" {
			facts = known.Facts()
		}
		a := q.access(ctx, facts, roles, right.resource, right.action)
		unmet := a.decision.Unmet
		switch {
		case a.err != nil:
			err = a.err
		case a.yes && right.cause == domain.CausePolicy:
			r.AccessDecision = a.decision // for an emergency, session:breakglass: it is asked last
		case a.yes:
		case len(unmet) > 0 && sess.OnBehalfOf != "" && !known.Taken:
			// Their holder has not come yet: connect judges them (ADR-0236 §11).
		case len(unmet) > 0 && ordinary && sess.BreakGlass:
			r.waived = unmet
		case len(unmet) > 0:
			r.cause, r.AccessDecision = domain.CauseConditions, a.decision
			return r, nil
		default:
			r.cause = right.cause
			return r, nil
		}
	}
	return r, err
}

// requireRight refuses when the holder of sess no longer holds what opened it, or when nobody can
// say (ADR-0223 §2): nothing is open yet, so there is no grace. A right that is gone is audited as a
// refusal of action, under actorID.
func (s *SessionBrokerService) requireRight(ctx context.Context, sess *domain.Session, known domain.AccessContext, actorID, action string) (*ruling, error) {
	q := s.newQuestions()
	r, err := q.revocation(ctx, sess, known)
	if r.cause == "" && sess.OnBehalfOf != "" && sess.Status == domain.StatusPendingApproval {
		var initiatorErr error
		if r.cause, initiatorErr = q.initiatorRevocation(ctx, sess); err == nil {
			err = initiatorErr
		}
	}
	if r.cause != "" {
		details := r.explain(&domain.Session{Access: known}, protocolDetail(sess.Protocol))
		details["reason"], details["cause"] = domain.EndAccessRevoked, r.cause
		if sess.Ticket != "" {
			details["ticket"] = sess.Ticket
		}
		if err := s.emitAudit(ctx, actorID, action, "session", sess.ID, details, false); err != nil {
			return nil, fmt.Errorf("%w (auditing a refused right: %v)", domain.ErrUnavailable, err)
		}
		if r.cause == domain.CauseConditions {
			return nil, r.unmetError()
		}
		return nil, fmt.Errorf("%w: %w", domain.ErrForbidden, domain.ErrAccessRevoked)
	}
	if err != nil {
		return nil, fmt.Errorf("%w (asking again for the right to the session: %v)", domain.ErrUnavailable, err)
	}
	return &r, nil
}

// requireRightToConnect is requireRight for the holder, who is there: the conditions of access are
// judged on this request (ADR-0236 §7), which sess keeps for the sweep, and the session ends no later
// than they allow. Both are written before anything is opened.
func (s *SessionBrokerService) requireRightToConnect(ctx context.Context, sess *domain.Session) (*ruling, error) {
	known := domain.TakeAccessContext(accesscontext.Of(ctx))
	r, err := s.requireRight(ctx, sess, known, sess.Holder(), "session.connect")
	if err != nil {
		return nil, err
	}
	next := *sess
	next.ExpiresAt = r.bound(sess.ExpiresAt)
	// Not kept when no condition counts: it is personal data, and an earlier version of the Broker cannot
	// verify a row that has it. Once kept, or for a holder who had not come yet, it follows each connect.
	if r.Conditional || len(r.waived) > 0 || sess.OnBehalfOf != "" || sess.Access.Taken {
		next.Access = known
	}
	if next.Access == sess.Access && next.ExpiresAt.Equal(sess.ExpiresAt) {
		return r, nil
	}
	swapped, err := s.sessions.SaveIfStatus(ctx, &next, domain.StatusActive)
	if err != nil {
		return nil, fmt.Errorf("%w (keeping what the session is judged on: %v)", domain.ErrUnavailable, err)
	}
	if !swapped {
		return nil, fmt.Errorf("%w: the session has just ended", domain.ErrConflict)
	}
	*sess = next
	return r, nil
}
