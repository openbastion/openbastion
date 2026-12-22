package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	TakeoverResourcePrefix = "session-takeover:account:"
	TakeoverAction         = "session:takeover"
)

type TakeoverRequestInput struct {
	ActorID         string
	ActorRoles      []string
	SessionID       string
	Mode            string
	Justification   string
	TicketReference string
	DurationMinutes int
	MFAProof        MFAActionProof
}

type TakeoverService struct {
	sessions  domain.SessionRepository
	takeovers domain.TakeoverRepository
	policy    ShadowPolicyReader
	authz     AuthorizationClient
	mfa       MFAActionClient
	audit     AuditEmitter
	now       func() time.Time
	newID     func() (string, error)
}

func NewTakeoverService(sessions domain.SessionRepository, takeovers domain.TakeoverRepository,
	policy ShadowPolicyReader, authz AuthorizationClient, mfa MFAActionClient, audit AuditEmitter) *TakeoverService {
	return &TakeoverService{
		sessions: sessions, takeovers: takeovers, policy: policy, authz: authz, mfa: mfa, audit: audit,
		now: time.Now, newID: newTakeoverID,
	}
}

func (s *TakeoverService) WithClock(now func() time.Time) *TakeoverService {
	if now != nil {
		s.now = now
	}
	return s
}

func (s *TakeoverService) WithIDGenerator(next func() (string, error)) *TakeoverService {
	if next != nil {
		s.newID = next
	}
	return s
}

func newTakeoverID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "tak_" + hex.EncodeToString(raw[:]), nil
}

func (s *TakeoverService) binding(ctx context.Context, actorID string, actorRoles []string, sessionID string) (*domain.Session, MFAActionBinding, domain.ShadowPolicy, error) {
	if actorID == "" || sessionID == "" {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrForbidden
	}
	if s.sessions == nil || s.takeovers == nil || s.policy == nil || s.authz == nil || s.mfa == nil || s.audit == nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrUnavailable
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
			return nil, MFAActionBinding{}, domain.ShadowPolicy{}, err
		}
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: reading target session: %v", domain.ErrUnavailable, err)
	}
	if err := sess.RequireAttested(); err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, err
	}
	if actorID == sess.RequestedBy {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrForbidden
	}
	if sess.EffectiveStatus(s.now()) != domain.StatusActive {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrConflict
	}
	if sess.Protocol != domain.TakeoverProtocolRDP && sess.Protocol != domain.TakeoverProtocolVNC {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrUnsupportedProtocol
	}
	policy, err := s.policy.GetShadowPolicy(ctx, sess.PrivilegedAccountID)
	if err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: reading account takeover policy: %v", domain.ErrUnavailable, err)
	}
	if err := policy.Validate(); err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: invalid account takeover policy", domain.ErrUnavailable)
	}
	if !policy.Enabled {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrShadowDisabled
	}
	allowed, _, err := s.authz.CheckAccess(ctx, actorRoles, TakeoverResourcePrefix+sess.PrivilegedAccountID, TakeoverAction)
	if err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: checking takeover permission: %v", domain.ErrUnavailable, err)
	}
	if !allowed {
		if err := s.audit.EmitEvent(ctx, actorID, "session.takeover_refused", "session", sess.ID, false); err != nil {
			return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: auditing refused takeover request: %v", domain.ErrUnavailable, err)
		}
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrForbidden
	}
	binding := MFAActionBinding{ActorUserID: actorID, SessionID: sess.ID, AccountID: sess.PrivilegedAccountID, Protocol: sess.Protocol, Action: TakeoverAction}
	return sess, binding, policy, nil
}

func (s *TakeoverService) StartStepUp(ctx context.Context, actorID string, actorRoles []string, sessionID string) (MFAActionStart, error) {
	_, binding, _, err := s.binding(ctx, actorID, actorRoles, sessionID)
	if err != nil {
		return MFAActionStart{}, err
	}
	return s.mfa.Start(ctx, binding)
}

func (s *TakeoverService) Request(ctx context.Context, in TakeoverRequestInput) (*domain.TakeoverRequest, error) {
	sess, binding, policy, err := s.binding(ctx, in.ActorID, in.ActorRoles, in.SessionID)
	if err != nil {
		return nil, err
	}
	if in.Mode != domain.TakeoverModeShared && in.Mode != domain.TakeoverModeExclusive {
		return nil, domain.ErrInvalidTakeoverRequest
	}
	duration := in.DurationMinutes
	if duration == 0 {
		duration = domain.TakeoverMaximumMinutes
	}
	if duration < 1 || duration > domain.TakeoverMaximumMinutes {
		return nil, domain.ErrInvalidTakeoverRequest
	}
	id, err := s.newID()
	if err != nil {
		return nil, fmt.Errorf("%w: generating takeover request id", domain.ErrUnavailable)
	}
	now := s.now().UTC()
	consentMode, status := domain.TakeoverConsentExplicit, domain.TakeoverPendingConsent
	if !policy.ConsentRequired {
		consentMode, status = domain.TakeoverConsentNotificationOnly, domain.TakeoverNotificationRequired
	}
	request := &domain.TakeoverRequest{
		ID: id, SessionID: sess.ID, AdminUserID: in.ActorID, RequesterUserID: sess.RequestedBy,
		AccountID: sess.PrivilegedAccountID, Protocol: sess.Protocol, Mode: in.Mode,
		Status: status, ConsentMode: consentMode,
		Justification: in.Justification, TicketReference: in.TicketReference, DurationMinutes: duration,
		RequestedAt: now, ExpiresAt: sess.ExpiresAt.UTC(), Revision: 1,
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	grant, err := s.mfa.Verify(ctx, binding, in.MFAProof)
	if err != nil {
		return nil, fmt.Errorf("%w: verifying takeover step-up: %v", domain.ErrUnavailable, err)
	}
	if grant.Grant == "" {
		return nil, domain.ErrForbidden
	}
	if err := s.mfa.Consume(ctx, binding, grant.Grant); err != nil {
		return nil, fmt.Errorf("%w: consuming takeover step-up: %v", domain.ErrUnavailable, err)
	}
	if err := s.audit.EmitEventWithDetails(ctx, in.ActorID, "session.takeover_requested", "session", sess.ID,
		map[string]string{"protocol": sess.Protocol, "takeover_request_id": id, "mode": in.Mode, "consent_mode": consentMode}, true); err != nil {
		return nil, fmt.Errorf("%w: auditing takeover request: %v", domain.ErrUnavailable, err)
	}
	if err := s.takeovers.CreateTakeoverRequest(ctx, request); err != nil {
		return nil, fmt.Errorf("%w: persisting takeover request: %v", domain.ErrUnavailable, err)
	}
	return request, nil
}

func (s *TakeoverService) Decide(ctx context.Context, actorID, sessionID, requestID, decision string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" {
		return false, domain.ErrForbidden
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return false, err
	}
	if err := sess.RequireAttested(); err != nil {
		return false, err
	}
	request, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if request.RequesterUserID != actorID || request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID {
		return false, domain.ErrForbidden
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.takeover_decided", "session", sessionID,
		map[string]string{"takeover_request_id": requestID, "decision": decision}, true); err != nil {
		return false, fmt.Errorf("%w: auditing takeover decision: %v", domain.ErrUnavailable, err)
	}
	return s.takeovers.DecideTakeoverRequest(ctx, sessionID, requestID, actorID, decision, s.now().UTC())
}

func (s *TakeoverService) Restore(ctx context.Context, actorID, sessionID, requestID string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" || s.takeovers == nil || s.audit == nil {
		return false, domain.ErrForbidden
	}
	request, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if request.RequesterUserID != actorID && request.AdminUserID != actorID {
		return false, domain.ErrForbidden
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.takeover_restored", "session", sessionID,
		map[string]string{"takeover_request_id": requestID, "returned_to": request.RequesterUserID}, true); err != nil {
		return false, fmt.Errorf("%w: auditing takeover restoration: %v", domain.ErrUnavailable, err)
	}
	return s.takeovers.RestoreTakeoverControl(ctx, sessionID, requestID, request.RequesterUserID, s.now().UTC())
}

func (s *TakeoverService) Current(ctx context.Context, actorID, sessionID string) (*domain.TakeoverRequest, error) {
	if actorID == "" || sessionID == "" || s.sessions == nil || s.takeovers == nil {
		return nil, domain.ErrForbidden
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if err := sess.RequireAttested(); err != nil {
		return nil, err
	}
	request, err := s.takeovers.CurrentTakeoverRequest(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if actorID != request.AdminUserID && actorID != request.RequesterUserID {
		return nil, domain.ErrForbidden
	}
	return request, nil
}
