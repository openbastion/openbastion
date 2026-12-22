package domain

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func validTakeoverRequest() TakeoverRequest {
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	return TakeoverRequest{
		ID:        "tak_" + strings.Repeat("a", 32),
		SessionID: "sess_takeover", AdminUserID: "user_admin",
		RequesterUserID: "user_requester", AccountID: "acc_prod",
		Protocol: TakeoverProtocolRDP, Mode: TakeoverModeShared,
		Status: TakeoverPendingConsent, ConsentMode: TakeoverConsentExplicit,
		Justification:   "Investigate the production incident",
		TicketReference: "INC-206", DurationMinutes: 15,
		RequestedAt: now, ExpiresAt: now.Add(3 * time.Hour), Revision: 1,
	}
}

func TestTakeoverRequestRejectsSelfTakeoverAndTooLongDuration(t *testing.T) {
	request := validTakeoverRequest()
	request.AdminUserID = request.RequesterUserID
	if !errors.Is(request.Validate(), ErrInvalidTakeoverRequest) {
		t.Fatal("self takeover must be rejected")
	}

	request = validTakeoverRequest()
	request.DurationMinutes = TakeoverMaximumMinutes + 1
	if !errors.Is(request.Validate(), ErrInvalidTakeoverRequest) {
		t.Fatal("duration above the 15 minute server maximum must be rejected")
	}
}

func TestTakeoverRequestExplicitConsentAndServerStartedDeadline(t *testing.T) {
	request := validTakeoverRequest()
	now := request.RequestedAt.Add(time.Minute)
	if err := request.Decide(request.RequesterUserID, TakeoverDecisionApprove, now); err != nil {
		t.Fatalf("explicit approval: %v", err)
	}
	if request.Status != TakeoverApproved {
		t.Fatalf("status = %q, want approved", request.Status)
	}

	leaseDeadline := now.Add(15 * time.Minute)
	if err := request.Start(now, request.ExpiresAt, 15*60, "lease_"+strings.Repeat("b", 64), leaseDeadline); err != nil {
		t.Fatalf("start takeover: %v", err)
	}
	if request.Status != TakeoverActive || request.TakeoverExpiresAt == nil {
		t.Fatalf("active takeover has no server deadline: %+v", request)
	}
	if !request.TakeoverExpiresAt.Equal(leaseDeadline) {
		t.Fatalf("deadline = %v, want %v", request.TakeoverExpiresAt, leaseDeadline)
	}
}

func TestTakeoverRequestReturnsControlAndDoesNotAllowAutomaticExtension(t *testing.T) {
	request := validTakeoverRequest()
	now := request.RequestedAt.Add(time.Minute)
	if err := request.Decide(request.RequesterUserID, TakeoverDecisionApprove, now); err != nil {
		t.Fatal(err)
	}
	deadline := now.Add(15 * time.Minute)
	if err := request.Start(now, request.ExpiresAt, 15*60, "lease_"+strings.Repeat("c", 64), deadline); err != nil {
		t.Fatal(err)
	}
	if err := request.End(TakeoverEnded, "requester_restore", TakeoverEndResult{ConsumedSeconds: 60}, now.Add(time.Minute)); err != nil {
		t.Fatalf("restore control: %v", err)
	}
	if request.Status != TakeoverEnded || request.EndReasonCode != "requester_restore" {
		t.Fatalf("takeover terminal state: %+v", request)
	}

	if err := request.Start(now, request.ExpiresAt, 15*60, "lease_"+strings.Repeat("d", 64), deadline); !errors.Is(err, ErrTakeoverConflict) {
		t.Fatal("terminal takeover must not be startable again")
	}
}

func TestTakeoverStateDigestBindsActorModeConsentAndDeadline(t *testing.T) {
	request := validTakeoverRequest()
	request.Status = TakeoverActive
	request.DecidedAt = ptrTime(request.RequestedAt.Add(time.Minute))
	deadline := request.RequestedAt.Add(15 * time.Minute)
	request.TakeoverExpiresAt = &deadline
	request.LeaseID = "lease_" + strings.Repeat("e", 64)
	base := TakeoverStateDigest(request)

	mutations := []func(*TakeoverRequest){
		func(r *TakeoverRequest) { r.AdminUserID = "forged_admin" },
		func(r *TakeoverRequest) { r.RequesterUserID = "forged_requester" },
		func(r *TakeoverRequest) { r.Mode = TakeoverModeExclusive },
		func(r *TakeoverRequest) { r.ConsentMode = TakeoverConsentNotificationOnly },
		func(r *TakeoverRequest) { r.DurationMinutes = 14 },
		func(r *TakeoverRequest) { r.LeaseID = "lease_" + strings.Repeat("f", 64) },
	}
	for i, mutate := range mutations {
		changed := request
		mutate(&changed)
		if got := TakeoverStateDigest(changed); bytes.Equal(got[:], base[:]) {
			t.Fatalf("mutation %d left the takeover state digest unchanged", i)
		}
	}
}

func ptrTime(value time.Time) *time.Time {
	return &value
}
