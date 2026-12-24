package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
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

// TakeoverProxyClient controls an already-established screen session on its deterministic owner.
// Prepare must not deliver input; Activate is called only after the Broker has acknowledged the
// start audit. Revoke returns only after the administrator channel is closed and requester input
// is restored. No method can connect to a target or retrieve credentials.
type TakeoverProxyClient interface {
	PrepareTakeover(context.Context, string, string, string, string, string, string, string, time.Duration, time.Time) (string, string, time.Time, error)
	ActivateTakeover(context.Context, string, string, string) error
	RevokeTakeover(context.Context, string, string, string, string) (bool, error)
}

type TakeoverAttachCapability struct {
	ProxyTicket   string
	ProxyEndpoint string
	RequestID     string
	ExpiresAt     time.Time
}

const TakeoverProxyTicketTTL = 15 * time.Second

// TakeoverProxyLostGrace is how long past its end a takeover waits for the proxy to confirm it is
// over. The proxy ends it by itself at the deadline, or cuts the session: past the grace, a proxy that
// says nothing holds nothing.
const TakeoverProxyLostGrace = 30 * time.Second

// takeoverCallLimit bounds an opening or a restitution: a dependency that hangs is one that is down.
// takeoverCleanupLimit is for giving a lease back, whatever happened to the call that took it.
const (
	takeoverCallLimit    = 10 * time.Second
	takeoverCleanupLimit = 5 * time.Second
)

type TakeoverService struct {
	sessions  domain.SessionRepository
	takeovers domain.TakeoverRepository
	policy    ShadowPolicyReader
	authz     AuthorizationClient
	mfa       MFAActionClient
	audit     AuditEmitter
	proxy     TakeoverProxyClient
	now       func() time.Time
	newID     func() (string, error)
}

func NewTakeoverService(sessions domain.SessionRepository, takeovers domain.TakeoverRepository,
	policy ShadowPolicyReader, authz AuthorizationClient, mfa MFAActionClient, audit AuditEmitter) *TakeoverService {
	return &TakeoverService{
		sessions: sessions, takeovers: takeovers, policy: policy, authz: authz, mfa: mfa, audit: AuditWithParties(sessions, audit),
		now: time.Now, newID: newTakeoverID,
	}
}

func (s *TakeoverService) WithProxy(proxy TakeoverProxyClient) *TakeoverService {
	s.proxy = proxy
	return s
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
	if actorID == sess.Holder() {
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
	if policy.TakeoverMaxMinutes == 0 {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: the account policy does not bound takeovers", domain.ErrUnavailable)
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

// StartStepUp also says how many minutes the account allows, so that the request can ask for no more.
func (s *TakeoverService) StartStepUp(ctx context.Context, actorID string, actorRoles []string, sessionID string) (MFAActionStart, int, error) {
	_, binding, policy, err := s.binding(ctx, actorID, actorRoles, sessionID)
	if err != nil {
		return MFAActionStart{}, 0, err
	}
	challenge, err := s.mfa.Start(ctx, binding)
	if err != nil {
		return MFAActionStart{}, 0, stepUpError("starting takeover step-up", err)
	}
	return challenge, policy.TakeoverMaxMinutes, nil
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
		duration = policy.TakeoverMaxMinutes
	}
	if duration > policy.TakeoverMaxMinutes {
		return nil, domain.ErrTakeoverTooLong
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
		ID: id, SessionID: sess.ID, AdminUserID: in.ActorID, RequesterUserID: sess.Holder(),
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
		return nil, stepUpError("verifying takeover step-up", err)
	}
	if grant.Grant == "" {
		return nil, domain.ErrForbidden
	}
	if err := s.mfa.Consume(ctx, binding, grant.Grant); err != nil {
		return nil, stepUpError("consuming takeover step-up", err)
	}
	if err := s.audit.EmitEventWithDetails(ctx, in.ActorID, "session.takeover_requested", "session", sess.ID,
		map[string]string{"protocol": sess.Protocol, "takeover_request_id": id, "mode": in.Mode, "consent_mode": consentMode, "duration_minutes": strconv.Itoa(duration)}, true); err != nil {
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
	if actorID == "" || sessionID == "" || requestID == "" || s.takeovers == nil || s.audit == nil || s.proxy == nil {
		return false, domain.ErrUnavailable
	}
	request, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if request.RequesterUserID != actorID && request.AdminUserID != actorID {
		return false, domain.ErrForbidden
	}
	if request.Status != domain.TakeoverActive {
		return false, domain.ErrConflict
	}
	ctx, cancel := context.WithTimeout(ctx, takeoverCallLimit)
	defer cancel()
	confirmed, err := s.proxy.RevokeTakeover(ctx, request.Protocol, sessionID, requestID, request.LeaseID)
	if err != nil {
		return false, fmt.Errorf("%w: revoking takeover proxy channel: %v", domain.ErrUnavailable, err)
	}
	if !confirmed {
		return false, fmt.Errorf("%w: proxy did not confirm requester control restoration", domain.ErrUnavailable)
	}
	// A proxy expiry/disconnect callback may have won the same revoke barrier. Re-read the
	// projection before emitting a second terminal event or attempting a conflicting transition.
	current, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if domain.TakeoverStatusTerminal(current.Status) {
		return true, nil
	}
	reason := "requester_restore"
	if actorID == request.AdminUserID {
		reason = "admin_restore"
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.takeover_ended", "session", sessionID,
		map[string]string{"takeover_request_id": requestID, "reason_code": reason, "proxy_confirmed": "true"}, true); err != nil {
		return false, fmt.Errorf("%w: auditing confirmed takeover restoration: %v", domain.ErrUnavailable, err)
	}
	_, changed, err := s.takeovers.EndTakeover(ctx, sessionID, requestID, domain.TakeoverEnded, reason, s.now().UTC())
	if err != nil {
		return false, fmt.Errorf("%w: persisting confirmed takeover restoration: %v", domain.ErrUnavailable, err)
	}
	return changed, nil
}

// AcknowledgeNotification records that the requester's persistent banner was delivered.
// This is not a consent bypass: it is available only when the current account policy explicitly
// permits notification-only mode, and the requester identity is checked against the session.
func (s *TakeoverService) AcknowledgeNotification(ctx context.Context, actorID, sessionID, requestID string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" || s.sessions == nil || s.takeovers == nil || s.policy == nil || s.audit == nil {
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
	if actorID != sess.Holder() || actorID != request.RequesterUserID || request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID || request.Protocol != sess.Protocol {
		return false, domain.ErrForbidden
	}
	policy, err := s.policy.GetShadowPolicy(ctx, sess.PrivilegedAccountID)
	if err != nil {
		return false, fmt.Errorf("%w: reading takeover notification policy: %v", domain.ErrUnavailable, err)
	}
	if err := policy.Validate(); err != nil {
		return false, fmt.Errorf("%w: invalid takeover notification policy", domain.ErrUnavailable)
	}
	if policy.ConsentRequired || request.ConsentMode != domain.TakeoverConsentNotificationOnly {
		return false, domain.ErrShadowDisabled
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.takeover_notification_acknowledged", "session", sessionID, map[string]string{
		"protocol": request.Protocol, "takeover_request_id": request.ID, "delivery": "persistent_portal_banner",
	}, true); err != nil {
		return false, fmt.Errorf("%w: auditing takeover banner acknowledgement: %v", domain.ErrUnavailable, err)
	}
	return s.takeovers.MarkTakeoverNotificationDelivered(ctx, sessionID, requestID, s.now().UTC())
}

// StartTakeover activates a prepared proxy lease only after the start audit is acknowledged.
// The returned ticket is a short-lived capability for the Gateway, never for the browser.
func (s *TakeoverService) StartTakeover(ctx context.Context, actorID string, actorRoles []string, sessionID, requestID string) (TakeoverAttachCapability, error) {
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, takeoverCallLimit)
	defer cancel()
	// failed gives the lease back and, once takeover_started may be written, says that it did not start.
	failed := func(request *domain.TakeoverRequest, leaseID, reason string) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(caller), takeoverCleanupLimit)
		defer cancel()
		_, _ = s.proxy.RevokeTakeover(cleanup, request.Protocol, sessionID, requestID, leaseID)
		if reason != "" {
			_ = s.audit.EmitEventWithDetails(cleanup, actorID, "session.takeover_start_failed", "session", sessionID, map[string]string{"takeover_request_id": requestID, "reason_code": reason}, false)
		}
	}
	if s.proxy == nil || s.takeovers == nil || s.audit == nil {
		return TakeoverAttachCapability{}, domain.ErrUnavailable
	}
	sess, _, policy, err := s.binding(ctx, actorID, actorRoles, sessionID)
	if err != nil {
		return TakeoverAttachCapability{}, err
	}
	if !policy.Enabled {
		return TakeoverAttachCapability{}, domain.ErrShadowDisabled
	}
	request, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return TakeoverAttachCapability{}, err
	}
	if request.AdminUserID != actorID || request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID || request.RequesterUserID != sess.Holder() || request.Protocol != sess.Protocol {
		return TakeoverAttachCapability{}, domain.ErrForbidden
	}
	if request.Status != domain.TakeoverApproved || request.DecidedAt == nil || !s.now().UTC().Before(request.ExpiresAt) {
		return TakeoverAttachCapability{}, domain.ErrConflict
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return TakeoverAttachCapability{}, fmt.Errorf("%w: generating takeover lease", domain.ErrUnavailable)
	}
	leaseID := "lease_" + hex.EncodeToString(raw[:])
	now := s.now().UTC()
	// The policy of now, not of the request: a maximum lowered since then applies.
	deadline := now.Add(time.Duration(min(request.DurationMinutes, policy.TakeoverMaxMinutes)) * time.Minute)
	if deadline.After(sess.ExpiresAt) {
		deadline = sess.ExpiresAt
	}
	if deadline.After(request.ExpiresAt) {
		deadline = request.ExpiresAt
	}
	if !deadline.After(now) {
		return TakeoverAttachCapability{}, domain.ErrConflict
	}
	ticket, endpoint, ticketExpiry, err := s.proxy.PrepareTakeover(ctx, request.Protocol, sessionID, requestID, actorID, request.RequesterUserID, request.Mode, leaseID, TakeoverProxyTicketTTL, deadline)
	if err != nil {
		return TakeoverAttachCapability{}, fmt.Errorf("%w: preparing takeover proxy lease: %v", domain.ErrUnavailable, err)
	}
	if ticket == "" || endpoint == "" || !ticketExpiry.After(now) || ticketExpiry.After(now.Add(TakeoverProxyTicketTTL+5*time.Second)) {
		failed(request, leaseID, "")
		return TakeoverAttachCapability{}, domain.ErrUnavailable
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.takeover_started", "session", sessionID,
		map[string]string{"protocol": request.Protocol, "takeover_request_id": requestID, "mode": request.Mode, "lease_id": leaseID, "deadline": deadline.Format(time.RFC3339Nano)}, true); err != nil {
		failed(request, leaseID, "")
		return TakeoverAttachCapability{}, fmt.Errorf("%w: acknowledging takeover start audit: %v", domain.ErrUnavailable, err)
	}
	if err := s.proxy.ActivateTakeover(ctx, sessionID, requestID, leaseID); err != nil {
		failed(request, leaseID, "proxy_activation_failed")
		return TakeoverAttachCapability{}, fmt.Errorf("%w: activating takeover proxy lease: %v", domain.ErrUnavailable, err)
	}
	started, err := s.takeovers.StartTakeover(ctx, sessionID, requestID, leaseID, deadline, s.now().UTC())
	if err != nil || !started {
		// takeover_started is written: without this, the journal would hold a takeover nobody ends.
		failed(request, leaseID, "persistence_failed")
		if err != nil {
			return TakeoverAttachCapability{}, fmt.Errorf("%w: persisting takeover activation: %v", domain.ErrUnavailable, err)
		}
		return TakeoverAttachCapability{}, domain.ErrConflict
	}
	return TakeoverAttachCapability{ProxyTicket: ticket, ProxyEndpoint: endpoint, RequestID: requestID, ExpiresAt: ticketExpiry.UTC()}, nil
}

// EndFromProxy accepts a terminal fact only from the mTLS-authenticated RDP/VNC proxy callback.
// The lease ID binds the callback to the active Broker projection and makes duplicate callbacks safe.
func (s *TakeoverService) EndFromProxy(ctx context.Context, sessionID, requestID, leaseID, reasonCode string) (bool, error) {
	if s.takeovers == nil || s.audit == nil || sessionID == "" || requestID == "" || leaseID == "" {
		return false, domain.ErrUnavailable
	}
	request, err := s.takeovers.GetTakeoverRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if domain.TakeoverStatusTerminal(request.Status) {
		return false, nil
	}
	if request.Status != domain.TakeoverActive || request.LeaseID != leaseID {
		return false, domain.ErrConflict
	}
	terminal := domain.TakeoverRevoked
	switch reasonCode {
	case "lease_expired", "admin_attach_timeout":
		terminal = domain.TakeoverExpired
	case "admin_disconnected", "proxy_lost", "audit_unavailable", "recording_unavailable", "policy_revoked", "session_ended", "session_revoked":
		terminal = domain.TakeoverRevoked
	default:
		return false, domain.ErrInvalidTakeoverRequest
	}
	return s.end(ctx, request, "system:rdp-vnc-proxy", terminal, reasonCode, true)
}

// end writes the end of an active takeover, to the audit first. proxyConfirmed says whether the proxy
// said it is over, or the Broker concluded it.
func (s *TakeoverService) end(ctx context.Context, request *domain.TakeoverRequest, actor, terminal, reasonCode string, proxyConfirmed bool) (bool, error) {
	if err := s.audit.EmitEventWithDetails(ctx, actor, "session.takeover_ended", "session", request.SessionID, map[string]string{
		"protocol": request.Protocol, "takeover_request_id": request.ID, "reason_code": reasonCode, "lease_id": request.LeaseID, "proxy_confirmed": strconv.FormatBool(proxyConfirmed),
	}, true); err != nil {
		return false, fmt.Errorf("%w: auditing proxy takeover termination: %v", domain.ErrUnavailable, err)
	}
	_, changed, err := s.takeovers.EndTakeover(ctx, request.SessionID, request.ID, terminal, reasonCode, s.now().UTC())
	if err != nil {
		return false, fmt.Errorf("%w: persisting proxy takeover termination: %v", domain.ErrUnavailable, err)
	}
	return changed, nil
}

func (s *TakeoverService) ExpireDueTakeovers(ctx context.Context, limit int) (int, error) {
	if s.takeovers == nil || s.proxy == nil {
		return 0, domain.ErrUnavailable
	}
	// Each failure is said at the end and keeps none of the others open.
	due, err := s.takeovers.ListDueTakeovers(ctx, s.now().UTC(), limit)
	failures := []error{err}
	ended := 0
	for _, request := range due {
		confirmed, revokeErr := s.proxy.RevokeTakeover(ctx, request.Protocol, request.SessionID, request.ID, request.LeaseID)
		var changed bool
		var endErr error
		switch {
		case revokeErr == nil && confirmed:
			changed, endErr = s.EndFromProxy(ctx, request.SessionID, request.ID, request.LeaseID, "lease_expired")
		case request.TakeoverExpiresAt != nil && s.now().After(request.TakeoverExpiresAt.Add(TakeoverProxyLostGrace)):
			changed, endErr = s.end(ctx, request, "system:session-broker", domain.TakeoverRevoked, "proxy_lost", false)
		default: // left active: the next pass asks again
		}
		if endErr != nil {
			failures = append(failures, endErr)
			continue
		}
		if changed {
			ended++
		}
	}
	return ended, errors.Join(failures...)
}

func (s *TakeoverService) RunExpiry(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := s.ExpireDueTakeovers(passCtx, 50)
		cancel()
		if n > 0 || err != nil {
			log.Printf("session-broker: ADR-0206 takeover deadline reconciliation ended %d lease(s): %v", n, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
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
