package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// SessionOnBehalfResourcePrefix prefixes the RBAC resource that lets somebody open a session for
// another person: "session-on-behalf:account:{accountId}", with ActionCreateOnBehalf (ADR-0207 §5).
// session:create does not give it, nor the reverse.
const (
	SessionOnBehalfResourcePrefix = "session-on-behalf:account:"
	ActionCreateOnBehalf          = "session:create-on-behalf"
)

// AuditActionAdminLaunch is written before the session exists, and for every refusal (ADR-0207 §10).
const AuditActionAdminLaunch = "session.admin_launch_started"

// The bounds of the justification: those of ADR-0224.
const (
	MinOnBehalfJustification      = MinTerminationReason
	MaxOnBehalfJustificationBytes = MaxTerminationReasonBytes
)

var (
	// ErrInvalidOnBehalf: the request does not have the shape of one. Its message says which bound,
	// never the value.
	ErrInvalidOnBehalf = errors.New("invalid request")
	// ErrOnBehalfForbidden: the caller may not open a session for somebody else on this account.
	ErrOnBehalfForbidden = errors.New("no policy lets you open a session for somebody else on this account")
	// ErrBeneficiaryNotEligible does not say why: unknown, disabled and without the right are told
	// apart in the audit only.
	ErrBeneficiaryNotEligible = errors.New("this person cannot open this session themselves, so it cannot be opened for them")
	// ErrApproverIsInitiator and ErrNoApprover: the account asks for an approval nobody could give.
	ErrApproverIsInitiator = errors.New("you are this person's manager, so you would approve your own request: ask them to request the session themselves, then approve it")
	ErrNoApprover          = errors.New("this account requires an approval and this person has no manager to give it")
)

// Why a request on behalf was refused: the `reason_code` of its event.
const (
	reasonNotAllowed          = "not_allowed"
	reasonBeneficiaryUnknown  = "beneficiary_unknown"
	reasonBeneficiaryInactive = "beneficiary_inactive"
	reasonBeneficiaryNoRight  = "beneficiary_no_right"
	reasonAccountRefused      = "account_refused"
	reasonProtocolMismatch    = "protocol_mismatch"
	reasonApproverIsInitiator = "approver_is_initiator"
	reasonNoApprover          = "no_approver"
	reasonTooManyPending      = "too_many_pending"
)

// OnBehalfInput is a session RequestedBy opens for OnBehalfOf (ADR-0207). RequestedBy and ActorRoles
// are the Gateway's, from the verified token.
type OnBehalfInput struct {
	RequestedBy     string
	ActorRoles      []string
	OnBehalfOf      string
	AccountID       string
	Protocol        string
	Justification   string
	Ticket          string
	DurationMinutes int
}

func (s *SessionBrokerService) validateOnBehalf(in *OnBehalfInput) error {
	invalid := func(why string) error { return fmt.Errorf("%w: %s", ErrInvalidOnBehalf, why) }
	in.Justification = strings.TrimSpace(in.Justification)
	switch {
	case !wellFormedAccountID(in.AccountID):
		return invalid("targetAccountId is not an account identifier")
	case !wellFormedAccountID(in.OnBehalfOf):
		return invalid("onBehalfOf is not a user identifier")
	case in.OnBehalfOf == in.RequestedBy:
		return invalid("onBehalfOf is the caller: a session for oneself is POST /sessions")
	case utf8.RuneCountInString(in.Justification) < MinOnBehalfJustification, len(in.Justification) > MaxOnBehalfJustificationBytes,
		!utf8.ValidString(in.Justification), strings.IndexFunc(in.Justification, unicode.IsControl) >= 0:
		return invalid(fmt.Sprintf("justification must be at least %d characters and at most %d bytes, without control characters",
			MinOnBehalfJustification, MaxOnBehalfJustificationBytes))
	case !s.validTicket(in.Ticket):
		return invalid("ticket is required, in the declared format")
	case !domain.ValidSessionMinutes(in.DurationMinutes):
		return invalid(domain.ErrInvalidDuration.Error())
	}
	return nil
}

// CreateOnBehalf opens a session on an account for somebody else (ADR-0207). It gives no right: the
// beneficiary must be able to open that session themselves, and its clipboard and tunnel come from
// their roles. The caller's own right is asked first, so that nobody learns anything of an account or
// a person without it. A refusal is an event and no row: a row would show in the beneficiary's own
// sessions.
func (s *SessionBrokerService) CreateOnBehalf(ctx context.Context, in OnBehalfInput) (*domain.Session, error) {
	if in.RequestedBy == "" {
		return nil, fmt.Errorf("%w: opening a session needs an authenticated user", domain.ErrForbidden)
	}
	if _, err := s.proxies.Select(in.Protocol); err != nil {
		return nil, domain.ErrUnsupportedProtocol
	}
	if err := s.validateOnBehalf(&in); err != nil {
		return nil, err
	}
	now := s.clock()
	sess := &domain.Session{
		ID: randomID("session"), Protocol: in.Protocol, RequesterID: in.RequestedBy, OnBehalfOf: in.OnBehalfOf,
		PrivilegedAccountID: in.AccountID, Justification: in.Justification, Ticket: in.Ticket, CreatedAt: now,
		DurationMinutes: in.DurationMinutes, ExpiresAt: now.Add(time.Duration(in.DurationMinutes) * time.Minute),
	}
	ctx = withParties(ctx, sess)
	event := func(reasonCode string) error {
		details := protocolDetail(in.Protocol)
		details["account_id"], details["ticket"] = in.AccountID, in.Ticket
		if reasonCode != "" {
			details["reason_code"] = reasonCode
		}
		return s.emitAudit(ctx, in.RequestedBy, AuditActionAdminLaunch, "session", sess.ID, details, reasonCode == "")
	}
	refuse := func(reasonCode string, refusal error) (*domain.Session, error) {
		if err := event(reasonCode); err != nil {
			return nil, fmt.Errorf("%w: auditing a refused session on behalf: %v", domain.ErrUnavailable, err)
		}
		return nil, refusal
	}

	allowed, _, err := s.authz.CheckAccess(ctx, in.ActorRoles, SessionOnBehalfResourcePrefix+in.AccountID, ActionCreateOnBehalf)
	if err != nil {
		return nil, fmt.Errorf("%w: asking for the right to open a session on behalf: %v", domain.ErrUnavailable, err)
	}
	if !allowed {
		return refuse(reasonNotAllowed, ErrOnBehalfForbidden)
	}
	roles, right, reasonCode, err := s.beneficiary(ctx, in.OnBehalfOf, in.AccountID)
	if err != nil {
		return nil, fmt.Errorf("%w: asking for the beneficiary's right: %v", domain.ErrUnavailable, err)
	}
	if reasonCode != "" {
		return refuse(reasonCode, ErrBeneficiaryNotEligible)
	}

	approval, protocol, err := s.accounts.CheckAccount(ctx, in.AccountID)
	switch {
	case errors.Is(err, domain.ErrAccountNotFound), errors.Is(err, domain.ErrAccountNotPinned),
		errors.Is(err, domain.ErrAccountTLSNotPinned), errors.Is(err, domain.ErrAccountCreator), errors.Is(err, domain.ErrUnsupportedProtocol):
		return refuse(reasonAccountRefused, err)
	case err != nil:
		return nil, fmt.Errorf("%w: checking the account: %v", domain.ErrUnavailable, err)
	case protocol != in.Protocol:
		return refuse(reasonProtocolMismatch, domain.ErrProtocolMismatch)
	}
	if approval {
		if s.workflow == nil {
			return nil, fmt.Errorf("%w: Workflow Service is not configured", domain.ErrUnavailable)
		}
		approver, err := s.workflow.ResolveApprover(ctx, in.OnBehalfOf)
		switch {
		case err != nil && !errors.Is(err, domain.ErrNotFound):
			return nil, fmt.Errorf("%w: asking who approves for the beneficiary: %v", domain.ErrUnavailable, err)
		case err != nil || approver == "":
			return refuse(reasonNoApprover, ErrNoApprover)
		case approver == in.RequestedBy:
			return refuse(reasonApproverIsInitiator, ErrApproverIsInitiator)
		}
		if err := s.countPending(ctx, in.RequestedBy, now); errors.Is(err, domain.ErrTooManyPending) {
			return refuse(reasonTooManyPending, err)
		} else if err != nil {
			return nil, err
		}
	}

	s.grantCapabilities(ctx, sess, roles)
	if err := event(""); err != nil {
		return nil, fmt.Errorf("%w: auditing a session on behalf: %v", domain.ErrUnavailable, err)
	}
	if approval {
		return s.requestApproval(ctx, sess, ApprovalTicketInput{Value: in.Ticket, IsString: true}, now)
	}
	sess.ExpiresAt = right.bound(sess.ExpiresAt)
	return s.grant(ctx, sess)
}

// beneficiary asks Authentication who userID is now and Authorization whether they may open a session
// on the account. reasonCode is empty when they may. Both are always asked: whoever is waiting for
// the answer must not learn from an outage, nor from how long it takes, that a person does not exist.
// The conditions of access are not asked of somebody who is not there: their connect meets them, or not
// (ADR-0236 §11).
func (s *SessionBrokerService) beneficiary(ctx context.Context, userID, accountID string) (roles []string, d AccessDecision, reasonCode string, err error) {
	q := s.newQuestions()
	user := q.user(ctx, userID)
	if user.err != nil {
		return nil, d, "", user.err
	}
	roles = slices.Clone(user.user.Roles)
	right := q.access(ctx, accesscontext.Facts{}, roles, "vault:account:"+accountID, "session:create")
	switch {
	case right.err != nil:
		return nil, d, "", right.err
	case !user.user.Exists:
		return nil, d, reasonBeneficiaryUnknown, nil
	case !user.user.Active:
		return nil, d, reasonBeneficiaryInactive, nil
	case !right.yes && len(right.decision.Unmet) == 0:
		return nil, d, reasonBeneficiaryNoRight, nil
	}
	return roles, right.decision, "", nil
}

// initiatorRevocation asks again, before an approval, what let the administrator ask for sess
// (ADR-0207 §9). Once the session is active it depends on its holder alone.
func (q *questions) initiatorRevocation(ctx context.Context, sess *domain.Session) (cause string, err error) {
	user := q.user(ctx, sess.RequesterID)
	if user.err != nil {
		return "", user.err
	}
	if !user.user.Exists || !user.user.Active {
		return domain.CauseInitiatorInactive, nil
	}
	right := q.access(ctx, accesscontext.Facts{}, slices.Clone(user.user.Roles), SessionOnBehalfResourcePrefix+sess.PrivilegedAccountID, ActionCreateOnBehalf)
	if right.err == nil && !right.yes {
		return domain.CauseInitiatorPolicy, nil
	}
	return "", right.err
}
