package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	ShadowObserveResourcePrefix = "session-observe:account:"
	ShadowObserveAction         = "session:observe"
)

// ShadowPolicyReader exposes only the account's Shadow policy; it cannot fetch credentials.
type ShadowPolicyReader interface {
	GetShadowPolicy(context.Context, string) (domain.ShadowPolicy, error)
}

// ShadowProxyClient attaches to an already-running RDP/VNC screen session. It has no
// target-connect or credential-fetch operation; the returned ticket is server-side only.
type ShadowProxyClient interface {
	EstablishShadowAttachment(context.Context, string, string, string, string, time.Duration, time.Duration, time.Time) (string, string, time.Time, error)
	RenewShadowAttachment(context.Context, string, string, string, string, time.Duration, time.Time) error
	RevokeShadowAttachment(context.Context, string, string, string) error
}

type ShadowAttachCapability struct {
	ProxyTicket   string
	ProxyEndpoint string
	RequestID     string
	ExpiresAt     time.Time
}

const (
	ShadowProxyTicketTTL             = 15 * time.Second
	ShadowProxyLeaseTTL              = 15 * time.Second
	ShadowProxyLeaseRenewInterval    = 5 * time.Second
	maxConcurrentShadowLeaseRenewals = 32
)

func newShadowLeaseID() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "lease_" + hex.EncodeToString(raw[:]), nil
}

type ShadowRequestInput struct {
	ActorID         string
	ActorRoles      []string
	SessionID       string
	Justification   string
	TicketReference string
	DurationMinutes int // zero selects the account's configured default
	MFAProof        MFAActionProof
}

// ShadowService owns authorization and lifecycle decisions for read-only observation.
// It has no target-connect, credential, or proxy-input capability.
type ShadowService struct {
	sessions domain.SessionRepository
	shadow   domain.ShadowRepository
	policy   ShadowPolicyReader
	authz    AuthorizationClient
	mfa      MFAActionClient
	audit    AuditEmitter
	proxy    ShadowProxyClient
	now      func() time.Time
	newID    func() (string, error)
}

func NewShadowService(sessions domain.SessionRepository, shadow domain.ShadowRepository, policy ShadowPolicyReader,
	authz AuthorizationClient, mfa MFAActionClient, audit AuditEmitter) *ShadowService {
	return &ShadowService{sessions: sessions, shadow: shadow, policy: policy, authz: authz, mfa: mfa, audit: audit,
		now: time.Now, newID: newShadowID}
}

func (s *ShadowService) WithProxy(proxy ShadowProxyClient) *ShadowService {
	s.proxy = proxy
	return s
}

func (s *ShadowService) WithClock(now func() time.Time) *ShadowService {
	if now != nil {
		s.now = now
	}
	return s
}

func (s *ShadowService) WithIDGenerator(next func() (string, error)) *ShadowService {
	if next != nil {
		s.newID = next
	}
	return s
}

func newShadowID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "shd_" + hex.EncodeToString(raw[:]), nil
}

func (s *ShadowService) binding(ctx context.Context, actorID string, actorRoles []string, sessionID string) (*domain.Session, MFAActionBinding, domain.ShadowPolicy, error) {
	if actorID == "" || sessionID == "" {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrForbidden
	}
	if s.sessions == nil || s.shadow == nil || s.policy == nil || s.authz == nil || s.mfa == nil || s.audit == nil {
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
	if sess.Protocol != domain.ShadowProtocolRDP && sess.Protocol != domain.ShadowProtocolVNC {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrUnsupportedProtocol
	}
	policy, err := s.policy.GetShadowPolicy(ctx, sess.PrivilegedAccountID)
	if err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: reading account Shadow policy: %v", domain.ErrUnavailable, err)
	}
	if err := policy.Validate(); err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: invalid account Shadow policy", domain.ErrUnavailable)
	}
	if !policy.Enabled {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrShadowDisabled
	}
	allowed, _, err := s.authz.CheckAccess(ctx, actorRoles, ShadowObserveResourcePrefix+sess.PrivilegedAccountID, ShadowObserveAction)
	if err != nil {
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: checking Shadow permission: %v", domain.ErrUnavailable, err)
	}
	if !allowed {
		if err := s.audit.EmitEvent(ctx, actorID, "session.shadow_refused", "session", sess.ID, false); err != nil {
			return nil, MFAActionBinding{}, domain.ShadowPolicy{}, fmt.Errorf("%w: auditing refused Shadow request: %v", domain.ErrUnavailable, err)
		}
		return nil, MFAActionBinding{}, domain.ShadowPolicy{}, domain.ErrForbidden
	}
	binding := MFAActionBinding{ActorUserID: actorID, SessionID: sess.ID, AccountID: sess.PrivilegedAccountID, Protocol: sess.Protocol, Action: ShadowObserveAction}
	return sess, binding, policy, nil
}

// StartStepUp creates an action-bound MFA challenge. Its binding is derived only from the
// verified caller and the attested target session, never from client-supplied account/protocol.
func (s *ShadowService) StartStepUp(ctx context.Context, actorID string, actorRoles []string, sessionID string) (MFAActionStart, error) {
	_, binding, _, err := s.binding(ctx, actorID, actorRoles, sessionID)
	if err != nil {
		return MFAActionStart{}, err
	}
	challenge, err := s.mfa.Start(ctx, binding)
	if err != nil {
		return MFAActionStart{}, fmt.Errorf("%w: starting Shadow step-up: %v", domain.ErrUnavailable, err)
	}
	return challenge, nil
}

// Request consumes a one-use MFA grant before persisting a bounded request. The only possible
// protocols are RDP/VNC; no target reconnection, Vault scope, credential, or observer input is
// created by this service.
func (s *ShadowService) Request(ctx context.Context, in ShadowRequestInput) (*domain.ShadowRequest, error) {
	sess, binding, policy, err := s.binding(ctx, in.ActorID, in.ActorRoles, in.SessionID)
	if err != nil {
		return nil, err
	}
	duration := in.DurationMinutes
	if duration == 0 {
		duration = policy.DefaultDurationMinutes
	}
	if duration < 1 || duration > domain.ShadowMaximumMinutes {
		return nil, domain.ErrInvalidShadowRequest
	}
	id, err := s.newID()
	if err != nil {
		return nil, fmt.Errorf("%w: generating Shadow request id", domain.ErrUnavailable)
	}
	now := s.now().UTC()
	consentMode, status := domain.ShadowConsentExplicit, domain.ShadowPendingConsent
	if !policy.ConsentRequired {
		consentMode, status = domain.ShadowConsentNotificationOnly, domain.ShadowNotificationRequired
	}
	request := &domain.ShadowRequest{
		ID: id, SessionID: sess.ID, ObserverUserID: in.ActorID, RequesterUserID: sess.RequestedBy,
		AccountID: sess.PrivilegedAccountID, Protocol: sess.Protocol, Status: status, ConsentMode: consentMode,
		Justification: in.Justification, TicketReference: in.TicketReference, DurationMinutes: duration,
		RequestedAt: now, ExpiresAt: sess.ExpiresAt.UTC(), Revision: 1,
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	grant, err := s.mfa.Verify(ctx, binding, in.MFAProof)
	if err != nil {
		return nil, fmt.Errorf("%w: verifying Shadow step-up: %v", domain.ErrUnavailable, err)
	}
	if grant.Grant == "" {
		return nil, domain.ErrForbidden
	}
	if err := s.mfa.Consume(ctx, binding, grant.Grant); err != nil {
		return nil, fmt.Errorf("%w: consuming Shadow step-up: %v", domain.ErrUnavailable, err)
	}
	// Audit is acknowledged before the request can become visible or actionable.
	if err := s.audit.EmitEventWithDetails(ctx, in.ActorID, "session.shadow_requested", "session", sess.ID,
		map[string]string{"protocol": sess.Protocol, "shadow_request_id": id, "consent_mode": consentMode}, true); err != nil {
		return nil, fmt.Errorf("%w: auditing Shadow request: %v", domain.ErrUnavailable, err)
	}
	if err := s.shadow.CreateShadowRequest(ctx, request); err != nil {
		return nil, fmt.Errorf("%w: persisting Shadow request: %v", domain.ErrUnavailable, err)
	}
	return request, nil
}

// Availability is a read-only server decision used to hide the request action until
// session, policy, authorization and cumulative budget checks all pass.
func (s *ShadowService) Availability(ctx context.Context, actorID string, actorRoles []string, sessionID string) (bool, error) {
	if actorID == "" || sessionID == "" || s.sessions == nil || s.shadow == nil || s.policy == nil || s.authz == nil {
		return false, domain.ErrUnavailable
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: reading Shadow availability session: %v", domain.ErrUnavailable, err)
	}
	if err := sess.RequireAttested(); err != nil {
		return false, nil
	}
	if actorID == sess.RequestedBy || sess.EffectiveStatus(s.now()) != domain.StatusActive ||
		(sess.Protocol != domain.ShadowProtocolRDP && sess.Protocol != domain.ShadowProtocolVNC) {
		return false, nil
	}
	policy, err := s.policy.GetShadowPolicy(ctx, sess.PrivilegedAccountID)
	if err != nil {
		return false, fmt.Errorf("%w: reading Shadow availability policy: %v", domain.ErrUnavailable, err)
	}
	if err := policy.Validate(); err != nil {
		return false, fmt.Errorf("%w: invalid Shadow availability policy", domain.ErrUnavailable)
	}
	if !policy.Enabled {
		return false, nil
	}
	allowed, _, err := s.authz.CheckAccess(ctx, actorRoles, ShadowObserveResourcePrefix+sess.PrivilegedAccountID, ShadowObserveAction)
	if err != nil {
		return false, fmt.Errorf("%w: checking Shadow availability permission: %v", domain.ErrUnavailable, err)
	}
	if !allowed {
		return false, nil
	}
	request, budget, err := s.shadow.CurrentShadowRequest(ctx, sessionID)
	if err == nil && request != nil && !domain.ShadowStatusTerminal(request.Status) {
		return false, nil
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return false, fmt.Errorf("%w: reading Shadow availability state: %v", domain.ErrUnavailable, err)
	}
	if budget != nil && budget.ConsumedSeconds+budget.ReservedSeconds >= domain.ShadowMaximumSeconds {
		return false, nil
	}
	return true, nil
}

// Current returns the signed current projection only to the session requester or the
// observer. A missing Shadow request is an ordinary empty result, not a storage error.
func (s *ShadowService) Current(ctx context.Context, actorID, sessionID string) (*domain.ShadowRequest, error) {
	if actorID == "" || sessionID == "" || s.sessions == nil || s.shadow == nil {
		return nil, domain.ErrForbidden
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if err := sess.RequireAttested(); err != nil {
		return nil, err
	}
	request, _, err := s.shadow.CurrentShadowRequest(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID || request.Protocol != sess.Protocol || request.RequesterUserID != sess.RequestedBy {
		return nil, domain.ErrMetadataIntegrity
	}
	if actorID != request.RequesterUserID && actorID != request.ObserverUserID {
		return nil, domain.ErrForbidden
	}
	return request, nil
}

// AcknowledgeNotification is called by the requester after the persistent User Portal
// banner is rendered. It is not consent: policy explicitly permits notification-only mode.
// The acknowledgement is audited before the signed request projection becomes actionable.
func (s *ShadowService) AcknowledgeNotification(ctx context.Context, actorID, sessionID, requestID string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" || s.sessions == nil || s.shadow == nil || s.policy == nil || s.audit == nil {
		return false, domain.ErrForbidden
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return false, err
	}
	if err := sess.RequireAttested(); err != nil {
		return false, err
	}
	request, _, err := s.shadow.GetShadowRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID || request.Protocol != sess.Protocol || request.RequesterUserID != sess.RequestedBy || actorID != request.RequesterUserID {
		return false, domain.ErrForbidden
	}
	if request.ConsentMode != domain.ShadowConsentNotificationOnly {
		return false, domain.ErrConflict
	}
	if request.Status == domain.ShadowApproved && request.DecidedAt != nil {
		return false, nil
	}
	if request.Status != domain.ShadowNotificationRequired {
		return false, domain.ErrConflict
	}
	policy, err := s.policy.GetShadowPolicy(ctx, request.AccountID)
	if err != nil {
		return false, fmt.Errorf("%w: reading notification-only policy: %v", domain.ErrUnavailable, err)
	}
	if err := policy.Validate(); err != nil {
		return false, fmt.Errorf("%w: invalid notification-only policy", domain.ErrUnavailable)
	}
	if !policy.Enabled || policy.ConsentRequired {
		return false, domain.ErrShadowDisabled
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_notification_acknowledged", "session", sessionID, map[string]string{"protocol": request.Protocol, "shadow_request_id": request.ID, "delivery": "portal_banner_rendered"}, true); err != nil {
		return false, fmt.Errorf("%w: auditing Shadow notification acknowledgement: %v", domain.ErrUnavailable, err)
	}
	return s.shadow.MarkShadowNotificationDelivered(ctx, sessionID, requestID, s.now().UTC())
}

// StartObservation reserves the cumulative budget, arms the existing screen proxy, and
// acknowledges session.shadow_started before returning the proxy capability to Gateway. The
// browser never receives this capability; Gateway exchanges it for its own one-shot app ticket.
func (s *ShadowService) StartObservation(ctx context.Context, actorID string, actorRoles []string, sessionID string) (ShadowAttachCapability, error) {
	sess, _, policy, err := s.binding(ctx, actorID, actorRoles, sessionID)
	if err != nil {
		return ShadowAttachCapability{}, err
	}
	if s.proxy == nil || s.audit == nil || s.shadow == nil {
		return ShadowAttachCapability{}, domain.ErrUnavailable
	}
	request, _, err := s.shadow.CurrentShadowRequest(ctx, sessionID)
	if err != nil {
		return ShadowAttachCapability{}, err
	}
	if request == nil {
		return ShadowAttachCapability{}, domain.ErrNotFound
	}
	if request.ObserverUserID != actorID {
		return ShadowAttachCapability{}, domain.ErrForbidden
	}
	if request.Status != domain.ShadowApproved {
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	switch request.ConsentMode {
	case domain.ShadowConsentExplicit:
	case domain.ShadowConsentNotificationOnly:
		if policy.ConsentRequired || request.DecidedAt == nil {
			return ShadowAttachCapability{}, domain.ErrConflict
		}
	default:
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	if request.SessionID != sess.ID || request.AccountID != sess.PrivilegedAccountID || request.RequesterUserID != sess.RequestedBy || request.Protocol != sess.Protocol {
		return ShadowAttachCapability{}, domain.ErrMetadataIntegrity
	}
	if !policy.Enabled {
		return ShadowAttachCapability{}, domain.ErrShadowDisabled
	}
	now := s.now().UTC()
	if !now.Before(request.ExpiresAt) {
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	reserved, err := s.shadow.ReserveShadowBudget(ctx, sessionID, request.ID, request.DurationMinutes*60, now)
	if err != nil {
		return ShadowAttachCapability{}, err
	}
	if reserved == nil || reserved.ReservedRequestID != request.ID || reserved.ReservedSeconds != request.DurationMinutes*60 {
		if reserved != nil {
			_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		}
		return ShadowAttachCapability{}, domain.ErrInvalidShadowBudget
	}
	leaseID, err := newShadowLeaseID()
	if err != nil {
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		return ShadowAttachCapability{}, fmt.Errorf("%w: generating Shadow lease id", domain.ErrUnavailable)
	}
	observationDeadline := now.Add(time.Duration(reserved.ReservedSeconds) * time.Second)
	if observationDeadline.After(sess.ExpiresAt) {
		observationDeadline = sess.ExpiresAt
	}
	if observationDeadline.After(request.ExpiresAt) {
		observationDeadline = request.ExpiresAt
	}
	if !observationDeadline.After(now) {
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	proxyTicket, proxyEndpoint, expiresAt, err := s.proxy.EstablishShadowAttachment(ctx, request.Protocol, sessionID, request.ID, leaseID, ShadowProxyTicketTTL, ShadowProxyLeaseTTL, observationDeadline)
	if err != nil {
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		return ShadowAttachCapability{}, fmt.Errorf("%w: arming existing screen stream: %v", domain.ErrUnavailable, err)
	}
	if proxyTicket == "" || proxyEndpoint == "" || !expiresAt.After(now) || expiresAt.After(now.Add(ShadowProxyTicketTTL+5*time.Second)) {
		_ = s.proxy.RevokeShadowAttachment(ctx, request.Protocol, sessionID, request.ID)
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		return ShadowAttachCapability{}, domain.ErrUnavailable
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_started", "session", sessionID,
		map[string]string{"protocol": request.Protocol, "shadow_request_id": request.ID, "duration_minutes": fmt.Sprintf("%d", request.DurationMinutes)}, true); err != nil {
		_ = s.proxy.RevokeShadowAttachment(ctx, request.Protocol, sessionID, request.ID)
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		return ShadowAttachCapability{}, fmt.Errorf("%w: acknowledging Shadow start audit: %v", domain.ErrUnavailable, err)
	}
	if !s.now().UTC().Before(expiresAt) {
		_ = s.proxy.RevokeShadowAttachment(ctx, request.Protocol, sessionID, request.ID)
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		_ = s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_start_failed", "session", sessionID, map[string]string{"protocol": request.Protocol, "shadow_request_id": request.ID, "reason_code": "proxy_ticket_expired"}, false)
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	started, startErr := s.shadow.StartShadowObservation(ctx, sessionID, request.ID, leaseID, observationDeadline, s.now().UTC())
	if startErr != nil || !started {
		_ = s.proxy.RevokeShadowAttachment(ctx, request.Protocol, sessionID, request.ID)
		_, _ = s.shadow.ReleaseShadowReservation(ctx, sessionID, request.ID)
		_ = s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_start_failed", "session", sessionID,
			map[string]string{"protocol": request.Protocol, "shadow_request_id": request.ID}, false)
		if startErr != nil {
			return ShadowAttachCapability{}, fmt.Errorf("%w: activating Shadow budget: %v", domain.ErrUnavailable, startErr)
		}
		return ShadowAttachCapability{}, domain.ErrConflict
	}
	return ShadowAttachCapability{ProxyTicket: proxyTicket, ProxyEndpoint: proxyEndpoint, RequestID: request.ID, ExpiresAt: expiresAt.UTC()}, nil
}

// RenewActiveLeases refreshes active Proxy leases from the durable Broker projection. Each
// row is re-read through GetShadowRequest so its signed session-bound digest is verified before
// any renewal capability is sent to the deterministic Proxy owner.
func (s *ShadowService) renewActiveLease(ctx context.Context, ref domain.ShadowLeaseRef) (bool, error) {
	request, _, readErr := s.shadow.GetShadowRequest(ctx, ref.SessionID, ref.RequestID)
	if readErr != nil {
		return false, readErr
	}
	if request.Status != domain.ShadowActive || request.ObservationExpiresAt == nil {
		return false, nil
	}
	if request.LeaseID == "" {
		// Rolling upgrades may encounter an observation created before leases existed.
		// Close it on the deterministic owner instead of silently leaving an unleased
		// WebSocket alive; signed closure reconciliation follows when the outbox is available.
		if revokeErr := s.proxy.RevokeShadowAttachment(ctx, request.Protocol, request.SessionID, request.ID); revokeErr != nil {
			log.Printf("session-broker: legacy Shadow attachment revoke failed (session=%s request=%s): %v", ref.SessionID, ref.RequestID, revokeErr)
			return false, nil
		}
		if _, _, endErr := s.ReportEnded(ctx, request.SessionID, request.ID, "lease_migration"); endErr != nil {
			log.Printf("session-broker: legacy Shadow closure reconciliation failed (session=%s request=%s): %v", ref.SessionID, ref.RequestID, endErr)
		}
		return false, nil
	}
	if !s.now().UTC().Before(*request.ObservationExpiresAt) {
		return false, nil
	}
	if renewErr := s.proxy.RenewShadowAttachment(ctx, request.Protocol, request.SessionID, request.ID, request.LeaseID, ShadowProxyLeaseTTL, *request.ObservationExpiresAt); renewErr != nil {
		// Never interpret transport failure as success: the Proxy's local timer closes the observer.
		log.Printf("session-broker: Shadow lease renewal failed (session=%s request=%s): %v", ref.SessionID, ref.RequestID, renewErr)
		return false, nil
	}
	return true, nil
}

func (s *ShadowService) RenewActiveLeases(ctx context.Context, limit int) (int, error) {
	if s.shadow == nil || s.proxy == nil || limit < 1 || limit > 500 {
		return 0, domain.ErrUnavailable
	}
	renewed := 0
	cursor := domain.ShadowLeaseRef{}
	for {
		refs, err := s.shadow.ListActiveShadowLeases(ctx, cursor.SessionID, cursor.RequestID, limit)
		if err != nil {
			return renewed, err
		}
		if len(refs) == 0 {
			return renewed, nil
		}
		var wg sync.WaitGroup
		var pageRenewed atomic.Int64
		var firstErr error
		var errMu sync.Mutex
		semaphore := make(chan struct{}, maxConcurrentShadowLeaseRenewals)
		for _, ref := range refs {
			semaphore <- struct{}{}
			wg.Add(1)
			go func(ref domain.ShadowLeaseRef) {
				defer wg.Done()
				defer func() { <-semaphore }()
				wasRenewed, renewErr := s.renewActiveLease(ctx, ref)
				if renewErr != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = renewErr
					}
					errMu.Unlock()
					return
				}
				if wasRenewed {
					pageRenewed.Add(1)
				}
			}(ref)
		}
		wg.Wait()
		renewed += int(pageRenewed.Load())
		if firstErr != nil {
			return renewed, firstErr
		}
		last := refs[len(refs)-1]
		if last.SessionID < cursor.SessionID || (last.SessionID == cursor.SessionID && last.RequestID <= cursor.RequestID) {
			return renewed, fmt.Errorf("%w: active Shadow lease pagination did not advance", domain.ErrConflict)
		}
		cursor = last
		if len(refs) < limit {
			return renewed, nil
		}
	}
}

func (s *ShadowService) RunLeaseRenewal(ctx context.Context) {
	ticker := time.NewTicker(ShadowProxyLeaseRenewInterval)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := s.RenewActiveLeases(passCtx, 500)
		cancel()
		if n > 0 || err != nil {
			log.Printf("session-broker: renewed %d Shadow Proxy lease(s): %v", n, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ReportEnded accepts only the proxy's closure fact. The Broker supplies the end timestamp,
// calculates elapsed duration in the repository, and atomically persists the result with a
// durable signed-audit delivery obligation. The callback has no duration or actor parameter.
func (s *ShadowService) ReportEnded(ctx context.Context, sessionID, requestID, reasonCode string) (domain.ShadowEndResult, bool, error) {
	outbox, ok := s.shadow.(domain.ShadowAuditOutboxRepository)
	if !ok || sessionID == "" || requestID == "" {
		return domain.ShadowEndResult{}, false, domain.ErrUnavailable
	}
	eventID, err := s.newID()
	if err != nil {
		return domain.ShadowEndResult{}, false, fmt.Errorf("%w: generating Shadow audit event id", domain.ErrUnavailable)
	}
	request, _, err := s.shadow.GetShadowRequest(ctx, sessionID, requestID)
	if err != nil {
		return domain.ShadowEndResult{}, false, err
	}
	return outbox.EndShadowObservationWithAudit(ctx, sessionID, requestID, request.ObserverUserID, domain.ShadowEnded, reasonCode, s.now().UTC(), eventID)
}

// EndByActor lets the requester revoke an observation or the observer stop their own
// attachment. A third party requires the dedicated session:observe:revoke authorization
// contract and is deliberately not inferred from broad administrative roles.
func (s *ShadowService) EndByActor(ctx context.Context, actorID string, actorRoles []string, sessionID, requestID string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" || s.shadow == nil || s.audit == nil || s.sessions == nil || s.authz == nil {
		return false, domain.ErrForbidden
	}
	request, _, err := s.shadow.GetShadowRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return false, err
	}
	if err := sess.RequireAttested(); err != nil {
		return false, err
	}
	if request.SessionID != sessionID || request.RequesterUserID != sess.RequestedBy || request.AccountID != sess.PrivilegedAccountID || request.Protocol != sess.Protocol {
		return false, domain.ErrMetadataIntegrity
	}
	reason := "observer_closed"
	if actorID == request.RequesterUserID {
		reason = "requester_revoked"
	} else if actorID != request.ObserverUserID {
		allowed, _, authErr := s.authz.CheckAccess(ctx, actorRoles, ShadowObserveResourcePrefix+request.AccountID, "session:observe:revoke")
		if authErr != nil {
			return false, fmt.Errorf("%w: checking Shadow revoke permission: %v", domain.ErrUnavailable, authErr)
		}
		if !allowed {
			if auditErr := s.audit.EmitEvent(ctx, actorID, "session.shadow_revoke_refused", "session", sessionID, false); auditErr != nil {
				return false, fmt.Errorf("%w: auditing refused Shadow revocation: %v", domain.ErrUnavailable, auditErr)
			}
			return false, domain.ErrForbidden
		}
		reason = "authorized_revoke"
	}
	if domain.ShadowStatusTerminal(request.Status) {
		return false, nil
	}
	outbox, ok := s.shadow.(domain.ShadowAuditOutboxRepository)
	if !ok {
		return false, domain.ErrUnavailable
	}
	eventID, err := s.newID()
	if err != nil {
		return false, fmt.Errorf("%w: generating Shadow audit event id", domain.ErrUnavailable)
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_end_requested", "session", sessionID, map[string]string{
		"protocol": request.Protocol, "shadow_request_id": request.ID, "reason_code": reason,
	}, true); err != nil {
		return false, fmt.Errorf("%w: auditing Shadow end request: %v", domain.ErrUnavailable, err)
	}
	if request.Status == domain.ShadowActive {
		if s.proxy == nil {
			return false, domain.ErrUnavailable
		}
		if err := s.proxy.RevokeShadowAttachment(ctx, request.Protocol, sessionID, requestID); err != nil {
			// The Proxy may close the observer and report that fact while this explicit
			// revoke is in flight. A durable terminal state is authoritative evidence
			// that the observer has already ended; do not turn that benign race into a
			// 503. If the callback has not committed, retain fail-closed retry semantics.
			latest, _, readErr := s.shadow.GetShadowRequest(ctx, sessionID, requestID)
			if readErr == nil && domain.ShadowStatusTerminal(latest.Status) {
				return false, nil
			}
			if readErr != nil {
				return false, fmt.Errorf("%w: revoking Shadow proxy attachment: %v (checking concurrent closure: %v)", domain.ErrUnavailable, err, readErr)
			}
			return false, fmt.Errorf("%w: revoking Shadow proxy attachment: %v", domain.ErrUnavailable, err)
		}
	}
	_, changed, err := outbox.EndShadowObservationWithAudit(ctx, sessionID, requestID, actorID, domain.ShadowRevoked, reason, s.now().UTC(), eventID)
	if err != nil {
		return false, fmt.Errorf("%w: persisting Shadow revocation: %v", domain.ErrUnavailable, err)
	}
	return changed, nil
}

// ExpireDueObservations is the durable fallback for lost Proxy callbacks. It uses the
// Broker's observation deadline and server clock; each terminal transition and signed-audit
// obligation are committed atomically by EndShadowObservationWithAudit.
func (s *ShadowService) ExpireDueObservations(ctx context.Context, limit int) (int, error) {
	outbox, ok := s.shadow.(domain.ShadowAuditOutboxRepository)
	if !ok {
		return 0, domain.ErrUnavailable
	}
	due, err := outbox.ListDueShadowObservations(ctx, s.now().UTC(), limit)
	if err != nil {
		return 0, err
	}
	ended := 0
	for _, ref := range due {
		_, changed, endErr := s.ReportEnded(ctx, ref.SessionID, ref.RequestID, "observation_deadline")
		if endErr != nil {
			return ended, endErr
		}
		if changed {
			ended++
		}
	}
	return ended, nil
}

func (s *ShadowService) RunExpiry(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		passCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := s.ExpireDueObservations(passCtx, 50)
		cancel()
		if n > 0 || err != nil {
			log.Printf("session-broker: Shadow deadline reconciliation ended %d observation(s): %v", n, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Decide is requester-only and uses the repository's atomic compare-and-swap. The audit
// acknowledgement precedes the state transition; a racing/duplicate decision cannot win twice.
func (s *ShadowService) Decide(ctx context.Context, actorID, sessionID, requestID, decision string) (bool, error) {
	if actorID == "" || sessionID == "" || requestID == "" {
		return false, domain.ErrForbidden
	}
	if s.shadow == nil || s.audit == nil {
		return false, domain.ErrUnavailable
	}
	request, _, err := s.shadow.GetShadowRequest(ctx, sessionID, requestID)
	if err != nil {
		return false, err
	}
	if request.RequesterUserID != actorID {
		return false, domain.ErrForbidden
	}
	if decision != domain.ShadowDecisionApprove && decision != domain.ShadowDecisionReject {
		return false, domain.ErrInvalidShadowRequest
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, "session.shadow_decision", "session", sessionID,
		map[string]string{"protocol": request.Protocol, "shadow_request_id": requestID, "decision": decision}, true); err != nil {
		return false, fmt.Errorf("%w: auditing Shadow decision: %v", domain.ErrUnavailable, err)
	}
	changed, err := s.shadow.DecideShadowRequest(ctx, sessionID, requestID, actorID, decision, s.now().UTC())
	if err != nil {
	}
	return changed, err
}
