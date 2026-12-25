package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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
// account whose pin was withdrawn exists: connect says so itself.
func (q *questions) account(ctx context.Context, id string) *answer {
	return q.ask(ctx, "password-vault", id, func(ctx context.Context, a *answer) error {
		_, _, err := q.s.accounts.CheckAccount(ctx, id)
		switch {
		case errors.Is(err, domain.ErrAccountNotFound):
			return nil
		case err == nil, errors.Is(err, domain.ErrAccountNotPinned), errors.Is(err, domain.ErrAccountTLSNotPinned), errors.Is(err, domain.ErrUnsupportedProtocol):
			a.yes = true
			return nil
		}
		return err
	})
}

func (q *questions) access(ctx context.Context, roles []string, resource, action string) *answer {
	key := action + "\x00" + resource + "\x00" + strings.Join(roles, "\x00")
	return q.ask(ctx, "authorization", key, func(ctx context.Context, a *answer) (err error) {
		a.yes, _, err = q.s.authz.CheckAccess(ctx, roles, resource, action)
		return err
	})
}

// revocation asks again, now, what was asked when sess was opened (ADR-0223 §1): its holder, its
// account, the right to the session, and each capability it was granted. cause names the right that
// is gone; empty, none is known to be. err is a question that had no answer. A right that is gone is
// said whatever else had no answer: a refusal is not hidden by an outage.
func (q *questions) revocation(ctx context.Context, sess *domain.Session) (cause string, err error) {
	account := q.account(ctx, sess.PrivilegedAccountID)
	if account.err == nil && !account.yes {
		return domain.CauseAccountDisabled, nil
	}
	user := q.user(ctx, sess.Holder())
	if user.err != nil {
		return "", user.err // without the roles there is nothing to ask Authorization
	}
	if !user.user.Exists || !user.user.Active {
		return domain.CauseUserInactive, nil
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
		a := q.access(ctx, roles, right.resource, right.action)
		switch {
		case a.err != nil:
			err = a.err
		case !a.yes:
			return right.cause, nil
		}
	}
	return "", err
}

// requireRight refuses when the holder of sess no longer holds what opened it, or when nobody can
// say (ADR-0223 §2): nothing is open yet, so there is no grace. A right that is gone is audited as a
// refusal of action, under actorID.
func (s *SessionBrokerService) requireRight(ctx context.Context, sess *domain.Session, actorID, action string) error {
	q := s.newQuestions()
	cause, err := q.revocation(ctx, sess)
	if cause == "" && sess.OnBehalfOf != "" && sess.Status == domain.StatusPendingApproval {
		var initiatorErr error
		if cause, initiatorErr = q.initiatorRevocation(ctx, sess); err == nil {
			err = initiatorErr
		}
	}
	if cause != "" {
		details := protocolDetail(sess.Protocol)
		details["reason"], details["cause"] = domain.EndAccessRevoked, cause
		if sess.Ticket != "" {
			details["ticket"] = sess.Ticket
		}
		if err := s.emitAudit(ctx, actorID, action, "session", sess.ID, details, false); err != nil {
			return fmt.Errorf("%w (auditing a refused right: %v)", domain.ErrUnavailable, err)
		}
		return fmt.Errorf("%w: %w", domain.ErrForbidden, domain.ErrAccessRevoked)
	}
	if err != nil {
		return fmt.Errorf("%w (asking again for the right to the session: %v)", domain.ErrUnavailable, err)
	}
	return nil
}
