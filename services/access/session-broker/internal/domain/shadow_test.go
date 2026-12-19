package domain_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

func shadowFixture() (domain.ShadowRequest, domain.ShadowBudget) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 123456000, time.UTC)
	return domain.ShadowRequest{
		ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "session_123",
		ObserverUserID: "operator-1", RequesterUserID: "requester-1", AccountID: "account-1",
		Protocol: domain.ShadowProtocolRDP, Status: domain.ShadowPendingConsent,
		ConsentMode: domain.ShadowConsentExplicit, Justification: "Diagnostic incident INC-1234",
		TicketReference: "INC-1234", DurationMinutes: 30, RequestedAt: now,
		ExpiresAt: now.Add(30 * time.Minute), Revision: 1,
	}, domain.ShadowBudget{SessionID: "session_123", Revision: 1}
}

func TestShadowRequest_ValidationAndRequesterDecision(t *testing.T) {
	r, _ := shadowFixture()
	if err := r.Validate(); err != nil {
		t.Fatalf("valid request: %v", err)
	}
	if err := r.Decide("other-user", domain.ShadowDecisionApprove, r.RequestedAt.Add(time.Second)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-requester decision: %v", err)
	}
	if r.Status != domain.ShadowPendingConsent || r.DecidedAt != nil {
		t.Fatal("a forbidden decision mutated the request")
	}
	decidedAt := r.RequestedAt.Add(time.Second)
	if err := r.Decide(r.RequesterUserID, domain.ShadowDecisionApprove, decidedAt); err != nil {
		t.Fatalf("requester decision: %v", err)
	}
	if r.Status != domain.ShadowApproved || r.DecidedAt == nil || !r.DecidedAt.Equal(decidedAt) || r.Revision != 2 {
		t.Fatalf("decision was not recorded exactly once: %+v", r)
	}
	if err := r.Decide(r.RequesterUserID, domain.ShadowDecisionReject, decidedAt.Add(time.Second)); !errors.Is(err, domain.ErrShadowConflict) {
		t.Fatalf("second decision: %v", err)
	}
}

func TestShadowRequest_NotificationOnlyRequiresDeliveryAcknowledgement(t *testing.T) {
	r, _ := shadowFixture()
	r.ConsentMode, r.Status = domain.ShadowConsentNotificationOnly, domain.ShadowNotificationRequired
	if err := r.NotificationDelivered(r.RequestedAt.Add(time.Second)); err != nil {
		t.Fatalf("delivery acknowledgement: %v", err)
	}
	if r.Status != domain.ShadowApproved || r.DecidedAt == nil {
		t.Fatalf("notification acknowledgement did not authorize: %+v", r)
	}
	if err := r.NotificationDelivered(r.RequestedAt.Add(2 * time.Second)); !errors.Is(err, domain.ErrShadowConflict) {
		t.Fatalf("duplicate notification acknowledgement: %v", err)
	}
}

func TestShadowRequest_RejectsSelfObservationAndUnsafeInput(t *testing.T) {
	valid, _ := shadowFixture()
	cases := map[string]func(*domain.ShadowRequest){
		"self observation":         func(r *domain.ShadowRequest) { r.ObserverUserID = r.RequesterUserID },
		"SSH is deferred":          func(r *domain.ShadowRequest) { r.Protocol = "ssh" },
		"unknown status":           func(r *domain.ShadowRequest) { r.Status = "silently-approved" },
		"control character":        func(r *domain.ShadowRequest) { r.Justification = "incident\npassword" },
		"invalid ticket":           func(r *domain.ShadowRequest) { r.TicketReference = "INC 1234" },
		"duration over hard limit": func(r *domain.ShadowRequest) { r.DurationMinutes = 61 },
		"unprefixed ID":            func(r *domain.ShadowRequest) { r.ID = "request-1" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := valid
			mutate(&r)
			if err := r.Validate(); !errors.Is(err, domain.ErrInvalidShadowRequest) {
				t.Fatalf("Validate() = %v, want ErrInvalidShadowRequest", err)
			}
		})
	}
}

func TestShadowBudget_ReservationAndConsumptionNeverExceedOneHour(t *testing.T) {
	_, b := shadowFixture()
	if err := b.Reserve("shd_0123456789abcdef0123456789abcdef", 1800); err != nil {
		t.Fatal(err)
	}
	if got := b.RemainingSeconds(); got != 1800 {
		t.Fatalf("remaining after reservation = %d, want 1800", got)
	}
	if err := b.Reserve("shd_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 1); !errors.Is(err, domain.ErrShadowConflict) {
		t.Fatalf("concurrent reservation = %v", err)
	}
	started := time.Date(2026, 12, 15, 12, 1, 0, 0, time.UTC)
	if err := b.Start("shd_0123456789abcdef0123456789abcdef", started); err != nil {
		t.Fatal(err)
	}
	result, err := b.Finish("shd_0123456789abcdef0123456789abcdef", started.Add(20*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if result.ConsumedSeconds != 1200 || result.OverrunSeconds != 0 {
		t.Fatalf("finish result: %+v", result)
	}
	if b.ConsumedSeconds != 1200 || b.ReservedSeconds != 0 || b.RemainingSeconds() != 2400 || b.ActiveRequestID != "" {
		t.Fatalf("budget after early end: %+v", b)
	}
	if err := b.Reserve("shd_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", 2401); !errors.Is(err, domain.ErrShadowBudgetExceeded) {
		t.Fatalf("reservation over one-hour aggregate: %v", err)
	}
}

func TestShadowBudget_ExpiredUnattachedTicketReleasesReservation(t *testing.T) {
	_, b := shadowFixture()
	id := "shd_0123456789abcdef0123456789abcdef"
	if err := b.Reserve(id, 1800); err != nil {
		t.Fatal(err)
	}
	if err := b.ReleaseUnused(id); err != nil {
		t.Fatal(err)
	}
	if b.ReservedRequestID != "" || b.ReservedSeconds != 0 || b.ConsumedSeconds != 0 || b.RemainingSeconds() != 3600 {
		t.Fatalf("unused reservation was not released: %+v", b)
	}
}

func TestShadowStateDigest_BindsEveryAuthorizationRelevantField(t *testing.T) {
	r, b := shadowFixture()
	base := domain.ShadowStateDigest(r, b)
	mutations := map[string]func(*domain.ShadowRequest, *domain.ShadowBudget){
		"observer":  func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.ObserverUserID = "other" },
		"requester": func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.RequesterUserID = "other" },
		"account":   func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.AccountID = "other" },
		"protocol":  func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.Protocol = domain.ShadowProtocolVNC },
		"status":    func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.Status = domain.ShadowApproved },
		"consent mode": func(r *domain.ShadowRequest, _ *domain.ShadowBudget) {
			r.ConsentMode = domain.ShadowConsentNotificationOnly
		},
		"justification":    func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.Justification = "another valid reason" },
		"ticket":           func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.TicketReference = "INC-9999" },
		"duration":         func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.DurationMinutes = 15 },
		"request revision": func(r *domain.ShadowRequest, _ *domain.ShadowBudget) { r.Revision++ },
		"consumed budget":  func(_ *domain.ShadowRequest, b *domain.ShadowBudget) { b.ConsumedSeconds = 1 },
		"reserved budget": func(_ *domain.ShadowRequest, b *domain.ShadowBudget) {
			b.ReservedSeconds = 1
			b.ReservedRequestID = "shd_0123456789abcdef0123456789abcdef"
		},
		"budget revision": func(_ *domain.ShadowRequest, b *domain.ShadowBudget) { b.Revision++ },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			r2, b2 := r, b
			mutate(&r2, &b2)
			if got := domain.ShadowStateDigest(r2, b2); bytes.Equal(got[:], base[:]) {
				t.Fatal("security-relevant change did not change digest")
			}
		})
	}
}

func TestValidateShadowState_RequiresReservationAndActiveStateToAgree(t *testing.T) {
	r, b := shadowFixture()
	if err := domain.ValidateShadowState(r, b); err != nil {
		t.Fatal(err)
	}
	b.ReservedRequestID, b.ReservedSeconds = r.ID, 60
	if err := domain.ValidateShadowState(r, b); !errors.Is(err, domain.ErrInvalidShadowBudget) {
		t.Fatalf("pending request must not hold an attachment reservation: %v", err)
	}
	r.Status = domain.ShadowApproved
	decidedAt := r.RequestedAt.Add(time.Second)
	r.DecidedAt = &decidedAt
	if err := domain.ValidateShadowState(r, b); err != nil {
		t.Fatalf("approved request may hold a reservation: %v", err)
	}
	b.ActiveRequestID, b.ActiveSince = r.ID, &r.RequestedAt
	r.Status = domain.ShadowActive
	deadline := r.RequestedAt.Add(time.Minute)
	r.ObservationExpiresAt = &deadline
	r.LeaseID = "lease_" + strings.Repeat("a", 64)
	if err := domain.ValidateShadowState(r, b); err != nil {
		t.Fatalf("active request and budget should agree: %v", err)
	}
}

func TestShadowRequestRejectsMalformedProxyLeaseID(t *testing.T) {
	r, _ := shadowFixture()
	r.LeaseID = "lease_not-hex"
	if err := r.Validate(); err == nil {
		t.Fatal("malformed Proxy lease ID accepted")
	}
}

func TestShadowStateDigestCoversProxyLeaseIdentity(t *testing.T) {
	r, b := shadowFixture()
	r.Status = domain.ShadowActive
	deadline := r.RequestedAt.Add(time.Minute)
	r.ObservationExpiresAt = &deadline
	b.ReservedRequestID, b.ReservedSeconds = r.ID, 60
	b.ActiveRequestID, b.ActiveSince = r.ID, &r.RequestedAt
	r.LeaseID = "lease_" + strings.Repeat("a", 64)
	first := domain.ShadowStateDigest(r, b)
	r.LeaseID = "lease_" + strings.Repeat("b", 64)
	second := domain.ShadowStateDigest(r, b)
	if first == second {
		t.Fatal("changing the Proxy lease identity did not change the signed Shadow digest")
	}
}

func TestShadowBudget_FinishUsesServerElapsedTimeAndRecordsOverrun(t *testing.T) {
	_, b := shadowFixture()
	id := "shd_0123456789abcdef0123456789abcdef"
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if err := b.Reserve(id, 60); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(id, start); err != nil {
		t.Fatal(err)
	}
	result, err := b.Finish(id, start.Add(2*time.Minute+500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if result.ConsumedSeconds != 121 || result.OverrunSeconds != 61 {
		t.Fatalf("server-measured finish = %+v, want consumed=121 overrun=61", result)
	}
	if b.ConsumedSeconds != 121 || b.RemainingSeconds() != domain.ShadowMaximumSeconds-121 {
		t.Fatalf("under-reported proxy duration reset the budget: %+v", b)
	}
}

func TestShadowStateDigestMatchesPostgresTimestampPrecision(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 123456789, time.UTC)
	request := domain.ShadowRequest{ID: "shd_1", SessionID: "session_1", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "acc_1", Protocol: domain.ShadowProtocolRDP, Status: domain.ShadowPendingConsent, ConsentMode: domain.ShadowConsentExplicit, Justification: "incident", TicketReference: "INC-1", DurationMinutes: 5, RequestedAt: now, ExpiresAt: now.Add(5 * time.Minute), Revision: 1}
	budget := domain.ShadowBudget{SessionID: "session_1", Revision: 1}
	before := domain.ShadowStateDigest(request, budget)
	request.RequestedAt = request.RequestedAt.Round(time.Microsecond)
	request.ExpiresAt = request.ExpiresAt.Round(time.Microsecond)
	after := domain.ShadowStateDigest(request, budget)
	if before != after {
		t.Fatal("Shadow state digest changed after PostgreSQL microsecond timestamp normalization")
	}
}
